package test

import (
	"fmt"
	"io"
	"sync"
	"syscall"
	"testing"
	"time"
)

// What Cairo still has on its way for a signal that a script handled never
// meets the default action, which ends the process: not when the script gives
// the signal back (SIG_DFL, SIG_IGN), nor when it puts another handler in the
// place of the first, nor when it ends.

const countSIGTERM = `pcntl_async_signals(true); $handled = 0;
	$install = function () use (&$handled) { pcntl_signal(SIGTERM, function () use (&$handled) { $handled++; }); };
	$install(); `

func TestPHPSignalsGivenBack(t *testing.T) {
	scripts := map[string]string{
		"once it was handled": countSIGTERM + `for ($i = 1; $i <= 1000; $i++) {
				$install();
				posix_kill(getmypid(), SIGTERM);
				while ($handled < $i) {}
				pcntl_signal(SIGTERM, SIG_DFL);
			}
			echo "alive";`,
		"before it was handled": countSIGTERM + `for ($i = 1; $i <= 1000; $i++) {
				$install();
				posix_kill(getmypid(), SIGTERM);
				pcntl_signal(SIGTERM, SIG_DFL);
			}
			echo "alive";`,
		"by its own handler": `pcntl_async_signals(true); $handled = 0;
			for ($i = 1; $i <= 1000; $i++) {
				pcntl_signal(SIGTERM, function () use (&$handled) { $handled++; pcntl_signal(SIGTERM, SIG_DFL); });
				posix_kill(getmypid(), SIGTERM);
				while ($handled < $i) {}
			}
			echo "alive";`,
	}
	for mode, env := range signalModes {
		for when, script := range scripts {
			t.Run(mode+"/"+when, func(t *testing.T) {
				got := runCLI(t, cliRun{env: env, args: []string{"php", "-r", script}})
				if got.stdout != "alive" || got.status != 0 {
					t.Errorf("%q, status %d, stderr %q", got.stdout, got.status, got.stderr)
				}
			})
		}
	}
}

// Signals of another process, which any thread can be in the middle of taking.
func TestPHPSignalsWhileTheHandlerChanges(t *testing.T) {
	for mode, env := range signalModes {
		for i := range 4 {
			t.Run(fmt.Sprint(mode, "/", i), func(t *testing.T) {
				t.Parallel()
				script := startSignalled(t, env, "-r", countSIGTERM+`echo "ready\n";
					while ($handled < 100) { $install(); }
					echo "done\n"; fgets(STDIN);
					pcntl_signal(SIGTERM, SIG_IGN); echo "alive\n";`)
				line := signalUntilALine(script)
				for range 50 {
					script.signal(syscall.SIGTERM)
				}
				io.WriteString(script.stdin, "go on\n")
				if rest, state := script.end(); line != "done\n" || rest != "alive\n" || state.ExitCode() != 0 {
					t.Errorf("%q, then %q, ended with %v, stderr %q", line, rest, state, script.stderr.String())
				}
			})
		}
	}
}

// signalUntilALine sends SIGTERM again and again until the script has printed
// a line, "" when it ended first.
func signalUntilALine(script *signalled) string {
	again := time.NewTicker(200 * time.Microsecond)
	defer again.Stop()
	for {
		select {
		case line := <-script.lines:
			return line
		case <-again.C:
			script.cmd.Process.Signal(syscall.SIGTERM) // it may have ended
		}
	}
}

func TestPHPSignalsAsTheScriptEnds(t *testing.T) {
	const script = `pcntl_async_signals(true); pcntl_signal(SIGTERM, fn () => null);
		for ($i = 0; $i < 40; $i++) { posix_kill(getmypid(), SIGTERM); }
		echo "alive";`
	for mode, env := range signalModes {
		t.Run(mode, func(t *testing.T) {
			var runs sync.WaitGroup
			for range 4 {
				runs.Go(func() {
					for range 10 {
						if got := runCLI(t, cliRun{env: env, args: []string{"php", "-r", script}}); got.stdout != "alive" || got.status != 0 {
							t.Errorf("%q, status %d, stderr %q", got.stdout, got.status, got.stderr)
						}
					}
				})
			}
			runs.Wait()
		})
	}
}

// A script whose end takes long can still be stopped: a signal that comes once
// PHP has given the handlers back has its default action.
func TestPHPSignalsAfterTheScript(t *testing.T) {
	for mode, env := range signalModes {
		t.Run(mode, func(t *testing.T) {
			script := startSignalled(t, env, "-r", `class Slow {
					public $context;
					function stream_open($path, $mode, $options, &$opened) { return true; }
					function stream_close() { file_put_contents("php://stdout", "ending\n"); for ($i = 0; $i < 100; $i++) { usleep(100000); } }
				}
				stream_wrapper_register("slow", "Slow"); $GLOBALS["kept"] = fopen("slow://", "r");
				pcntl_async_signals(true); pcntl_signal(SIGTERM, function () { echo "handled\n"; });
				echo "ready\n";`)
			if line := script.line(); line != "ending" {
				t.Fatalf("%q, want ending; stderr %q", line, script.stderr.String())
			}
			script.signal(syscall.SIGTERM)
			sent := time.Now()
			rest, state := script.end()
			if status := state.Sys().(syscall.WaitStatus); !status.Signaled() || status.Signal() != syscall.SIGTERM || time.Since(sent) > 5*time.Second {
				t.Errorf("%q, ended with %v after %v, stderr %q", rest, state, time.Since(sent), script.stderr.String())
			}
		})
	}
}
