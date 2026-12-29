package test

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// `go test ./test` runs the suite in several processes at once: most tests
// wait for most of their time (a sleep that must not block, a deadline), so
// one after another they took ten minutes and two of a machine's CPUs did
// nothing. Processes and not t.Parallel(), because each has a greeter server
// of its own (serveGreeter): a test that measures how long its requests take
// on that server's one PHP thread shares it with no other test.
//
// This process then runs no test itself. It starts itself for a few tests
// at a time, in their order in the files, until none is left, and prints
// what each of those runs printed. CAIRO_TEST_PARTS is how many run at once
// (as many as the machine has CPUs, mostParts at most); 1 runs the suite in
// this process, and so does a run that names a few tests with -run.
const (
	partOf    = "CAIRO_TEST_PART" // set in a part: the binary under test
	partTests = 12                // tests that one process runs
	mostParts = 6
)

// aloneTests run once everything else has ended: those that measure what a
// thread of PHP does with a CPU in milliseconds, and the one that keeps every
// CPU busy for ten seconds, beside which 50 queries of a second each took
// three.
var aloneTests = regexp.MustCompile(`^Test(TimeSlice|LargeBodiesToAndFrom)`)

// partsOf is the tests that this run is for and in how many processes at
// once they run.
func partsOf() (tests []string, n int) {
	n = min(runtime.NumCPU(), mostParts)
	if given, err := strconv.Atoi(os.Getenv("CAIRO_TEST_PARTS")); err == nil {
		n = min(given, mostParts)
	}
	pattern := "."
	flag.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "test.run":
			pattern = f.Value.String()
			if strings.Contains(pattern, "/") {
				n = 1 // names a subtest, which a list of tests cannot
			}
		case "test.v", "test.count", "test.timeout", "test.paniconexit0", "test.testlogfile":
		default:
			n = 1 // a profile, a shuffle: one process has it whole
		}
	})
	if n <= 1 {
		return nil, 1
	}
	list, err := exec.Command(os.Args[0], "-test.list", pattern).Output()
	if err != nil {
		return nil, 1 // m.Run says what is wrong with the pattern
	}
	for _, name := range strings.Fields(string(list)) {
		if strings.HasPrefix(name, "Test") {
			tests = append(tests, name)
		}
	}
	if len(tests) <= partTests {
		return nil, 1
	}
	return tests, n
}

// runParts runs the tests, n processes at once, and returns the exit status
// of the whole run.
func runParts(dir string, tests []string, n int) (int, error) {
	began := time.Now()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var (
		shared   sync.Mutex
		runs     int
		failures []string
	)
	run := func(some []string) {
		out, failed := runPart(ctx, dir, some, began)
		shared.Lock()
		defer shared.Unlock()
		runs++
		failures = append(failures, failed...)
		os.Stdout.Write(out)
	}

	var together, alone []string
	for _, name := range tests {
		if aloneTests.MatchString(name) {
			alone = append(alone, name)
		} else {
			together = append(together, name)
		}
	}
	queue := make(chan []string)
	var parts sync.WaitGroup
	for range n {
		parts.Go(func() {
			for some := range queue {
				run(some)
			}
		})
	}
	for some := range slices.Chunk(together, partTests) {
		queue <- some
	}
	close(queue)
	parts.Wait()
	if len(alone) > 0 {
		run(alone)
	}

	fmt.Printf("%d tests in %d processes, %d at once, in %s\n", len(tests), runs, n, time.Since(began).Round(time.Second))
	if len(failures) == 0 {
		return 0, nil
	}
	for _, failure := range failures {
		fmt.Println("failed:", failure)
	}
	return 1, nil
}

var failedTest = regexp.MustCompile(`(?m)^\x16?--- FAIL: (Test\w+)`)

// runPart runs some tests in a process of their own and returns what it
// printed and what failed. The process has a temporary directory of its own,
// because a test looks at what cairo left there, and the time that the run
// which began then has left, so the one that says which test hangs is the
// process that runs it.
func runPart(ctx context.Context, dir string, tests []string, began time.Time) (out []byte, failures []string) {
	args := []string{"-test.run", "^(" + strings.Join(tests, "|") + ")$"}
	flag.Visit(func(f *flag.Flag) {
		value := f.Value.String()
		switch f.Name {
		case "test.run", "test.testlogfile": // the log is for go test's cache, and one file
			return
		case "test.timeout":
			if limit, err := time.ParseDuration(value); err == nil && limit > 0 {
				value = max(limit-time.Since(began), time.Second).String()
			}
		}
		args = append(args, "-"+f.Name+"="+value)
	})
	tmp, err := os.MkdirTemp(dir, "")
	if err != nil {
		return nil, []string{err.Error()}
	}
	cmd := exec.CommandContext(ctx, os.Args[0], args...)
	cmd.Env = append(os.Environ(), partOf+"="+cairoBin, "TMPDIR="+tmp)
	// A process that panics leaves its servers behind, which hold the pipe
	// that is read here: they are of its group and end with it.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second
	out, err = cmd.CombinedOutput()
	if cmd.Process != nil {
		_ = cmd.Cancel()
	}
	if err == nil {
		return out, nil
	}
	for _, m := range failedTest.FindAllSubmatch(out, -1) {
		failures = append(failures, string(m[1]))
	}
	// A process that did not come to its end (a panic, the time limit) ran
	// only some of its tests; what it printed says why.
	if exit := (*exec.ExitError)(nil); len(failures) == 0 || !errors.As(err, &exit) || exit.ExitCode() != 1 {
		failures = append(failures, fmt.Sprintf("a process (%v) that was to run %s", err, strings.Join(tests, " ")))
	}
	return out, failures
}

// partEnds has TestPartEnds end the way it names.
const partEnds = "CAIRO_TEST_PART_ENDS"

func TestPartEnds(t *testing.T) {
	switch os.Getenv(partEnds) {
	case "failed":
		t.Error("as asked")
	case "panicked":
		go panic("as asked")
		select {}
	}
}

// The run fails for a test that failed in one of its processes, and names it,
// and for a process that ended before all of its tests had run.
func TestAPartThatFailsFailsTheRun(t *testing.T) {
	for how, want := range map[string]string{
		"passed":   "",
		"failed":   "TestPartEnds",
		"panicked": "a process (exit status 2) that was to run TestPartEnds",
	} {
		t.Setenv(partEnds, how)
		out, failures := runPart(t.Context(), t.TempDir(), []string{"TestPartEnds"}, time.Now())
		if got := strings.Join(failures, ", "); got != want {
			t.Errorf("%s: the failures are %q, want %q; it printed\n%s", how, got, want, out)
		}
	}
}
