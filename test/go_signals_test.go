package test

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// waitsOnThread waits for 1.2 s in the way it is given, with the thread or
// with its one fiber, and prints how long the wait took and what the call
// returned.
const waitsOnThread = `<?php

declare(strict_types=1);

echo "ready\n";
$start = hrtime(true);
$got = match ($argv[1]) {
    'cairo' => Cairo\sleep(1.2),
    'sleep' => sleep(2),
    'usleep' => usleep(1200000),
    'nanosleep' => time_nanosleep(1, 200000000),
    'until' => time_sleep_until(microtime(true) + 1.2),
    'select' => (function () {
        $pair = stream_socket_pair(STREAM_PF_UNIX, STREAM_SOCK_STREAM, 0);
        $read = [$pair[0]];
        $write = $except = null;
        return stream_select($read, $write, $except, 1, 200000);
    })(),
};
printf("%.3f %s\n", (hrtime(true) - $start) / 1e9, json_encode($got));
`

// Go has a handler for nearly every signal and sends its threads one
// (SIGURG) to preempt them. A wait of PHP's that holds its thread is not
// ended by it: under PHP itself that signal is ignored, and the script
// sleeps on.
func TestAWaitWithTheThreadOutlastsGosSignals(t *testing.T) {
	script := filepath.Join(t.TempDir(), "waits.php")
	if err := os.WriteFile(script, []byte(waitsOnThread), 0o644); err != nil {
		t.Fatal(err)
	}
	returns := map[string]string{"cairo": "null", "sleep": "0", "usleep": "null", "nanosleep": "true", "until": "true", "select": "0"}
	for _, scheduler := range []string{"on", "off"} {
		for wait, want := range returns {
			t.Run(wait+" with the scheduler "+scheduler, func(t *testing.T) {
				s := startSignalled(t, []string{"CAIRO_SCHEDULER=" + scheduler}, script, wait)
				for i := 0; i < 3; i++ {
					time.Sleep(150 * time.Millisecond) // the script is in its wait
					signalEveryThread(t, s.cmd.Process.Pid, syscall.SIGURG)
				}
				least := 1.2
				if wait == "sleep" {
					least = 2
				}
				took, got, _ := strings.Cut(s.line(), " ")
				if secs, err := strconv.ParseFloat(took, 64); err != nil || secs < least-0.01 || got != want {
					t.Errorf("the wait took %q s and returned %s, want %v s or more and %s; stderr %q", took, got, least, want, s.stderr.String())
				}
			})
		}
	}
}

// PHP's own timer still ends a sleep of the thread: its signal's handler
// asks the VM to interrupt, and the sleep is not made again.
func TestPHPsTimerEndsASleepOfTheThread(t *testing.T) {
	script := filepath.Join(t.TempDir(), "timer.php")
	if err := os.WriteFile(script, []byte("<?php echo \"ready\\n\"; sleep(10); echo \"slept\\n\";"), 0o644); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	s := startSignalled(t, nil, "-d", "max_execution_time=1", script)
	rest, _ := s.end()
	if took := time.Since(start); took > 5*time.Second || strings.Contains(rest, "slept") || !strings.Contains(rest+s.stderr.String(), "Maximum execution time") {
		t.Errorf("after %s the script printed %q, stderr %q; want the timer's fatal error after a second", took.Round(time.Millisecond), rest, s.stderr.String())
	}
}

// signalEveryThread sends sig to each thread of process pid by itself, as
// Go's runtime does for its own threads.
func signalEveryThread(t *testing.T, pid int, sig syscall.Signal) {
	t.Helper()
	tasks, err := os.ReadDir("/proc/" + strconv.Itoa(pid) + "/task")
	if err != nil {
		t.Fatal(err)
	}
	for _, task := range tasks {
		if tid, err := strconv.Atoi(task.Name()); err == nil {
			_ = syscall.Tgkill(pid, tid, sig)
		}
	}
}
