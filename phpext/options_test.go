package phpext

import (
	"strings"
	"testing"
	"testing/fstest"
)

func m4Source() fstest.MapFS {
	return fstest.MapFS{
		"config.m4": {Data: []byte(`PHP_ARG_ENABLE([redis], [whether to enable redis support], [AS_HELP_STRING([--enable-redis], [Enable redis support])], [no])
PHP_ARG_ENABLE(redis-zstd, whether to enable zstd, [  --enable-redis-zstd  Enable zstd], no, no)
PHP_ARG_WITH([libzstd], [use system libzstd], [AS_HELP_STRING([--with-libzstd[=DIR]], [Use system libzstd])], [no], [no])
dnl PHP_ARG_ENABLE([commented], ...) is still read: config.m4 declares what configure knows.
`)},
		"m4/extra.m4": {Data: []byte(`AC_ARG_WITH([redis-extra], [AS_HELP_STRING([--with-redis-extra], [x])])`)},
		"redis.c":     {Data: []byte(`PHP_ARG_WITH([not-m4], ...)`)},
	}
}

func TestDeclaredOptions(t *testing.T) {
	got, err := DeclaredOptions(m4Source())
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"enable redis", "enable redis-zstd", "with libzstd", "with redis-extra"} {
		if !got[want] {
			t.Errorf("%q is not read; got %v", want, got)
		}
	}
	if got["with not-m4"] {
		t.Error("a C file was read as m4")
	}
}

func TestCheckDeclared(t *testing.T) {
	declared, _ := DeclaredOptions(m4Source())
	meta := &Meta{PHPExt: PHPExt{ConfigureOptions: []ConfigureOption{
		{Name: "enable-redis-zstd"}, {Name: "with-libzstd", NeedsValue: true}, {Name: "enable-redis"},
	}}}
	ok := [][]string{
		{"--enable-redis-zstd", "--with-libzstd=/usr"},
		{"--enable-redis"},
		nil,
	}
	for _, opts := range ok {
		if err := CheckDeclared(opts, declared, meta); err != nil {
			t.Errorf("%v: %v", opts, err)
		}
	}
	refused := map[string][]string{
		"not in config.m4":              {"--enable-redis-lz4"},
		"configure's own option":        {"--with-php-config=/tmp/x"},
		"a with for an enable":          {"--with-redis-zstd"},
		"not among configure-options":   {"--with-redis-extra"},
		"a flag that needs a value":     {"--with-libzstd"},
		"a value for a flag":            {"--enable-redis-zstd=yes"},
		"a form of no option":           {"redis"},
		"disable of no declared enable": {"--disable-redis-json"},
	}
	for name, opts := range refused {
		if err := CheckDeclared(opts, declared, meta); err == nil {
			t.Errorf("%s (%v): taken", name, opts)
		}
	}
	// Without PIE's metadata, config.m4 alone says.
	if err := CheckDeclared([]string{"--with-redis-extra", "--with-libzstd"}, declared, nil); err != nil {
		t.Error(err)
	}
}

func TestDeclaredOptionsBoundsWhatItReads(t *testing.T) {
	src := fstest.MapFS{"config.m4": {Data: []byte("PHP_ARG_ENABLE(x, " + strings.Repeat("y", maxM4Size+1) + ")")}}
	if _, err := DeclaredOptions(src); err == nil {
		t.Error("a line past the limit was read")
	}
	many := fstest.MapFS{}
	for i := range maxM4Files + 1 {
		many[strings.Repeat("d/", 1)+string(rune('a'+i%26))+strings.Repeat("x", i/26)+".m4"] = &fstest.MapFile{Data: []byte("dnl")}
	}
	if _, err := DeclaredOptions(many); err == nil {
		t.Error("more m4 files than the limit were read")
	}
}
