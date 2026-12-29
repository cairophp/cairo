package sapi

/*
#include "race.h"
*/
import "C"

import (
	"context"
	"strconv"
	"strings"
	"sync"

	"github.com/cairophp/cairo/internal/core"
	"github.com/cairophp/cairo/internal/spec"
	"github.com/cairophp/cairo/internal/wire"
)

// The race detector: `cairo serve --race`, App::detectRaces(). race.c
// watches the properties that a thread's tasks share and says what it saw;
// this file logs it, a property once for the process, and counts.

// races is the detector of a server that has it on, and nil in every other.
var races *raceLog

// racesMax is how many properties are remembered as reported.
const racesMax = 1000

type raceLog struct {
	mu     sync.Mutex
	ignore map[string]bool // Class::$property, from App::detectRaces()
	told   map[string]bool
	found  int
}

func init() {
	registerC(&C.cairo_race_handover)
	registerPHP("races.php")
	core.RegisterOp("races.ask", func(_ context.Context, payload []byte) (any, error) {
		var asked raceDeclaration
		if err := wire.Unmarshal(payload, &asked); err != nil {
			return nil, err
		}
		if races == nil {
			return onRacesAsked != nil && onRacesAsked(), nil
		}
		races.leaveOut(asked.Ignore)
		return false, nil
	})
}

// onRacesAsked is told that a program asks for the detector in a process
// that is without, and says whether the process starts anew with it.
var onRacesAsked func() bool

// OnRacesAsked sets what a program's Config::detectRaces() comes to, before
// the engine starts.
func OnRacesAsked(ask func() bool) { onRacesAsked = ask }

// DetectRaces turns the race detector on in the server that is about to
// start. PHP's JIT has to be off in it: PHP refuses to have it beside the
// detector's handlers of opcodes.
func DetectRaces() {
	if races != nil {
		return
	}
	races = &raceLog{ignore: map[string]bool{}, told: map[string]bool{}}
	registerC(&C.cairo_race)
	core.RegisterStart(races.start)
}

// RacesFound is how many properties the detector has reported.
func RacesFound() int {
	if races == nil {
		return 0
	}
	races.mu.Lock()
	defer races.mu.Unlock()
	return races.found
}

// raceDeclaration is what App::detectRaces() set.
type raceDeclaration struct {
	On     bool     `json:"on"`
	Ignore []string `json:"ignore"`
}

// RacesDeclared reports whether the App asks for the detector.
func RacesDeclared(s *spec.Spec) (bool, error) {
	var declared raceDeclaration
	err := s.Section("races", &declared)
	return declared.On, err
}

func (r *raceLog) start(e *core.Engine) error {
	var declared raceDeclaration
	if err := e.Spec().Section("races", &declared); err != nil {
		return err
	}
	r.leaveOut(declared.Ignore)
	core.Logger().Info("race detector on: for development and tests, PHP's JIT is off with it")
	return nil
}

// leaveOut has the detector say nothing of these properties.
func (r *raceLog) leaveOut(properties []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, name := range properties {
		r.ignore[strings.TrimPrefix(name, `\`)] = true
	}
}

// first reports whether nothing was reported of property yet, and counts it.
func (r *raceLog) first(property string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ignore[property] || r.told[property] || len(r.told) >= racesMax {
		return false
	}
	r.told[property] = true
	r.found++
	return true
}

// goRaceFound is race.c's report of a race, on the PHP thread that saw it.
//
//export goRaceFound
func goRaceFound(found *C.cairo_race_found) {
	property := className(found) + "::$" + C.GoString(found.property)
	if !races.first(property) {
		return
	}
	first, between, last := place(&found.first), place(&found.between), place(&found.last)
	if found.kind == C.CAIRO_RACE_FOREIGN {
		core.Logger().Warn("race (another request's value)", "property", property,
			"set", first, "changed", between, "used", last,
			"hint", foreignHint(bool(found.object)))
		return
	}
	hint := `a task wrote what it had made of an old value, and the other change is lost: change it in one step (++, .=, [$key] =), or hold a Cairo\Sync\Mutex from the read to the write`
	if found.nothing {
		hint = `two tasks found it empty and both filled it: make it once, with Cairo\Sync\Once`
	}
	core.Logger().Warn("race (stale write)", "property", property,
		"read", first, "changed", between, "written", last, "hint", hint)
}

func foreignHint(object bool) string {
	if object {
		return `one request's value reached another through an object they share: pass it as an argument, or keep it on the Request or in its Context`
	}
	return `one request's value reached another: keep it on the Request, in its Context, or in a static registered with Cairo\RequestLocal`
}

// className is the name of the property's class. All classes without one have
// the same name, so where such a class is written belongs to it.
func className(found *C.cairo_race_found) string {
	name := C.GoString(found.cls)
	if found.cls_file == nil {
		return name
	}
	return name + "(" + C.GoString(found.cls_file) + ":" + strconv.Itoa(int(found.cls_line)) + ")"
}

// place is a line of the app's code, with the one that called its function.
func place(s *C.cairo_race_spot) string {
	at := C.GoString(s.file) + ":" + strconv.Itoa(int(s.line))
	if s.caller == nil {
		return at
	}
	return at + " (called at " + C.GoString(s.caller) + ":" + strconv.Itoa(int(s.caller_line)) + ")"
}

var raceWorlds sync.Once

// goRaceWorlds is told that a thread's requests run in worlds, where the
// detector watches nothing.
//
//export goRaceWorlds
func goRaceWorlds() {
	raceWorlds.Do(func() {
		core.Logger().Info(`race detector: this app's requests run in worlds (Cairo\World), each with values of its own, so nothing is watched`)
	})
}
