package test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The profiles that a release's PHP is compiled with: the list of them
// (scripts/pgo-profiles), the script that reads it for the builds, the check
// of a profile before PHP is compiled with it, and the training run that a
// profile is the counts of.

// A release, CI and the builder images ask for the profile of each PHP they
// build, on each libc and architecture: the list has that line for each,
// and no line of a PHP that nothing builds any more.
func TestEveryPHPHasItsProfileLine(t *testing.T) {
	b, err := os.ReadFile("../.github/php-versions.json")
	if err != nil {
		t.Fatal(err)
	}
	var versions []string
	if err := json.Unmarshal(b, &versions); err != nil {
		t.Fatal(err)
	}
	profile := regexp.MustCompile(`^(scratch|ghcr\.io/cairophp/cairo-pgo@sha256:[0-9a-f]{64})\n$`)
	asked := 0
	for _, php := range versions {
		for _, libc := range []string{"musl", "gnu"} {
			for _, arch := range []string{"amd64", "arm64"} {
				out, err := exec.Command("../scripts/pgo-profile.sh", php, libc, arch).CombinedOutput()
				if err != nil || !profile.Match(out) {
					t.Errorf("PHP %s, %s, %s: %v: %s", php, libc, arch, err, out)
				}
				asked++
			}
		}
	}
	list, err := os.ReadFile("../scripts/pgo-profiles")
	if err != nil {
		t.Fatal(err)
	}
	lines := 0
	for _, line := range strings.Split(string(list), "\n") {
		if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "#") {
			lines++
		}
	}
	if lines != asked {
		t.Errorf("scripts/pgo-profiles has %d lines for the %d builds of .github/php-versions.json", lines, asked)
	}
}

// What the list names becomes the image of a FROM, so the script that reads
// it lets through one of this repository's profiles by its digest, or the
// word for none, and stops on everything else.
func TestProfileListNamesOnlyOurImagesByDigest(t *testing.T) {
	script, err := os.ReadFile("../scripts/pgo-profile.sh")
	if err != nil {
		t.Fatal(err)
	}
	digest := strings.Repeat("0123456789abcdef", 4)
	ours := "ghcr.io/cairophp/cairo-pgo@sha256:" + digest
	for name, c := range map[string]struct {
		list string
		want string // what it prints; nothing where it must stop
	}{
		"no profile":            {"8.6.1 musl amd64 scratch\n", "scratch"},
		"a profile":             {"8.6.1 musl amd64 " + ours + "\n", ours},
		"among other lines":     {"# 8.6.1 musl amd64 x\n\n8.6.1 gnu amd64 scratch\n8.6.1 musl amd64 " + ours + "\n8.6.10 musl amd64 scratch\n", ours},
		"a tag":                 {"8.6.1 musl amd64 ghcr.io/cairophp/cairo-pgo:latest\n", ""},
		"a tag and a digest":    {"8.6.1 musl amd64 ghcr.io/cairophp/cairo-pgo:x@sha256:" + digest + "\n", ""},
		"another repository":    {"8.6.1 musl amd64 ghcr.io/other/cairo-pgo@sha256:" + digest + "\n", ""},
		"another registry":      {"8.6.1 musl amd64 example.com/cairophp/cairo-pgo@sha256:" + digest + "\n", ""},
		"a digest too long":     {"8.6.1 musl amd64 " + ours + "0\n", ""},
		"a digest too short":    {"8.6.1 musl amd64 " + ours[:len(ours)-1] + "\n", ""},
		"a digest in capitals":  {"8.6.1 musl amd64 ghcr.io/cairophp/cairo-pgo@sha256:" + strings.ToUpper(digest) + "\n", ""},
		"words behind it":       {"8.6.1 musl amd64 scratch --build-arg PHP_PGO=generate\n", ""},
		"nothing behind it":     {"8.6.1 musl amd64\n", ""},
		"the line twice":        {"8.6.1 musl amd64 scratch\n8.6.1 musl amd64 scratch\n", ""},
		"only in a comment":     {"# 8.6.1 musl amd64 scratch\n", ""},
		"another PHP":           {"8.6.10 musl amd64 scratch\n", ""},
		"another libc and arch": {"8.6.1 gnu amd64 scratch\n8.6.1 musl arm64 scratch\n", ""},
	} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "pgo-profile.sh"), script, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "pgo-profiles"), []byte(c.list), 0o644); err != nil {
			t.Fatal(err)
		}
		out, err := exec.Command(filepath.Join(dir, "pgo-profile.sh"), "8.6.1", "musl", "amd64").Output()
		switch {
		case c.want == "" && (err == nil || len(out) != 0):
			t.Errorf("%s: it printed %q (%v) and must stop with nothing printed", name, out, err)
		case c.want != "" && (err != nil || string(out) != c.want+"\n"):
			t.Errorf("%s: %q, %v, want %q", name, out, err, c.want)
		}
	}
}

