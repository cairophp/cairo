package main

import (
	"errors"
	"flag"
	"os"
	"strconv"

	"github.com/cairophp/cairo/config"
	"github.com/cairophp/cairo/internal/sapi"
	"github.com/cairophp/cairo/internal/spec"
)

// The race detector of cairo serve. It has to be there before PHP compiles
// any code, so --race, CAIRO_RACE and cairo.yml turn it on before PHP
// starts. An App that asks for it in server.php (App::detectRaces()) is
// known only once PHP has run that file, and a program's
// Config::detectRaces() once the program comes to it: the process then
// starts anew in place, before a request thread or a listener is there.
type raceDetector struct {
	on       bool // in this process
	settled  bool // the flag or the environment says which, whatever the App asks
	declared bool // the App asks for it, and this process is without
	before   int  // the races that the process found before it started anew
}

// What a process that starts anew in place tells the next one. Both are
// taken out of the environment as it starts, so no program of the app's and
// no later start has them.
const (
	raceDeclaredEnv = "CAIRO_INTERNAL_RACE"
	racesFoundEnv   = "CAIRO_INTERNAL_RACES"
)

// racesStatus is the exit status of a server that found a race, as of a Go
// program that was built with -race.
const racesStatus = 66

func newRaceDetector(fs *flag.FlagSet, flagged bool, proj project) *raceDetector {
	r := &raceDetector{on: flagged, settled: given(fs, "race") || os.Getenv("CAIRO_RACE") != ""}
	if !r.settled {
		r.on = os.Getenv(raceDeclaredEnv) != "" || proj.detectRaces()
	}
	r.before, _ = strconv.Atoi(os.Getenv(racesFoundEnv))
	_ = os.Unsetenv(raceDeclaredEnv)
	_ = os.Unsetenv(racesFoundEnv)
	return r
}

// raceFromEnv is the default of --race.
func raceFromEnv() bool {
	word := os.Getenv("CAIRO_RACE")
	return word != "" && !config.Off(word)
}

// start turns the detector on and returns the php.ini lines it needs.
func (r *raceDetector) start() string {
	if !r.on {
		sapi.OnRacesAsked(func() bool {
			r.declared = !r.settled
			return r.declared
		})
		return ""
	}
	sapi.DetectRaces()
	return "opcache.jit=disable\n"
}

// errRaceDeclared ends the boot of a process that has to start anew. It has
// no text, so PHP ends server.php and reports nothing.
var errRaceDeclared = errors.New("")

func (r *raceDetector) check(s *spec.Spec) error {
	asked, err := sapi.RacesDeclared(s)
	if err != nil {
		return err
	}
	if asked && !r.on && !r.settled {
		r.declared = true
		return errRaceDeclared
	}
	return nil
}

// restart starts the process anew in place.
func (r *raceDetector) restart() error {
	env := []string{racesFoundEnv + "=" + strconv.Itoa(r.found())}
	if r.declared {
		env = append(env, raceDeclaredEnv+"=1")
	}
	return restartProcess(env...)
}

func (r *raceDetector) found() int { return r.before + sapi.RacesFound() }

// end is what serve returns of a server that was stopped.
func (r *raceDetector) end() error {
	n := r.found()
	if n == 0 {
		return nil
	}
	return exitError{racesStatus, errors.New("the race detector found " + plural(n, "race") + ": see the log")}
}

// exitError ends the process with a status of its own.
type exitError struct {
	status int
	error
}

func (e exitError) Unwrap() error { return e.error }

// statusOf is the exit status for err.
func statusOf(err error) int {
	var exit exitError
	if errors.As(err, &exit) {
		return exit.status
	}
	return 1
}
