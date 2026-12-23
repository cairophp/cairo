package test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const memoryLimit = `echo ini_get("memory_limit");`

// phpOutput runs the binary with args in the example of cairo.yml (its
// memory_limit is 96M), as name, with env added, and returns what it wrote.
func phpOutput(t *testing.T, name string, env []string, args ...string) string {
	t.Helper()
	bin, err := filepath.Abs(cairoBin)
	if err != nil {
		t.Fatal(err)
	}
	if name != "" {
		link := filepath.Join(t.TempDir(), name)
		if err := os.Symlink(bin, link); err != nil {
			t.Fatal(err)
		}
		bin = link
	}
	cmd := exec.Command(bin, args...)
	cmd.Dir = "../examples/config"
	cmd.Env = append(os.Environ(), env...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Errorf("%s %v: %v: %s", filepath.Base(bin), args, err, out)
	}
	return string(out)
}

// The binary run as PHP (under the name php, or with PHP's own arguments,
// as PHP_BINARY is run) reads the cairo.yml that CAIRO_CONFIG names and no
// other: PHP's own command line reads no settings from the directory it
// runs in. `cairo php` reads the one there, and the PHP that its script
// starts goes by the same.
func TestPHPReadsTheConfigFileItIsGiven(t *testing.T) {
	file, err := filepath.Abs("../examples/config/cairo.yml")
	if err != nil {
		t.Fatal(err)
	}
	named := []string{"CAIRO_CONFIG=" + file}
	t.Setenv("CAIRO_CONFIG", "")
	for _, c := range []struct {
		what string
		got  string
		want string
	}{
		{"php -r", phpOutput(t, "php", nil, "-r", memoryLimit), "128M"},
		{"cairo -r", phpOutput(t, "", nil, "-r", memoryLimit), "128M"},
		{"php -r with CAIRO_CONFIG", phpOutput(t, "php", named, "-r", memoryLimit), "96M"},
		{"cairo php -r", phpOutput(t, "", nil, "php", "-r", memoryLimit), "96M"},
		{"PHP_BINARY of cairo php", phpOutput(t, "", nil, "php", "-r",
			`$p = proc_open([PHP_BINARY, "-r", '`+memoryLimit+`'], [1 => ["pipe", "w"]], $out);
			echo stream_get_contents($out[1]); proc_close($p);`), "96M"},
	} {
		if c.got != c.want {
			t.Errorf("%s in the directory of a cairo.yml: memory_limit %q, want %q", c.what, c.got, c.want)
		}
	}
}

// The PHP that a script of `cairo php` starts reads the cairo.yml that
// `cairo php` found here with the same checks: what took its place
// meanwhile and is no file of this user's (a link to standard input stands
// for another user's file, which a test cannot make) is refused there too,
// while the file that its owner changed meanwhile, and a file that the
// script names in CAIRO_CONFIG, are read as they are.
func TestAFoundFileIsCheckedAgainByThePHPItStarts(t *testing.T) {
	bin, err := filepath.Abs(cairoBin)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("CAIRO_CONFIG", "")
	t.Setenv("CAIRO_CONFIG_FOUND", "")
	child := `$p = proc_open([PHP_BINARY, "-r", '` + memoryLimit + `'], [1 => ["pipe", "w"], 2 => ["pipe", "w"]], $out, null, $env ?? null);
		echo stream_get_contents($out[1]), stream_get_contents($out[2]); proc_close($p);`
	for _, c := range []struct {
		what, meanwhile, want string
	}{
		{"replaced by what is no file of this user's", `unlink("cairo.yml"); symlink("/proc/self/fd/0", "cairo.yml");`, "not a file of this user's"},
		{"changed by its owner", `file_put_contents("next.yml", "ini:\n  memory_limit: 64M\n"); rename("next.yml", "cairo.yml");`, "64M"},
		{"another file named by the script", `file_put_contents("other.yml", "ini:\n  memory_limit: 32M\n"); $env = getenv(); $env["CAIRO_CONFIG"] = getcwd() . "/other.yml";`, "32M"},
	} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "cairo.yml"), []byte("ini:\n  memory_limit: 96M\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(bin, "php", "-r", `echo ini_get("memory_limit"), " "; `+c.meanwhile+child)
		cmd.Dir = dir
		out, _ := cmd.CombinedOutput()
		if got := string(out); !strings.HasPrefix(got, "96M ") || !strings.Contains(got, c.want) {
			t.Errorf("%s: %q, want 96M, then %q from the PHP it starts", c.what, got, c.want)
		}
	}
}

// An ini value of cairo.yml is one setting, whatever its characters: PHP
// reads it back as written, and the setting it names to add is not added.
func TestINIValueOfTheFileIsOneSetting(t *testing.T) {
	dir := t.TempDir()
	value := `x" ; memory_limit=-1 ; "y`
	yml := "cairo: \"0.18\"\nini:\n  error_prepend_string: '" + value + "'\n  user_agent: 'a;b&c'\n"
	if err := os.WriteFile(filepath.Join(dir, "cairo.yml"), []byte(yml), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(cairoBin, "php", "-r", `echo ini_get("error_prepend_string"), "|", ini_get("user_agent"), "|", ini_get("memory_limit");`)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "CAIRO_CONFIG=")
	out, err := cmd.CombinedOutput()
	if want := value + "|a;b&c|128M"; err != nil || string(out) != want {
		t.Errorf("got %q, %v; want %q", out, err, want)
	}
}