// Before PHP is compiled with a profile, scripts/pgo-check.sh takes it only
// when it is the counts of this PHP's own build by this compiler and nothing
// else: gcc reads counts of another version of itself with a warning, finds
// none under another directory's names without a word, and a release would
// be compiled with no profile and say it had one.
func TestProfileIsCheckedBeforePHPIsCompiledWithIt(t *testing.T) {
	// The compiler is a script that says which one it is.
	cc := filepath.Join(t.TempDir(), "cc")
	if err := os.WriteFile(cc, []byte("#!/bin/sh\ncase \"$1\" in\n-dumpmachine) echo x86_64-test-linux ;;\n-dumpfullversion) echo 15.2.0 ;;\nesac\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	check := func(args ...string) ([]byte, error) {
		cmd := exec.Command("../scripts/pgo-check.sh", args...)
		cmd.Env = append(os.Environ(), "CC="+cc)
		return cmd.CombinedOutput()
	}
	if out, err := check("--compiler"); err != nil || string(out) != "x86_64-test-linux 15.2.0\n" {
		t.Fatalf("--compiler: %q, %v", out, err)
	}

	src := filepath.Join(t.TempDir(), "php-9.9.9")
	if err := os.Mkdir(src, 0o755); err != nil {
		t.Fatal(err)
	}
	// gcc names the counts of an object by the object's whole path.
	counts := strings.ReplaceAll(src, "/", "#") + "#Zend#zend_execute.gcda"
	const compiler = "x86_64-test-linux 15.2.0\n"
	for name, c := range map[string]struct {
		files map[string]string
		ok    bool
	}{
		"this build's counts":        {map[string]string{"compiler": compiler, counts: "x"}, true},
		"another compiler's":         {map[string]string{"compiler": "x86_64-test-linux 14.2.0\n", counts: "x"}, false},
		"another machine's":          {map[string]string{"compiler": "aarch64-test-linux 15.2.0\n", counts: "x"}, false},
		"no compiler named":          {map[string]string{counts: "x"}, false},
		"another directory's counts": {map[string]string{"compiler": compiler, "#work#php-9.9.8#Zend#zend_execute.gcda": "x"}, false},
		"a file that is no count":    {map[string]string{"compiler": compiler, counts: "x", "extra": "x"}, false},
		"a hidden file":              {map[string]string{"compiler": compiler, counts: "x", ".extra": "x"}, false},
		"no counts":                  {map[string]string{"compiler": compiler}, false},
		"nothing":                    {map[string]string{}, false},
	} {
		profile := t.TempDir()
		for file, content := range c.files {
			if err := os.WriteFile(filepath.Join(profile, file), []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if out, err := check(profile, src); (err == nil) != c.ok {
			t.Errorf("%s: %v, want ok=%v: %s", name, err, c.ok, out)
		}
	}
	if out, err := check(filepath.Join(t.TempDir(), "none"), src); err == nil {
		t.Errorf("a profile that is not there: %s", out)
	}
}

// The training run (scripts/pgo-train) serves its apps with the binary and
// fails unless every page answered and each server ended by itself: a
// change that breaks a page of the training app, or the server's clean end,
// is found here and not when a profile is made.
func TestTrainingRunServesItsPages(t *testing.T) {
	cmd := exec.Command("go", "run", "./scripts/pgo-train", "-for", "200ms", "-conns", "4", cairoBin)
	cmd.Dir = ".."
	// The trainer needs no cgo, and must build where the tests have no PHP.
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, app := range []string{"scripts/pgo-train", "examples/classic"} {
		if !regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(app) + `: [1-9][0-9]* requests$`).Match(out) {
			t.Errorf("no requests of %s:\n%s", app, out)
		}
	}
}
