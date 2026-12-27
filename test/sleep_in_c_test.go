package test

import (
	"strings"
	"testing"
)

// Cairo\sleep() and the hooked sleeps of a fiber of a request park from C
// (cairo_sleep() in under.c), which reads the fiber's context itself. It
// sleeps as Waits::sleep() does, for every time and under every context,
// and leaves the wait to PHP where no fiber of a request runs.
func TestASleepParksFromC(t *testing.T) {
	const script = "testdata/sleep-in-c/sleeps.php"
	want := strings.Join([]string{
		`in the script: true after its time`,
		`in a task: true after its time`,
		`no time: true at once`,
		`a negative time: true at once`,
		`no number: true at once`,
		`past its deadline: Cairo\Context\DeadlineExceeded after its time`,
		`thirty years under a deadline: Cairo\Context\DeadlineExceeded after its time`,
		`for ever under a deadline: Cairo\Context\DeadlineExceeded after its time`,
		`under an ended context: Cairo\Context\Canceled at once`,
		`canceled meanwhile: Cairo\Context\Canceled after its time`,
		`in a fiber of the script: true at once`,
	}, "\n") + "\n"
	got := runCLI(t, cliRun{args: []string{"php", script}})
	if got.status != 0 || got.stdout != want {
		t.Errorf("status %d, stderr %q, stdout:\n%s\nwant:\n%s", got.status, got.stderr, got.stdout, want)
	}
	// With no scheduler nothing parks: the thread sleeps.
	got = runCLI(t, cliRun{
		args: []string{"php", "-r", `var_dump(cairo_sleep(0.01)); $t = hrtime(true); Cairo\sleep(0.03); var_dump(hrtime(true) - $t >= 30_000_000);`},
		env:  []string{"CAIRO_SCHEDULER=off"},
	})
	if got.status != 0 || got.stdout != "bool(false)\nbool(true)\n" {
		t.Errorf("with no scheduler: status %d, stdout %q, stderr %q", got.status, got.stdout, got.stderr)
	}
}
