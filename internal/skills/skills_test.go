package skills

import (
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestVersions(t *testing.T) {
	for in, want := range map[string][2]string{
		"v0.15.1":       {"0.15.1", "0.15"},
		"0.16.0":        {"0.16.0", "0.16"},
		"v0.16.0-rc.1":  {"0.16.0-rc.1", "0.16"},
		"dev":           {"dev", "dev"},
		"v0.15.1-dirty": {"0.15.1-dirty", "0.15"},
	} {
		if full, minor := versions(in); full != want[0] || minor != want[1] {
			t.Errorf("%s: %s %s, want %v", in, full, minor, want)
		}
	}
}

var (
	frontmatter = regexp.MustCompile(`(?s)^---\nname: ([a-z0-9-]+)\ndescription: ([^\n]+)\n---\n`)
	link        = regexp.MustCompile(`\]\(([^)#\s]+)(#[^)]*)?\)`)
)

// Every skill is one that agents take: a name that is its directory's, a
// description they can match on, every version filled in, and every link
// to a file of the skills.
func TestSkillsAreWellFormed(t *testing.T) {
	files, err := Files([]Framework{Laravel, Symfony}, "v0.15.1")
	if err != nil {
		t.Fatal(err)
	}
	for _, skill := range []string{"cairo", "cairo-laravel", "cairo-symfony"} {
		m := frontmatter.FindStringSubmatch(files[skill+"/SKILL.md"])
		if m == nil {
			t.Errorf("%s/SKILL.md has no frontmatter of a name and a description", skill)
			continue
		}
		if m[1] != skill {
			t.Errorf("%s/SKILL.md is named %q", skill, m[1])
		}
		if d := m[2]; len(d) > 1024 || strings.ContainsAny(d, "<>") {
			t.Errorf("%s: a description of %d bytes, or with angle brackets: %s", skill, len(d), d)
		}
	}
	for p, content := range files {
		if strings.Contains(content, "{{") {
			t.Errorf("%s has a placeholder left", p)
		}
		for _, l := range link.FindAllStringSubmatch(content, -1) {
			target := l[1]
			if strings.Contains(target, "://") {
				continue
			}
			if _, ok := files[path.Join(path.Dir(p), target)]; !ok {
				t.Errorf("%s links to %s, which no skill has", p, target)
			}
		}
	}
	for _, page := range []string{"cairo/docs/README.md", "cairo/docs/api.md", "cairo/docs/laravel.md", "cairo/docs/command-line.md"} {
		if files[page] == "" {
			t.Errorf("the docs have no %s: run scripts/skills-docs.sh", page)
		}
	}
	if !strings.Contains(files["cairo/references/deploy.md"], "ghcr.io/cairophp/cairo:0.15") {
		t.Error("deploy.md does not pin the release's minor")
	}
}

func TestPublish(t *testing.T) {
	app := t.TempDir()
	dirs := []string{filepath.Join(app, ".agents", "skills"), filepath.Join(app, ".claude", "skills")}
	mine := filepath.Join(dirs[0], "cairo", "NOTES.md")
	if err := os.MkdirAll(filepath.Dir(mine), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mine, []byte("the app's own"), 0o644); err != nil {
		t.Fatal(err)
	}
	stale := filepath.Join(dirs[1], "cairo", "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(stale), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stale, []byte("an older release's"), 0o644); err != nil {
		t.Fatal(err)
	}

	written, err := Publish(dirs, []Framework{Laravel}, "v0.15.1")
	if err != nil {
		t.Fatal(err)
	}
	if len(written) != 4 || !strings.HasSuffix(written[1], ".agents/skills/cairo-laravel") {
		t.Errorf("written: %v", written)
	}
	for _, dir := range dirs {
		for _, f := range []string{"cairo/SKILL.md", "cairo/references/http.md", "cairo-laravel/SKILL.md"} {
			b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(f)))
			if err != nil || len(b) == 0 {
				t.Errorf("%s/%s: %v", dir, f, err)
			}
		}
		if _, err := os.Stat(filepath.Join(dir, "cairo-symfony")); err == nil {
			t.Errorf("%s has the skill of a framework the app is not on", dir)
		}
	}
	if b, _ := os.ReadFile(stale); !strings.Contains(string(b), "v0.15.1") {
		t.Error("an older SKILL.md was not replaced")
	}
	if b, _ := os.ReadFile(mine); string(b) != "the app's own" {
		t.Error("a file of the app's was touched")
	}
}

// A skills directory is written through a root: a link inside it that
// leads out of it is not followed.
func TestPublishStaysInItsDirectory(t *testing.T) {
	app, outside := t.TempDir(), t.TempDir()
	dir := filepath.Join(app, ".claude", "skills")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "cairo")); err != nil {
		t.Fatal(err)
	}
	if _, err := Publish([]string{dir}, nil, "v0.15.1"); err == nil {
		t.Error("published through a link that leads out")
	}
	if left, _ := os.ReadDir(outside); len(left) != 0 {
		t.Errorf("wrote %d entries outside the skills directory", len(left))
	}
}
