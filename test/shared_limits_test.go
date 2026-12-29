package test

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// What the limits of testdata/shared/limits let through: two names of a
// kind, a value of 2 KiB with its key, 1 MiB in all.
func probeSharedLimits(t *testing.T, addr string) {
	t.Helper()
	_, got := body(t, "http://"+addr+"/probe")
	var probe struct {
		Names, Value []string
		Full         string
		Stored       int
	}
	decode(t, string(got), &probe)
	if len(probe.Names) != 3 || probe.Names[1] != "allowed" || probe.Names[2] != "OverflowException" {
		t.Errorf("names: %v, want two and no third", probe.Names)
	}
	if len(probe.Value) != 2 || probe.Value[0] != "allowed" || probe.Value[1] != "LengthException" {
		t.Errorf("values of 1.5 and 4 KiB: %v", probe.Value)
	}
	// A value of 1000 bytes counts for about 1,080 with its key.
	if probe.Full != "OverflowException" || probe.Stored < 900 || probe.Stored > 1048 {
		t.Errorf("1 MiB took %d values of 1000 bytes, then %s", probe.Stored, probe.Full)
	}
}

// App::sharedLimits() sets how much the threads may share by a name, in
// place of Cairo's own limits.
func TestSharedLimitsAreTheApps(t *testing.T) {
	addr := freeAddr()
	dir, _ := filepath.Abs("testdata/shared/limits")
	startIn(t, dir, addr, nil, "server.php")
	probeSharedLimits(t, addr)
}

// cairo.yml's shared: section sets the same limits.
func TestSharedLimitsOfTheConfigFile(t *testing.T) {
	addr := freeAddr()
	dir, _ := filepath.Abs("testdata/shared/limits")
	startIn(t, dir, addr, []string{"LIMITS_IN_FILE=1"}, "--config", "limits.yml")
	probeSharedLimits(t, addr)
}

// What the threads share is the process's: new code after a reload reads
// what the code before it stored. And the limits are set once: a reload
// that names others is another declaration, which is refused, and the
// server runs on with the limits it started with. The refused reload comes
// first, and the files are as the server has them again before the one that
// works: after that one the offload thread starts anew by itself, and a
// thread that finds another declaration on disk then has the process start
// anew (TestReloadSignal asks the offload thread for a job before it
// changes the declaration, for the same reason).
func TestSharedValuesOutliveAReload(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{}
	for _, name := range []string{"server.php", "limits.php", "version.php"} {
		code, err := os.ReadFile(filepath.Join("testdata/shared/limits", name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), code, 0o644); err != nil {
			t.Fatal(err)
		}
		files[name] = string(code)
	}
	app := serveReload(t, dir, nil)
	app.answers("/keep", "1")
	app.answers("/kept", "one reads one, 1")

	app.write("limits.php", "<?php\n\nreturn ['names' => 64, 'value' => '1M', 'memory' => '32M'];\n")
	if err := app.cmd.Process.Signal(syscall.SIGUSR1); err != nil {
		t.Fatal(err)
	}
	app.logged("php code not reloaded", 1)
	probeSharedLimits(t, app.addr)
	app.write("limits.php", files["limits.php"])

	app.write("version.php", "<?php\n\nfunction version(): string\n{\n    return 'two';\n}\n")
	if err := app.cmd.Process.Signal(syscall.SIGUSR1); err != nil {
		t.Fatal(err)
	}
	app.logged("php code reloaded", 1)
	for i := 0; i < 8; i++ {
		if code, got := app.get("/kept"); code != 200 || got != "two reads one, 1" {
			t.Fatalf("after the reload: %d %q", code, got)
		}
	}
	if n := strings.Count(app.logs.String(), "restarting in place"); n != 0 {
		t.Errorf("the process started anew %d times\n%s", n, app.logs.String())
	}
}
