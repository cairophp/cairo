package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/cairophp/cairo/phpext"
)

func TestParseSymbols(t *testing.T) {
	out := `/usr/lib/libz.a[adler32.o]:
adler32 T 0000000000000000 00000000000001b9
z_weak W 0000000000000010 8
/usr/lib/libz.a[other.o]:
z_weak T 0000000000000020 8
memcpy@@GLIBC_2.14 i 00000000000a8fa0 e1
memcpy@GLIBC_2.2.5 i 00000000000a8fa0 e1
_ZTV3Foo V 0 18
`
	got := parseSymbols([]byte(out))
	want := defs{"adler32": false, "z_weak": false, "memcpy": false, "_ZTV3Foo": true}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for name, weak := range want {
		if w, ok := got[name]; !ok || w != weak {
			t.Errorf("%s: got weak=%v (present %v), want %v", name, w, ok, weak)
		}
	}
}

func TestClashesOf(t *testing.T) {
	libs := []library{{file: "libc.a", defs: defs{"strlen": false, "poll": true}}, {file: "libstdc++.a", defs: defs{"_ZNSs4_Rep": false}}}
	earlier := []library{{file: "extension redis", defs: defs{"lzf_compress": false, "_ZTV3Bar": true}}}
	mine := defs{
		"strlen":         false, // a libc function of its own
		"poll":           false, // over libc's weak one
		"_ZNSs4_Rep":     true,  // a template's instance, which gives way
		"lzf_compress":   true,  // weak, but the other extension's is strong
		"_ZTV3Bar":       true,  // weak on both sides
		"cairo_anything": true,  // Cairo's own name
		"mine_alone":     false,
	}
	got := clashesOf("lzf", mine, libs, earlier)
	slices.Sort(got)
	want := []string{
		"extension lzf and extension redis both define lzf_compress",
		"extension lzf defines cairo_anything, a name of Cairo's own",
		"extension lzf defines poll, which libc.a defines too",
		"extension lzf defines strlen, which libc.a defines too",
	}
	if !slices.Equal(got, want) {
		t.Errorf("got\n  %s\nwant\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

func TestLinkFlags(t *testing.T) {
	got, err := linkFlags([]string{"-lzstd", "-L/usr/lib", "-Wl,-rpath,/usr/lib", "-pthread", "-lzstd", "/usr/lib/liblz4.a", "-R/opt/x"})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"-lzstd", "-L/usr/lib", "-lpthread", "/usr/lib/liblz4.a"}; !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	for _, bad := range []string{"-Wl,--defsym=poll=evil", "-L../x", "-lfoo;rm", "-Wl,-z,execstack", "/tmp/a.so", "-T/tmp/script"} {
		if _, err := linkFlags([]string{bad}); err == nil {
			t.Errorf("%q was passed on", bad)
		}
	}
}

func TestModuleList(t *testing.T) {
	got := moduleList([]compiled{{entry: "redis_module_entry"}, {entry: "apcu_module_entry"}})
	for _, want := range []string{
		"typedef struct _zend_module_entry zend_module_entry;",
		"extern zend_module_entry redis_module_entry;",
		"zend_module_entry *const cairo_extra_modules[] = {\n\t&redis_module_entry,\n\t&apcu_module_entry,\n\t0,\n};",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the list lacks %q:\n%s", want, got)
		}
	}
}

func TestProvenance(t *testing.T) {
	c := compiler{phpVersion: "8.6.0"}
	done := []compiled{
		{ext: phpext.Extension{Name: "shmop"}},
		{ext: phpext.Extension{Name: "apcu", PECL: "apcu-5.1.28", SHA256: strings.Repeat("a", 64)}},
		{ext: phpext.Extension{Name: "redis", PIE: "phpredis/phpredis", Version: "6.3.0", Commit: strings.Repeat("b", 40),
			URL: "https://api.github.com/repos/phpredis/phpredis/zipball/x", Files: "h1:" + strings.Repeat("c", 43) + "=",
			Options: []string{"--enable-redis-zstd", "--with-libzstd=/usr"}}},
		{ext: phpext.Extension{Name: "mine", Path: "ext/mine"}, files: "h1:" + strings.Repeat("d", 43) + "="},
	}
	got := provenance(c, done)
	want := "shmop|php|php-8.6.0," +
		"apcu|pecl|apcu-5.1.28|sha256:" + strings.Repeat("a", 64) + "," +
		"redis|pie|phpredis/phpredis|6.3.0|commit:" + strings.Repeat("b", 40) + "|files:h1:" + strings.Repeat("c", 43) + "=|options:--enable-redis-zstd;--with-libzstd=/usr," +
		"mine|path|ext/mine|files:h1:" + strings.Repeat("d", 43) + "="
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	if !safeWordRE.MatchString(got) {
		t.Errorf("%s cannot go on a command line", got)
	}
}

func TestBuiltIn(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "config.h"), "#define HAVE_X 1\n#define COMPILE_DL_REDIS 1\n")
	write(t, filepath.Join(dir, "Makefile"), "CFLAGS = -O2 -DZEND_COMPILE_DL_EXT=1 -g\n")
	if err := builtIn(dir); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "config.h")); strings.Contains(string(b), "COMPILE_DL") || !strings.Contains(string(b), "HAVE_X") {
		t.Errorf("config.h: %s", b)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "Makefile")); string(b) != "CFLAGS = -O2 -g\n" {
		t.Errorf("Makefile: %q", b)
	}
	// A build that is not phpize's is refused rather than linked as it is.
	if err := builtIn(dir); err == nil {
		t.Error("a second edit found what the first removed")
	}
}

