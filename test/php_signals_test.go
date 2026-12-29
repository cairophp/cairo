package test

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

const signalsScript = "../examples/cli/signals.php"

// signalled is a command of `cairo php` that the test sends signals.
type signalled struct {
	t      *testing.T
	cmd    *exec.Cmd
	lines  chan string // what the script prints, a line each, closed at its end
	stderr bytes.Buffer
}

// startSignalled starts cairo php with args and returns once the script
// said it is ready: its handlers are in place. The scheduler is on unless
// the environment says otherwise.
func startSignalled(t *testing.T, env []string, args ...string) *signalled {
	t.Helper()
	s := &signalled{t: t, cmd: exec.Command(cairoBin, append([]string{"php"}, args...)...), lines: make(chan string, 256)}
	s.cmd.Env = append(os.Environ(), env...)
	out, err := s.cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	s.cmd.Stderr = &s.stderr
	if err := s.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() {
		defer close(s.lines)
		stdout := bufio.NewReader(out)
		for {
			line, err := stdout.ReadString('\n')
			if line != "" {
				s.lines <- line
			}
			if err != nil {
				return
			}
		}
	}()
	t.Cleanup(func() { s.cmd.Process.Kill() })
	// A script that hangs must not hang the tests.
	timer := time.AfterFunc(20*time.Second, func() { s.cmd.Process.Kill() })
	t.Cleanup(func() { timer.Stop() })
	if line := s.line(); line != "ready" {
		t.Fatalf("%v: first line %q, want ready; stderr %q", args, line, s.stderr.String())
	}
	return s
}

// line is the script's next line of output, "" once it has ended.
func (s *signalled) line() string {
	return strings.TrimSuffix(<-s.lines, "\n")
}

func (s *signalled) signal(sig syscall.Signal) {
	s.t.Helper()
	if err := s.cmd.Process.Signal(sig); err != nil {
		s.t.Fatal(err)
	}
}

// end reads what the script still prints and returns it with the state the
// process ended in.
func (s *signalled) end() (string, *os.ProcessState) {
	var rest strings.Builder
	for line := range s.lines {
		rest.WriteString(line)
	}
	s.cmd.Wait()
	return rest.String(), s.cmd.ProcessState
}

// until sends the signal until the script prints a line that begins with
// want, and returns the lines it printed before that one. A signal ends a
// sleep() only when it comes during it: one that comes just before is
// handled and the sleep is whole, as under PHP, and a script cannot say
// that it sleeps now. So a signal that woke nobody is sent again.
func (s *signalled) until(sig syscall.Signal, want string) []string {
	s.t.Helper()
	again := time.NewTicker(time.Second)
	defer again.Stop()
	var before []string
	s.signal(sig)
	for {
		select {
		case line, more := <-s.lines:
			if !more {
				s.t.Fatalf("ended before %q, after %q; stderr %q", want, before, s.stderr.String())
			}
			if strings.HasPrefix(line, want) {
				return before
			}
			before = append(before, strings.TrimSuffix(line, "\n"))
		case <-again.C:
			s.signal(sig)
		}
	}
}

// The two ways a script runs: as a fiber of Cairo's scheduler, and as PHP
// runs it.
var signalModes = map[string][]string{
	"scheduler":    nil,
	"no scheduler": {"CAIRO_SCHEDULER=off"},
}

// A worker's loop, as Laravel's queue worker has it: SIGUSR1 reports and
// SIGTERM stops it, and each ends the sleep() the worker is in, as under PHP.
func TestPHPSignalsStopAWorker(t *testing.T) {
	for mode, env := range signalModes {
		t.Run(mode, func(t *testing.T) {
			start := time.Now()
			worker := startSignalled(t, env, signalsScript, "worker")
			// The report that came during the sleep is the last before it ended.
			reports := worker.until(syscall.SIGUSR1, "woken with ")
			if n := len(reports); n == 0 || reports[n-1] != "jobs so far: 1" {
				t.Fatalf("after SIGUSR1: %q; stderr %q", reports, worker.stderr.String())
			}
			worker.until(syscall.SIGTERM, "stopped after the job in hand")
			if rest, state := worker.end(); rest != "" || state.ExitCode() != 0 {
				t.Errorf("after SIGTERM: %q, status %d, stderr %q", rest, state.ExitCode(), worker.stderr.String())
			}
			if took := time.Since(start); took > 10*time.Second {
				t.Errorf("took %v: the signals did not end the sleep of 30 s", took)
			}
		})
	}
}

