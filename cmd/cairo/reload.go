package main

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/cairophp/cairo/internal/core"
	"github.com/cairophp/cairo/internal/filewatch"
)

// How often --watch looks at the files.
const watchInterval = 250 * time.Millisecond

// reload gives the server the code that is on disk now. It logs what came
// of it, but for core.ErrDeclarationChanged (server.php declares other
// servers, routes or settings, which need a new process), which is its
// caller's to handle.
func reload(engine *core.Engine, log *slog.Logger, because string) error {
	start := time.Now()
	err := engine.Reload()
	switch {
	case err == nil:
		log.Info("php code reloaded", "because", because, "took", time.Since(start).Round(time.Millisecond).String())
	case errors.Is(err, core.ErrDeclarationChanged):
	case errors.Is(err, core.ErrRestartNeeded):
		// The engine has reported it: the server starts anew in place, and
		// has the new code then.
	default:
		log.Error("php code not reloaded", "because", because, "err", err)
	}
	return err
}

// reloadOnSignal reloads the code at each SIGUSR1, until the engine stops:
// how a deploy puts new code in a running server. A program runs once, so
// its new code needs a new process: it is asked for on restart.
func reloadOnSignal(engine *core.Engine, log *slog.Logger, restart chan<- struct{}) {
	asked := make(chan os.Signal, 1)
	signal.Notify(asked, syscall.SIGUSR1)
	go func() {
		defer signal.Stop(asked)
		for {
			select {
			case <-asked:
				if engine.MainHandles(syscall.SIGUSR1) {
					continue // and Cairo does nothing for it
				}
				if engine.HasMain() {
					ask(restart, log, "signal", newProgram)
					continue
				}
				if err := reload(engine, log, "signal"); errors.Is(err, core.ErrDeclarationChanged) {
					log.Error("php code not reloaded", "because", "signal", "err", err)
				}
			case <-engine.Stopping():
				return
			}
		}
	}()
}

// watch reloads the code whenever a file under paths changes from seen,
// until ctx ends. A change that only a new process can serve (another
// declaration, a .env file) is asked for on restart.
func watch(ctx context.Context, engine *core.Engine, log *slog.Logger, paths []string, seen filewatch.Snapshot, settings []string, restart chan<- struct{}) {
	go func() {
		filewatch.Watch(ctx, paths, seen, watchInterval, func(changed []string) {
			because := changed[0]
			if len(changed) > 1 {
				because += " and " + plural(len(changed)-1, "other file")
			}
			why := ""
			switch {
			case environment(changed):
				why = "the environment files changed, and what PHP has put in the process's environment stays there"
			case slices.ContainsFunc(changed, func(path string) bool { return slices.Contains(settings, path) }):
				why = "cairo.yml or its php.ini changed, which PHP read as it started"
			case engine.HasMain():
				why = newProgram
			case errors.Is(reload(engine, log, because), core.ErrDeclarationChanged):
				why = "server.php declares other servers, routes or settings"
			default:
				return
			}
			ask(restart, log, because, why)
		})
	}()
}

// nextChange waits, under --watch, for a file to change after the program
// has ended by itself: with an error in the code that was just saved, most
// often. It reports false when there is nothing to watch, and when a signal
// ends the wait.
func nextChange(paths []string, seen filewatch.Snapshot, log *slog.Logger, why error) bool {
	if paths == nil {
		return false
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	log.Info("waiting for a change to run the program again", "status", cmp.Or(why, error(&core.MainStatus{})))
	changed := make(chan string, 1)
	go filewatch.Watch(ctx, paths, seen, watchInterval, func(files []string) {
		select {
		case changed <- files[0]:
		default:
		}
	})
	select {
	case because := <-changed:
		log.Info("restarting in place", "because", because)
		return true
	case <-ctx.Done():
		return false
	}
}

// newProgram is why a program's new code needs a new process.
const newProgram = "a program runs once, and goes on with the code it began with"

// ask has the process start anew in place, once.
func ask(restart chan<- struct{}, log *slog.Logger, because, why string) {
	log.Info("restarting in place", "because", because, "why", why)
	select {
	case restart <- struct{}{}:
	default:
	}
}

// environment reports whether a .env file is among paths. A library that
// reads one (vlucas/phpdotenv, as Laravel uses it) puts its values in the
// process's environment with putenv() and leaves alone what is set there
// already: a thread that starts later would keep the old values.
func environment(paths []string) bool {
	for _, path := range paths {
		if name := filepath.Base(path); name == ".env" || strings.HasPrefix(name, ".env.") {
			return true
		}
	}
	return false
}

func plural(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return strconv.Itoa(n) + " " + what + "s"
}

// watchPaths is what --watch looks at: the paths that were named, or the
// app's directory, and always the server file itself.
func watchPaths(serverFile string, named []string) ([]string, error) {
	file, err := filepath.Abs(serverFile)
	if err != nil {
		return nil, err
	}
	if len(named) == 0 {
		if fi, err := os.Stat(file); err == nil && fi.IsDir() {
			return []string{appDir(file)}, nil
		}
		return []string{appDir(filepath.Dir(file))}, nil
	}
	paths := []string{file}
	for _, path := range named {
		abs, err := filepath.Abs(path)
		if err != nil {
			return nil, err
		}
		paths = append(paths, abs)
	}
	return paths, nil
}

// appDir is dir, or its parent when the parent has a composer.json and dir
// does not: a framework's front controller (public/index.php) is served
// from a directory below the app's code.
func appDir(dir string) string {
	if _, err := os.Stat(filepath.Join(dir, "composer.json")); err == nil {
		return dir
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(dir), "composer.json")); err == nil {
		return filepath.Dir(dir)
	}
	return dir
}
