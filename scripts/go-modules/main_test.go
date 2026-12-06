package main

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

// moduleDir is a directory with a go.mod that names path.
func moduleDir(t *testing.T, gomod string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(gomod), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestParseTakesAModuleOrItsDirectory(t *testing.T) {
	dir := moduleDir(t, "module example.com/billing\n\ngo 1.27\n")
	for arg, want := range map[string]added{
		"github.com/acme/geo@v1.2.0":                             {Path: "github.com/acme/geo", Version: "v1.2.0"},
		"github.com/acme/geo/v2@v2.0.1-rc.1":                     {Path: "github.com/acme/geo/v2", Version: "v2.0.1-rc.1"},
		"github.com/Acme/geo@v0.0.0-20261206160300-0123456789ab": {Path: "github.com/Acme/geo", Version: "v0.0.0-20261206160300-0123456789ab"},
		dir: {Path: "example.com/billing", Dir: dir},
	} {
		got, err := parse(arg)
		if err != nil || got != want {
			t.Errorf("parse(%q) = %+v, %v; want %+v", arg, got, err, want)
		}
	}
}

func TestParseRefusesWhatIsNoModule(t *testing.T) {
	refused := []string{
		"",
		"github.com/acme/geo",        // no version, and no directory
		"github.com/acme/geo@",       // an empty version
		"github.com/acme/geo@latest", // not a full version
		"github.com/acme/geo@main",
		"github.com/acme/geo@v1",
		"github.com/acme/geo@v1.2.0@v1.3.0",
		"github.com/acme/geo@v2.0.0",    // v2 needs /v2 in the path
		"github.com/acme/geo@v1.2.0 -x", // a space
		"github.com/ac me/geo@v1.2.0",
		"github.com/acme/geo\"@v1.2.0", // a quote
		"github.com/acme/geo`@v1.2.0",
		"github.com/acme/geo\n@v1.2.0",
		"github.com/acme/$(id)@v1.2.0",
		"github.com/acme/geo;id@v1.2.0",
		"-modfile=/etc/passwd@v1.2.0", // a leading dash
		"-u",
		"--",
		"github.com/acme/../geo@v1.2.0", // ..
		"../geo",
		"./geo",
		"geo@v1.2.0", // no domain
		"os/exec@v1.2.0",
		"/",                                // a directory with no go.mod
		filepath.Join(t.TempDir(), "none"), // no such directory
		moduleDir(t, "go 1.27\n"),          // a go.mod that names no module
		moduleDir(t, "module \"example.com/a b\"\n"),
		moduleDir(t, "module -modfile\n"),
		moduleDir(t, "module example.com/billing\n") + "/", // not as Clean writes it
	}
	for _, arg := range refused {
		if got, err := parse(arg); err == nil {
			t.Errorf("parse(%q) = %+v, want it refused", arg, got)
		}
	}
}

// The file of imports holds the checked paths and nothing else.
func TestSourceImportsTheModules(t *testing.T) {
	mods := []added{{Path: "github.com/acme/geo", Version: "v1.2.0"}, {Path: "example.com/billing", Dir: "/app/go"}}
	file, err := parser.ParseFile(token.NewFileSet(), "zz_modules.go", source(mods), 0)
	if err != nil {
		t.Fatalf("the file does not parse: %v\n%s", err, source(mods))
	}
	if len(file.Imports) != len(mods) {
		t.Fatalf("%d imports, want %d", len(file.Imports), len(mods))
	}
	for i, imp := range file.Imports {
		path, err := strconv.Unquote(imp.Path.Value)
		if err != nil || path != mods[i].Path || imp.Name.Name != "_" {
			t.Errorf("import %d is %s %s, want _ %q", i, imp.Name, imp.Path.Value, mods[i].Path)
		}
	}
}