// A signal that comes just before a sleep begins is not left waiting until the
// sleep is over, a sleep that it ends is followed by its handler and by no
// other code, and its handler runs once. With no scheduler the first is as
// PHP has it: a signal in the last moment before the sleep waits for its end.
func TestPHPSignalsThatComeBeforeASleep(t *testing.T) {
	const handled = " sleeps ended before the handler ran, 0 not handled once\n"
	want := map[string]string{
		"scheduler":    "0 handled only after the sleep, 0" + handled,
		"no scheduler": ", 0" + handled,
	}
	for mode, env := range signalModes {
		t.Run(mode, func(t *testing.T) {
			got := runCLI(t, cliRun{args: []string{"php", "testdata/signals/gaps.php", "2000"}, env: env})
			if got.status != 0 || !strings.HasSuffix(got.stdout, want[mode]) {
				t.Errorf("status %d, stdout %q, want it to end in %q, stderr %q", got.status, got.stdout, want[mode], got.stderr)
			}
		})
	}
}

// Code that never waits is interrupted where it runs: under the scheduler
// that is inside its fiber.
func TestPHPSignalsInterruptBusyCode(t *testing.T) {
	want := map[string]string{"scheduler": "handled in a fiber\n", "no scheduler": "handled outside a fiber\n"}
	for mode, env := range signalModes {
		t.Run(mode, func(t *testing.T) {
			busy := startSignalled(t, env, signalsScript, "busy")
			busy.signal(syscall.SIGUSR1)
			if rest, state := busy.end(); rest != want[mode] || state.ExitCode() != 0 {
				t.Errorf("got %q, status %d, stderr %q", rest, state.ExitCode(), busy.stderr.String())
			}
		})
	}
}

// Fifty fibers that each wait a second take a second together with a handler
// in place, and the handler runs while all of them wait, in a fiber: the
// fiber that waits for signals keeps nobody.
func TestPHPSignalsWhileFibersWait(t *testing.T) {
	tasks := startSignalled(t, nil, signalsScript, "tasks", "50")
	tasks.signal(syscall.SIGUSR1)
	rest, state := tasks.end()
	if rest != "50 waits of 1 s, 50 saw the signal handled in a fiber\n" || state.ExitCode() != 0 {
		t.Errorf("got %q, status %d, stderr %q", rest, state.ExitCode(), tasks.stderr.String())
	}
}

// pcntl_alarm() gives a job a time limit: the handler ends the script while
// its fibers wait.
func TestPHPSignalsAlarm(t *testing.T) {
	for mode, env := range signalModes {
		t.Run(mode, func(t *testing.T) {
			rest, state := startSignalled(t, env, signalsScript, "limit").end()
			if rest != "the job took too long\n" || state.ExitCode() != 3 {
				t.Errorf("got %q, status %d", rest, state.ExitCode())
			}
		})
	}
}

// A script waits for a signal as its fibers wait for anything, on a channel
// that the handler sends to: it is not a script that nothing can wake.
func TestPHPSignalsWakeAScriptThatWaits(t *testing.T) {
	wait := startSignalled(t, nil, signalsScript, "wait")
	wait.signal(syscall.SIGINT)
	if rest, state := wait.end(); rest != "signal 2\n" || state.ExitCode() != 0 {
		t.Errorf("got %q, status %d, stderr %q", rest, state.ExitCode(), wait.stderr.String())
	}
}

