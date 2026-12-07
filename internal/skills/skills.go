// Package skills holds the skills that tell the coding agents of an app's
// developers how to build on Cairo (a SKILL.md with its reference files, the
// form that Claude Code, Codex, Copilot, Cursor and Gemini CLI read), and
// writes them into an app: `cairo skills publish`. They are in the binary,
// so the skills an app gets describe the release that serves it.
package skills

import (
	"embed"
	"io/fs"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/cairophp/cairo/internal/codegen"
)

//go:embed cairo cairo-laravel cairo-symfony
var embedded embed.FS

// Dirs are where agents look for the skills of a project: .agents/skills is
// shared by Codex, Copilot, Cursor, Gemini CLI and others, and Claude Code
// reads .claude/skills.
var Dirs = []string{".agents/skills", ".claude/skills"}

// A Framework has a skill of its own, which the app's developer asks for
// (`--laravel`, `--symfony`) beside Cairo's.
type Framework string

const (
	Laravel Framework = "laravel"
	Symfony Framework = "symfony"
)

// Files are the skills to publish, by their path under a skills directory:
// Cairo's own and the frameworks'. version is the binary's, which the skills
// name for the image tags and packages to pin.
func Files(frameworks []Framework, version string) (map[string]string, error) {
	full, minor := versions(version)
	names := []string{"cairo"}
	for _, f := range frameworks {
		names = append(names, "cairo-"+string(f))
	}
	out := make(map[string]string)
	for _, name := range names {
		err := fs.WalkDir(embedded, name, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			b, err := embedded.ReadFile(p)
			if err != nil {
				return err
			}
			s := strings.ReplaceAll(string(b), "{{version}}", full)
			out[p] = strings.ReplaceAll(s, "{{minor}}", minor)
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

var release = regexp.MustCompile(`^v?(([0-9]+\.[0-9]+)\.[0-9]+(-[0-9A-Za-z.-]+)?)$`)

// versions is the version a release's skills name (0.15.1) and its minor
// (0.15). A build that is not a release names itself, as `cairo version`
// does.
func versions(version string) (full, minor string) {
	if m := release.FindStringSubmatch(version); m != nil {
		return m[1], m[2]
	}
	return version, version
}

// Publish writes the skills into each of dirs, through a root of each, and
// returns the directories of the skills it wrote. A file of a skill is
// replaced; a file that is no skill's is left alone.
func Publish(dirs []string, frameworks []Framework, version string) ([]string, error) {
	files, err := Files(frameworks, version)
	if err != nil {
		return nil, err
	}
	list := make([]codegen.File, 0, len(files))
	for p, content := range files {
		list = append(list, codegen.File{Path: p, Content: content})
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Path < list[j].Path })
	var written []string
	for _, dir := range dirs {
		if err := codegen.Write(dir, list); err != nil {
			return written, err
		}
		written = append(written, path.Join(filepath.ToSlash(dir), "cairo"))
		for _, f := range frameworks {
			written = append(written, path.Join(filepath.ToSlash(dir), "cairo-"+string(f)))
		}
	}
	return written, nil
}
