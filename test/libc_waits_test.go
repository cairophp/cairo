package test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

// pclose() and mail() wait for their child inside the C library, where no
// call of the binary's is made: a thread of Go's makes the call, and the
// fiber is parked. Twenty that each take a second, on one thread, and one
// whose deadline comes first. The mail program reads its input to the end,
// as sendmail does: a child of another fiber that kept its pipe open would
// make it wait for that child, a second more.
func TestWaitsInsideLibcSuspendOnlyTheFiber(t *testing.T) {
	dir := t.TempDir()
	ini := "sendmail_path = \"/bin/sh -c 'cat >/dev/null; sleep 1'\"\n"
	if err := os.WriteFile(filepath.Join(dir, "mail.ini"), []byte(ini), 0o600); err != nil {
		t.Fatal(err)
	}
	s := startNonblocking(t, "off", "PHP_INI_SCAN_DIR="+dir)
	for _, c := range []struct{ path, want string }{
		{"/pclose?secs=1", `"exit":0`},
		{"/mail", "sent"},
	} {
		took, err := s.together(20, c.path, c.want)
		if err != nil {
			t.Fatal(err)
		}
		if took < 900*time.Millisecond || took > 1800*time.Millisecond {
			t.Errorf("20 requests of %s, 1s each, on one thread took %s", c.path, took.Round(time.Millisecond))
		}
	}
	// A deadline ends the fiber's wait, not the C library's call.
	took, err := s.together(1, "/pclose?secs=1&within=0.2", `"exit":"deadline"`)
	if err != nil {
		t.Fatal(err)
	}
	if took > 800*time.Millisecond {
		t.Errorf("a pclose() of 1s under a deadline of 0.2s took %s", took.Round(time.Millisecond))
	}
}

// The resolver's questions are libc's own, asked by a thread of Go's: the
// answers are those PHP gets when it asks itself, in a script with no
// scheduler.
func TestResolverAnswersAsWithoutCairo(t *testing.T) {
	env := []string{"RES_OPTIONS=timeout:1 attempts:1"}
	script := exec.Command(cairoBin, "php", "-r", `echo json_encode(require "../examples/nonblocking/names.php");`)
	script.Env = append(append(os.Environ(), "CAIRO_SCHEDULER=off"), env...)
	out, err := script.Output()
	if err != nil {
		t.Fatal(err)
	}
	var want, got map[string]any
	if err := json.Unmarshal(out, &want); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	s := startNonblocking(t, "off", env...)
	decode(t, s.whileWaiting(t, "/names"), &got)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("the resolver said %v on a fiber and %v without Cairo", got, want)
	}
}

// A System V semaphore and a message queue have nothing to wait on but the
// call: a listed one asks again from its fiber until it can be made, and
// the thread is free meanwhile.
func TestSemaphoreAndMessageQueueSuspendOnlyTheFiber(t *testing.T) {
	s := serveOnOneThread(t, "testdata/waits-ext/server.php", append(waitsExtension(t), "CAIRO_NB_LEVEL=concurrent")...)
	for what, want := range map[string]float64{"sem": 0, "receive": 5, "send": 0} {
		var got struct {
			Errno       int
			Got, Waited float64
		}
		decode(t, s.whileWaiting(t, "/sysv?what="+what), &got)
		if got.Errno != 0 {
			t.Skipf("no System V IPC here: errno %d", got.Errno)
		}
		if got.Got != want || got.Waited < 0.25 || got.Waited > 0.6 {
			t.Errorf("%s: got %v after %.2fs, want %v after 0.3s", what, got.Got, got.Waited, want)
		}
	}
}
