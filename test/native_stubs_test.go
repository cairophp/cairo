package test

import (
	"encoding/json"
	"io/fs"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// `cairo funcs --stubs` writes the PHP functions of the binary's native
// functions as stubs, a file for each namespace in the folder PSR-4 has
// for it, and what a stub declares is what the binary made: the same
// parameters, types and defaults.
func TestNativeStubsDeclareWhatTheBinaryMade(t *testing.T) {
	needsNative(t)
	dir := t.TempDir()
	out, err := exec.Command(cairoBin, "funcs", "--stubs", dir).CombinedOutput()
	if err != nil {
		t.Fatalf("cairo funcs --stubs: %v\n%s", err, out)
	}
	var files []string
	if err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			rel, _ := filepath.Rel(dir, path)
			files = append(files, filepath.ToSlash(rel))
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Native/Geo/functions.php", "Native/Probe/functions.php", "Native/UserProfile/functions.php"} {
		if !strings.Contains(strings.Join(files, "\n"), want) || !strings.Contains(string(out), filepath.FromSlash(want)) {
			t.Errorf("no %s among %v, or not in:\n%s", want, files, out)
		}
	}

	// The binary has the functions: PHP code cannot declare one of them.
	run := runCLI(t, cliRun{args: []string{"php", filepath.Join(dir, "Native", "Geo", "functions.php")}})
	// PHP words it "Cannot redeclare function ..." from 8.4 on.
	said := run.stdout + run.stderr
	if run.status == 0 || !strings.Contains(said, "Cannot redeclare") || !strings.Contains(said, `Native\Geo\distance()`) {
		t.Errorf("a file that declares a native function's name: status %d\n%s%s", run.status, run.stdout, run.stderr)
	}

	made := signatures(t, runCLI(t, cliRun{args: []string{"php", "testdata/native/signatures.php"}}))
	if made[`Native\Geo\distance`] != `(array|object $from, array|object $to): float` {
		t.Errorf("the binary's Native\\Geo\\distance%s", made[`Native\Geo\distance`])
	}
	php, err := exec.LookPath("php")
	if err != nil {
		t.Skip("no php CLI on PATH to load the stubs with")
	}
	args := []string{"testdata/native/signatures.php"}
	for _, file := range files {
		args = append(args, filepath.Join(dir, filepath.FromSlash(file)))
	}
	declared := signatures(t, runCLI(t, cliRun{bin: php, args: args}))
	for name, want := range made {
		got, stubbed := declared[name]
		switch {
		case !stubbed && name == `Native\Probe\echo`: // PHP declares no function named echo
		case got != want:
			t.Errorf("%s: the stub declares %q, the binary made %s", name, got, want)
		}
	}
	for name := range declared {
		if _, has := made[name]; !has {
			t.Errorf("a stub declares %s, which the binary has not", name)
		}
	}
}

// signatures reads what testdata/native/signatures.php printed.
func signatures(t *testing.T, run cliRun) map[string]string {
	t.Helper()
	var out map[string]string
	if err := json.Unmarshal([]byte(run.stdout), &out); run.status != 0 || err != nil || len(out) == 0 {
		t.Fatalf("status %d, %v: %.300s%.300s", run.status, err, run.stdout, run.stderr)
	}
	return out
}
