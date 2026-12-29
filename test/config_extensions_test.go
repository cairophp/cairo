package test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// cairo.yml sets the hooks and the lists of extensions of an App, each entry
// at its level, as server.php would.
func TestConfigFileListsExtensions(t *testing.T) {
	addr := freeAddr()
	dir, _ := filepath.Abs("testdata/config/extensions")
	startIn(t, dir, addr, nil)
	want := `{"hooks":239,"listed":{"ctype":1,"tokenizer":-1,"filter":8,"pdo:sqlite":0},"blocked":{"standard:pclose":true}}`
	if _, got := body(t, "http://"+addr+"/"); string(got) != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

// They count for a program's own tasks too: which of PHP's waits let another
// task run is the file's to say.
func TestConfigFileSetsTheHooksOfAProgram(t *testing.T) {
	const tasks = `
		$n = 0;
		go(function () use (&$n) { sleep(0.02); $n++; });
		usleep(100000);
		echo $n > 0 ? 'beside' : 'alone', ' ';
		$n = 0;
		go(function () use (&$n) { sleep(0.02); $n++; });
		pclose(popen('sleep 0.1', 'r'));
		echo $n > 0 ? 'beside' : 'alone';`
	const still = "limits:\n  time_slice: 0\n" // no slice ends beside a wait and lets the task run
	for name, c := range map[string]struct{ yml, want string }{
		"nothing said":     {"", "beside beside"},
		"hooks: false":     {"hooks: false\n", "alone alone"},
		"sleep: false":     {"hooks:\n  sleep: false\n", "alone beside"},
		"extensions false": {"hooks:\n  extensions: false\n", "beside alone"},
		"blocking":         {"blocking: [\"standard:pclose\"]\n", "beside alone"},
	} {
		t.Run(name, func(t *testing.T) {
			p := configProgram(t, tasks, map[string]string{"cairo.yml": still + c.yml}, nil)
			p.ended(p.end(), 0, c.want)
		})
	}
}

// The file and the code cannot both set them, and the error names both.
func TestConfigFileAndCodeListExtensions(t *testing.T) {
	for setter, c := range map[string]struct{ yml, call string }{
		"hooks":       {"hooks: true\n", "hooks(Cairo\\Hook::ALL)"},
		"nonBlocking": {"non_blocking: [ctype, filter]\n", "nonBlocking(['tokenizer'])"},
		"blocking":    {"blocking: [ctype]\n", "blocking(['filter'])"},
	} {
		for kind, code := range map[string]string{
			"app":     "<?php\n$app = new Cairo\\App();\n$app->" + c.call + ";\nreturn $app;\n",
			"program": "<?php\n// a program\nCairo\\Config::" + c.call + ";\n",
		} {
			t.Run(setter+" of a "+kind, func(t *testing.T) {
				dir := t.TempDir()
				for name, text := range map[string]string{"cairo.yml": c.yml, "server.php": code} {
					if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
						t.Fatal(err)
					}
				}
				cmd := exec.Command(cairoBin, "run", "server.php")
				cmd.Dir = dir
				out, err := cmd.CombinedOutput()
				want := []string{setter + "() is set in ", "cairo.yml:1 (", "server.php:3"}
				for _, w := range want {
					if err == nil || !strings.Contains(string(out), w) {
						t.Errorf("%v: the error lacks %q:\n%s", err, w, out)
					}
				}
			})
		}
	}
}
