package main

import (
	"flag"
	"fmt"
	"os"
	"slices"
)

// modeFlag is --mode: how the servers' threads run requests. It reaches PHP
// as cairo.yml's app.mode does, in its place: what makes handlers for the
// mode (a framework's runner) asks the App for a mode that was set for it,
// and code that sets another one is refused with both places named. Code that
// asked for a mode may not be right in another, so the flag does not go over
// it in silence, as --threads may.
type modeFlag string

func (m *modeFlag) String() string { return string(*m) }

func (m *modeFlag) Set(v string) error {
	switch v {
	case "fiber", "fibers":
		*m = "fibers"
	case "isolated", "classic":
		*m = modeFlag(v)
	default:
		return fmt.Errorf("fiber, isolated or classic")
	}
	return nil
}

func addModeFlag(fs *flag.FlagSet) *modeFlag {
	mode := new(modeFlag)
	fs.Var(mode, "mode", "how the servers run requests: fiber (many at once on a thread, the default), isolated (one at a time on a thread, the app stays in memory) or classic (a fresh PHP for each, as PHP-FPM; the default of a folder) (overrides cairo.yml)")
	return mode
}

// in is declaration, what the App of each thread starts from, with the flag's
// mode instead of the file's.
func (m modeFlag) in(declaration map[string]any) map[string]any {
	if m == "" {
		return declaration
	}
	if declaration == nil {
		declaration = map[string]any{"app": [][]any{}, "http": []map[string]any{}, "grpc": []map[string]any{}}
	}
	calls := slices.DeleteFunc(declaration["app"].([][]any), func(call []any) bool { return call[0] == "concurrency" })
	declaration["app"] = append(calls, []any{"concurrency", []any{string(m)}, "--mode"})
	return declaration
}

// fits refuses a folder in another mode than its own: the scripts of a site
// declare their functions and classes in every request that runs them, which
// PHP lets a thread do once.
func (m modeFlag) fits(file string) error {
	if m == "" || m == "classic" {
		return nil
	}
	if info, err := os.Stat(file); err != nil || !info.IsDir() {
		return nil
	}
	return fmt.Errorf("--mode %s is for a file that makes its servers: the scripts of a folder (%s) run in classic mode, each request in a fresh PHP", m, file)
}

// servesFile says whether `cairo run --mode classic` serves file to each
// request, as PHP-FPM would, instead of running it once: one that makes no
// servers of its own.
func (m modeFlag) servesFile() bool { return m == "classic" }