// PHP lets no fiber switch inside a handler: with several fibers a handler
// that waits is refused, there and then, and the script's waits go on. A
// script with one fiber waits with its thread, in a handler too.
func TestPHPSignalsHandlerThatWaits(t *testing.T) {
	const handler = `pcntl_async_signals(true);
		pcntl_signal(SIGUSR1, function () {
			try { echo gethostbyname("localhost"), "\n"; } catch (FiberError) { echo "refused\n"; }
		});`
	for name, c := range map[string]struct{ code, want string }{
		"several fibers": {`$task = Cairo\async(function () { Cairo\sleep(0.2); return gethostbyname("localhost"); });
			posix_kill(getmypid(), SIGUSR1); echo Cairo\await($task), "\n";`, "refused\n127.0.0.1\n"},
		"one fiber": {`posix_kill(getmypid(), SIGUSR1); sleep(1); echo gethostbyname("localhost"), "\n";`, "127.0.0.1\n127.0.0.1\n"},
	} {
		got := runCLI(t, cliRun{args: []string{"php", "-r", handler + c.code}})
		if got.stdout != c.want || got.status != 0 {
			t.Errorf("%s: %q, status %d, stderr %q", name, got.stdout, got.status, got.stderr)
		}
	}
}

// A handler that throws is how a command leaves a loop that never waits. The
// exception comes before whatever the code was about to do, the next part of
// a string and the next argument of a call too, and the script goes on.
func TestPHPSignalsHandlerThatThrows(t *testing.T) {
	for mode, env := range signalModes {
		t.Run(mode, func(t *testing.T) {
			script := startSignalled(t, env, signalsScript, "throws", "400")
			again := time.NewTicker(time.Millisecond)
			defer again.Stop()
			line, more := "", true
			for more && line == "" {
				select {
				case line, more = <-script.lines:
				case <-again.C:
					script.cmd.Process.Signal(syscall.SIGUSR1) // it may have ended
				}
			}
			if _, state := script.end(); line != "left its loops 400 times\n" || state.ExitCode() != 0 {
				t.Errorf("got %q, ended with %v, stderr %q", line, state, script.stderr.String())
			}
		})
	}
}

// A signal whose handler the script took off again does what it does
// without one, and so does a signal that never had one.
func TestPHPSignalsDefaultAction(t *testing.T) {
	codes := map[string]string{
		"handler taken off": `pcntl_signal(SIGTERM, fn () => null); pcntl_signal(SIGTERM, SIG_DFL); echo "ready\n"; sleep(30);`,
		"another signal's":  `pcntl_signal(SIGUSR1, fn () => null); echo "ready\n"; sleep(30);`,
	}
	for name, code := range codes {
		for mode, env := range signalModes {
			script := startSignalled(t, env, "-r", code)
			script.signal(syscall.SIGTERM)
			_, state := script.end()
			if status, ok := state.Sys().(syscall.WaitStatus); !ok || !status.Signaled() || status.Signal() != syscall.SIGTERM {
				t.Errorf("%s, %s: ended with %v, want killed by SIGTERM", name, mode, state)
			}
		}
	}
	// An ignored signal does not even end the sleep.
	ignored := startSignalled(t, nil, "-r", `pcntl_signal(SIGTERM, SIG_IGN); echo "ready\n"; echo "left ", sleep(1), "\n";`)
	ignored.signal(syscall.SIGTERM)
	if rest, state := ignored.end(); rest != "left 0\n" || state.ExitCode() != 0 {
		t.Errorf("an ignored SIGTERM: %q, ended with %v", rest, state)
	}
}