func TestPicObject(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "redis.lo"), "# libtool\npic_object='.libs/redis.o'\nnon_pic_object='redis.o'\n")
	write(t, filepath.Join(dir, "none.lo"), "pic_object='none'\n")
	got, err := picObject(filepath.Join(dir, "redis.lo"))
	if err != nil || got != filepath.Join(dir, ".libs/redis.o") {
		t.Errorf("got %q, %v", got, err)
	}
	if _, err := picObject(filepath.Join(dir, "none.lo")); err == nil {
		t.Error("an object of none was taken")
	}
}

func TestArchives(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "libphp.a"), "!<arch>\n")
	write(t, filepath.Join(dir, "libother.a"), "!<arch>\n")
	c := compiler{cc: "cc"}
	got, err := c.archives([]string{"-L" + dir, "-lphp", "-l:libother.a", "/abs/libx.a", "-Wl,--start-group", "-pthread"})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{filepath.Join(dir, "libphp.a"), filepath.Join(dir, "libother.a"), "/abs/libx.a"}
	if !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	if _, err := c.archives([]string{"-L" + dir, "-lno_such_library_anywhere"}); err == nil {
		t.Error("a library that is nowhere was left out of the check")
	}
}

func TestProofPage(t *testing.T) {
	page := proofPage([]phpext.Extension{{Name: "redis"}, {Name: "apcu"}})
	if !strings.Contains(page, "foreach (['redis', 'apcu'] as $name)") || !strings.HasPrefix(page, "<?php\n") {
		t.Errorf("page:\n%s", page)
	}
}

func TestParseModules(t *testing.T) {
	got, err := parseModules(strings.NewReader("[PHP Modules]\nCore\nPDO\nredis\n\n[Zend Modules]\nZend OPcache\n"))
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []string{"core", "pdo", "redis", "zend opcache"} {
		if !got[m] {
			t.Errorf("%s is missing from %v", m, got)
		}
	}
	if len(got) != 4 {
		t.Errorf("got %v", got)
	}
}

func TestRefuseBuiltIn(t *testing.T) {
	list := filepath.Join(t.TempDir(), "modules.txt")
	write(t, list, "[PHP Modules]\nPDO\nzlib\n")
	if err := refuseBuiltIn([]phpext.Extension{{Name: "redis"}}, list); err != nil {
		t.Errorf("redis: %v", err)
	}
	if err := refuseBuiltIn([]phpext.Extension{{Name: "pdo"}}, list); err == nil {
		t.Error("pdo, which the binary has, was not refused")
	}
}

func TestEntryRE(t *testing.T) {
	for name, ok := range map[string]bool{"redis_module_entry": true, "x_module_entry": true, "_module_entry": false, "a b_module_entry": false, "redis_module_entryx": false} {
		if entryRE.MatchString(name) != ok {
			t.Errorf("%q: want %v", name, ok)
		}
	}
}

func write(t *testing.T, file, content string) {
	t.Helper()
	if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
