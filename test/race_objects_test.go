package test

import (
	"strings"
	"testing"
)

const raceObjectsApp = "testdata/race-objects/server.php"

// A service keeps a request's state in $this: the mistakes of a static, and
// each is reported once.
func TestRaceDetectorOnObjects(t *testing.T) {
	s := runRaces(t, nil, raceObjectsApp, "--race")
	const stale, foreign = `msg="race (stale write)"`, `msg="race (another request's value)"`
	for _, c := range []struct{ kind, property, first, second string }{
		{foreign, "Shop::$user", "/user?u=a", "/user?u=b"},
		{stale, "Counting::$hits", "/hit?u=a", "/hit"},
		{stale, "Shop::$whole", "/whole?u=a", "/whole?u=b"},
		{stale, "Shop::$rows", "/flush?u=a", "/log?u=b"},
		{foreign, "Shop::$sorted", "/sorted?u=a", "/sorted?u=b"},
		{stale, "Shop::$dynamic", "/dynamic?u=a", "/dynamic"},
		{foreign, "Mailer::$to", "/mail?u=a", "/mail?u=b"},
		{stale, "Shop::$note", "/unset?u=a", "/note?u=b"},
		{foreign, nameless(t, raceObjectsApp, 0), "/nameless?n=0&u=a", "/nameless?n=0&u=b"},
		{foreign, nameless(t, raceObjectsApp, 1), "/nameless?n=1&u=a", "/nameless?n=1&u=b"},
	} {
		before := len(s.races())
		s.overlap(t, c.first, c.second)
		s.overlap(t, c.first, c.second) // told once
		s.wait(t, before+1)
		if found := s.races()[before]; !strings.Contains(found, c.kind+" property="+c.property+" ") {
			t.Errorf("%s: want a report of %s with %s, got:\n%s", c.first, c.property, c.kind, found)
		}
	}
	// A service that a request made is watched once another has used it.
	s.get(t, "/late?u=a")
	s.overlap(t, "/late?u=a", "/late?u=b")
	s.get(t, "/tasks")
	if got := s.stop(t); got != 66 {
		t.Errorf("exit status %d, want 66", got)
	}
	for _, property := range []string{"Late::$user", "Order::$total"} {
		if !strings.Contains(s.logs.String(), "property="+property+" ") {
			t.Errorf("no report of %s", property)
		}
	}
	if n := len(s.races()); n != 12 {
		t.Errorf("want 12 reports, one for each property, got %d:\n%s", n, strings.Join(s.races(), ""))
	}
	if !strings.Contains(s.races()[0], "through an object they share") {
		t.Errorf("no hint for an object: %s", s.races()[0])
	}
}

// An object that one request has to itself, a connection that a pool hands
// on, what requests share on purpose: no report.
func TestRaceDetectorIsQuietOnObjects(t *testing.T) {
	s := runRaces(t, nil, raceObjectsApp, "--race")
	for range 3 {
		for _, path := range []string{"steps", "memo", "cache", "readonly", "own", "pool", "undeclared", "used"} {
			s.overlap(t, "/"+path+"?u=a", "/"+path+"?u=b")
		}
		s.overlap(t, "/own?u=a", "/pool?u=b")
		s.overlap(t, "/moved?u=a", "/move")
		s.overlap(t, "/kept?u=a", "/put")
		s.get(t, "/parts")
	}
	if got, want := s.get(t, "/used?u=a"), "a1|a1|a1|a1|a2|a2|a2|a2|"; got != want {
		t.Errorf("/used: got %q, want %q", got, want)
	}
	if got := s.get(t, "/move") + " " + s.get(t, "/put"); got != "3231 refused" {
		t.Errorf("the changes that are none: %s", got)
	}
	if got := s.stop(t); got != 0 {
		t.Errorf("exit status %d, want 0\n%s", got, s.logs.String())
	}
	if found := s.races(); len(found) != 0 {
		t.Errorf("reports of no race:\n%s", strings.Join(found, ""))
	}
}

// Hooked, virtual and lazy properties are PHP's to use as without the
// detector.
func TestRaceDetectorAndPropertyHooks(t *testing.T) {
	if phpVersionID(t) < 80400 {
		t.Skip("PHP has property hooks from 8.4 on")
	}
	s := runRaces(t, nil, raceObjectsApp, "--race")
	for _, u := range []string{"ada", "bob", "ada"} {
		if got, want := s.get(t, "/hooks?u="+u), u+"!v"+u+"!11"; got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
	if got := s.stop(t); got != 0 {
		t.Errorf("exit status %d, want 0\n%s", got, s.logs.String())
	}
}
