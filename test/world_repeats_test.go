package test

import (
	"fmt"
	"testing"
)

// A package registers a stream wrapper, a stream filter and a class alias
// once and remembers it in a static. 20 requests on ONE thread take 20
// apps, whose worlds each start with that static as declared: every app
// registers, and each must succeed and use what it registered, though the
// thread has the names from the first. Another class for a name is still
// refused.
func TestWorldsRegisterTheSameNamesAgain(t *testing.T) {
	addr := startWorlds(t, "fibers", 1)
	const n = 20
	type answer struct {
		App               int
		Registered, Again bool
		Read, Alias       string
		Refused           []bool
	}
	apps := map[int]bool{}
	for i, r := range together[answer](t, n, func(int) string { return fmt.Sprintf("http://%s/package", addr) }) {
		apps[r.App] = true
		if !r.Registered || r.Again || r.Read != "HELLO" || r.Alias != "PackageStream" {
			t.Errorf("request %d: %+v, want an app that registered once and reads HELLO through its wrapper and filter", i, r)
		}
		if len(r.Refused) != 3 || !r.Refused[0] || !r.Refused[1] || !r.Refused[2] {
			t.Errorf("request %d: another class for the wrapper, the filter and the alias: refused %v, want all three", i, r.Refused)
		}
	}
	if len(apps) != n {
		t.Errorf("%d apps served the %d requests, want one each", len(apps), n)
	}
}
