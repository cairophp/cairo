package test

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

// sleepsOnThread sleeps with Cairo\sleep() for each time it is given and
// prints how long each took. The test runs it with no scheduler, so no fiber
// is there and the thread itself sleeps, as it does in server.php while a
// server starts and in an offload() job.
const sleepsOnThread = `<?php

declare(strict_types=1);

echo "ready\n";
foreach (array_slice($argv, 1) as $time) {
    $seconds = ['INF' => INF, 'NAN' => NAN][$time] ?? (float) $time;
    $start = hrtime(true);
    Cairo\sleep($seconds);
    printf("%.3f\n", (hrtime(true) - $start) / 1e9);
}
`

// Outside a fiber Cairo\sleep() sleeps for the time it is given, as inside
// one: the whole seconds and the rest, and no time for less than none or
// for what is no number.
func TestSleepOutsideAFiber(t *testing.T) {
	script := filepath.Join(t.TempDir(), "sleeps.php")
	if err := os.WriteFile(script, []byte(sleepsOnThread), 0o644); err != nil {
		t.Fatal(err)
	}
	times := []struct {
		time        string
		least, most float64
	}{{"-1", 0, 1}, {"NAN", 0, 1}, {"0", 0, 1}, {"0.05", 0.05, 2}, {"1.05", 1.05, 5}}
	args := []string{script}
	for _, c := range times {
		args = append(args, c.time)
	}
	s := startSignalled(t, []string{"CAIRO_SCHEDULER=off"}, args...)
	for _, c := range times {
		took, err := strconv.ParseFloat(s.line(), 64)
		if err != nil || took < c.least || took > c.most {
			t.Fatalf("Cairo\\sleep(%s) took %v s (%v), want %v to %v; stderr %q", c.time, took, err, c.least, c.most, s.stderr.String())
		}
	}
	if rest, state := s.end(); rest != "" || state.ExitCode() != 0 {
		t.Errorf("after the sleeps: %q, status %d, stderr %q", rest, state.ExitCode(), s.stderr.String())
	}
}

// A sleep that a number of microseconds in 32 bits does not count, more
// than 71 minutes or for ever, is still a sleep: half a second later the
// script is in it.
func TestSleepOutsideAFiberForLong(t *testing.T) {
	script := filepath.Join(t.TempDir(), "sleeps.php")
	if err := os.WriteFile(script, []byte(sleepsOnThread), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, long := range []string{"4295", "INF"} {
		t.Run(long, func(t *testing.T) {
			s := startSignalled(t, []string{"CAIRO_SCHEDULER=off"}, script, long)
			select {
			case line, more := <-s.lines:
				t.Fatalf("Cairo\\sleep(%s) ended at once: printed %q, still running %v; stderr %q", long, line, more, s.stderr.String())
			case <-time.After(500 * time.Millisecond):
			}
		})
	}
}
