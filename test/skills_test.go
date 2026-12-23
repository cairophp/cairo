package test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// `cairo skills publish` writes Cairo's skill into the app in the working
// directory, for Claude Code and for the agents that read .agents/skills,
// and a framework's skill only when the developer names it.
func TestSkillsPublish(t *testing.T) {
	app := t.TempDir()
	publish := func(args ...string) string {
		t.Helper()
		cmd := exec.Command(cairoBin, append([]string{"skills", "publish"}, args...)...)
		cmd.Dir = app
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("cairo skills publish %v: %v\n%s", args, err, out)
		}
		return string(out)
	}

	out := publish()
	for _, dir := range []string{".agents/skills", ".claude/skills"} {
		skill, err := os.ReadFile(filepath.Join(app, filepath.FromSlash(dir), "cairo", "SKILL.md"))
		if err != nil || !strings.HasPrefix(string(skill), "---\nname: cairo\n") || strings.Contains(string(skill), "{{") {
			t.Errorf("%s/cairo/SKILL.md: %v\n%.200s", dir, err, skill)
		}
		for _, f := range []string{"references/concurrency.md", "docs/README.md", "docs/api.md"} {
			if _, err := os.Stat(filepath.Join(app, filepath.FromSlash(dir), "cairo", filepath.FromSlash(f))); err != nil {
				t.Errorf("%s: no %s: %v", dir, f, err)
			}
		}
		if _, err := os.Stat(filepath.Join(app, filepath.FromSlash(dir), "cairo-laravel")); err == nil {
			t.Errorf("%s has the Laravel skill, which nobody asked for", dir)
		}
		if !strings.Contains(out, dir+"/cairo\n") {
			t.Errorf("the output does not name %s/cairo:\n%s", dir, out)
		}
	}

	out = publish("--laravel", "--symfony", "--dir", "skills")
	for _, skill := range []string{"cairo", "cairo-laravel", "cairo-symfony"} {
		if _, err := os.Stat(filepath.Join(app, "skills", skill, "SKILL.md")); err != nil || !strings.Contains(out, "skills/"+skill+"\n") {
			t.Errorf("--dir skills: %s: %v\n%s", skill, err, out)
		}
	}

	cmd := exec.Command(cairoBin, "skills", "publish", "--rails")
	cmd.Dir = app
	if out, err := cmd.CombinedOutput(); err == nil {
		t.Errorf("an unknown flag was taken:\n%s", out)
	}
}