// A script can take its handler off the moment the signal was handled, or
// put another in its place while the next signal arrives: what Cairo still
// has on its way for a signal never meets the default action, which ends the
// process, and every signal is the script's.
func TestPHPSignalsWhileTheHandlerChanges(t *testing.T) {
	const handler = `pcntl_async_signals(true); $handled = 0;
		$install = function () use (&$handled) { pcntl_signal(SIGTERM, function () use (&$handled) { $handled++; }); };`
	for mode, env := range signalModes {
		t.Run(mode, func(t *testing.T) {
			got := runCLI(t, cliRun{env: env, args: []string{"php", "-r", handler + `
				for ($i = 1; $i <= 1000; $i++) {
					$install();
					posix_kill(getmypid(), SIGTERM);
					while ($handled < $i) {}
					pcntl_signal(SIGTERM, SIG_DFL);
				}
				echo $handled;`}})
			if got.stdout != "1000" || got.status != 0 {
				t.Errorf("handlers taken off: %q, status %d, stderr %q", got.stdout, got.status, got.stderr)
			}
			replaced := startSignalled(t, env, "-r", handler+`$install(); echo "ready\n";
				while ($handled < 300) { $install(); }
				pcntl_signal(SIGTERM, SIG_IGN); echo "done\n";`)
			again := time.NewTicker(200 * time.Microsecond)
			defer again.Stop()
			line, more := "", true
			for more && line == "" {
				select {
				case line, more = <-replaced.lines:
				case <-again.C:
					replaced.cmd.Process.Signal(syscall.SIGTERM) // it may have ended
				}
			}
			if _, state := replaced.end(); line != "done\n" || state.ExitCode() != 0 {
				t.Errorf("handlers replaced: %q, ended with %v, stderr %q", line, state, replaced.stderr.String())
			}
		})
	}
}

// What a script has of pcntl: its signal functions and the rest, but nothing
// that forks or waits for a signal with the thread.
func TestPHPSignalsFunctions(t *testing.T) {
	got := runCLI(t, cliRun{args: []string{"php", signalsScript, "about"}})
	var about struct {
		Functions   map[string]bool
		Kept, Reset bool
	}
	if err := json.Unmarshal([]byte(got.stdout), &about); err != nil {
		t.Fatalf("%q, stderr %q: %v", got.stdout, got.stderr, err)
	}
	for function, has := range about.Functions {
		if want := function != "pcntl_fork" && function != "pcntl_sigwaitinfo"; has != want {
			t.Errorf("%s exists: %v, want %v", function, has, want)
		}
	}
	if !about.Kept || !about.Reset {
		t.Errorf("pcntl_signal_get_handler(): %+v", about)
	}
}

// CAIRO_PHP_CLI hands a command to another PHP: the process becomes it, with
// the arguments PHP's command line was given. Cairo itself is refused.
func TestPHPCommandLineHandsToAnotherPHP(t *testing.T) {
	other := filepath.Join(t.TempDir(), "other-php")
	if err := os.WriteFile(other, []byte("#!/bin/sh\necho \"$0 got: $*\"\nexit 7\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "php")
	if err := os.Symlink(cairoBin, link); err != nil {
		t.Fatal(err)
	}
	args := []string{"-d", "memory_limit=1G", "artisan", "queue:work"}
	for name, run := range map[string]cliRun{
		"cairo php":        {args: append([]string{"php"}, args...)},
		"a link named php": {bin: link, args: args},
		"PHP's arguments":  {args: args},
	} {
		run.env = []string{"CAIRO_PHP_CLI=" + other}
		got := runCLI(t, run)
		if got.status != 7 || got.stdout != other+" got: -d memory_limit=1G artisan queue:work\n" {
			t.Errorf("%s: status %d, stdout %q, stderr %q", name, got.status, got.stdout, got.stderr)
		}
	}
	for name, php := range map[string]string{"cairo itself": link, "no such program": filepath.Join(t.TempDir(), "none")} {
		got := runCLI(t, cliRun{args: []string{"php", "-v"}, env: []string{"CAIRO_PHP_CLI=" + php}})
		if got.status != 1 || !strings.Contains(got.stderr, "CAIRO_PHP_CLI="+php) || got.stdout != "" {
			t.Errorf("%s: status %d, stdout %q, stderr %q", name, got.status, got.stdout, got.stderr)
		}
	}
	// `cairo serve` is not PHP's command line and stays Cairo's.
	if got := runCLI(t, cliRun{args: []string{"version"}, env: []string{"CAIRO_PHP_CLI=" + other}}); got.status != 0 || strings.Contains(got.stdout, "got:") {
		t.Errorf("cairo version: status %d, stdout %q", got.status, got.stdout)
	}
}
