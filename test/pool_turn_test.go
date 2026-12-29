package test

import "testing"

// The place of a dropped connection goes to the task that has waited the
// longest, as a returned connection does, also when another asks before that
// task has run again. When its new connection cannot be opened, the place
// goes on to the next, and the pool's count is right afterwards.
func TestPoolHandsADroppedPlaceOn(t *testing.T) {
	const want = `the first to wait: the database is not there
the second to wait: connection 3
the one that dropped it: connection 3
{"open":1,"idle":1,"waiting":0,"max":1}
`
	got := runCLI(t, cliRun{args: []string{"php", "testdata/pool-turn/script.php"}})
	if got.stdout != want {
		t.Errorf("got:\n%s\nwant:\n%s\n%s", got.stdout, want, got.stderr)
	}
}
