package test

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"
)

// serveSlices serves examples/timeslice on ONE PHP thread, with more
// arguments for `cairo serve`, and returns what asks it: the body of a path.
func serveSlices(t *testing.T, args ...string) func(path string) string {
	t.Helper()
	addr := serveSlicesAt(t, args...)
	return func(path string) string {
		resp, err := http.Get("http://" + addr + path)
		if err != nil {
			t.Errorf("GET %s: %v", path, err)
			return ""
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != 200 {
			t.Errorf("GET %s: status %d: %s", path, resp.StatusCode, body)
		}
		return string(body)
	}
}

// serveSlicesAt is serveSlices for a test that asks by itself: the address.
func serveSlicesAt(t *testing.T, args ...string) string {
	t.Helper()
	addr := freeAddr()
	args = append([]string{"serve", "../examples/timeslice/server.php", "--threads", "1", "--offload-threads", "1"}, args...)
	cmd := exec.Command(cairoBin, args...)
	cmd.Env = append(os.Environ(), "CAIRO_HTTP="+addr)
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Signal(os.Interrupt)
		// A thread that never comes back to its loop would keep the server.
		kill := time.AfterFunc(20*time.Second, func() { _ = cmd.Process.Kill() })
		defer kill.Stop()
		_ = cmd.Wait()
	})
	if err := waitFor(addr, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	return addr
}

// quickClients has n clients ask /quick, one request after the other, until
// the test ends or stop is called, which returns how long the slowest
// request took.
func quickClients(t *testing.T, get func(string) string, n int) (stop func() time.Duration) {
	t.Helper()
	done := make(chan struct{})
	var wg sync.WaitGroup
	var mu sync.Mutex
	var slowest time.Duration
	for range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-done:
					return
				default:
				}
				start := time.Now()
				get("/quick")
				mu.Lock()
				slowest = max(slowest, time.Since(start))
				mu.Unlock()
			}
		}()
	}
	stop = sync.OnceValue(func() time.Duration {
		close(done)
		wg.Wait()
		return slowest
	})
	t.Cleanup(func() { stop() })
	return stop
}

// beganBeside reads the answer of /compute and /inside: the number of requests
// that began on the thread while the request computed.
func beganBeside(t *testing.T, body string) int {
	t.Helper()
	n, err := strconv.Atoi(body)
	if err != nil {
		t.Fatalf("answer %q is no count", body)
	}
	return n
}

// App::timeSlice(), 5 ms by default: a request that computes for a second
// on ONE PHP thread gives way to the requests that share the thread, which
// are answered meanwhile instead of after it.
func TestTimeSlices(t *testing.T) {
	get := serveSlices(t)
	stop := quickClients(t, get, 4)
	beside := beganBeside(t, get("/compute?ms=1000"))
	slowest := stop()
	t.Logf("beside a second of PHP on one thread: %d quick requests began, the slowest took %s",
		beside, slowest.Round(time.Millisecond))
	if beside < 20 {
		t.Errorf("%d requests began while another computed for a second, want them served meanwhile", beside)
	}
	if slowest > 500*time.Millisecond {
		t.Errorf("a quick request waited %s behind the computation", slowest.Round(time.Millisecond))
	}
}

// stretchesOf reads the answer of /stretches: how many stretches the request
// computed in, and the median length of those after the first.
func stretchesOf(t *testing.T, body string) (n int, median time.Duration) {
	t.Helper()
	var us int
	if _, err := fmt.Sscanf(body, "%d %d", &n, &us); err != nil {
		t.Fatalf("answer %q is no count and length", body)
	}
	return n, time.Duration(us) * time.Microsecond
}

// A request that has computed for a whole slice has shown that it computes:
// it goes on with slices a quarter as long until it waits, so the requests
// beside it wait a quarter as long for each of their turns.
func TestTimeSliceIsShorterAfterAWholeOne(t *testing.T) {
	get := serveSlices(t, "--time-slice", "40ms")
	quickClients(t, get, 4)
	n, median := stretchesOf(t, get("/stretches?ms=800"))
	t.Logf("800 ms of PHP with slices of 40 ms: %d stretches, the later ones %s", n, median)
	if n < 20 || median > 25*time.Millisecond {
		t.Errorf("%d stretches, the later ones %s: want slices of 10 ms after the first of 40", n, median)
	}
}

// A slice that is over while PHP's C code has called PHP back (__get(), as
// a model's attributes are read) ends once that call has returned: the
// thread asks itself again until the fiber is in code that PHP code called.
// Left to the watcher's next ask, a millisecond later at the soonest, the
// slice ended when that ask came between two such calls, and a loop that
// reads rows that way kept its thread for 20 to 90 ms at a time. From PHP
// 8.4: before it the VM takes an interrupt that is asked for from inside the
// interrupt at the same place again, so there the watcher still asks.
func TestTimeSliceEndsAfterACallback(t *testing.T) {
	if phpVersionID(t) < 80400 {
		t.Skip("the thread cannot ask itself again before PHP 8.4")
	}
	get := serveSlices(t, "--time-slice", "8ms")
	quickClients(t, get, 4)
	n, median := stretchesOf(t, get("/stretches?ms=400&rows=1"))
	t.Logf("400 ms of reads through __get() with slices of 8 ms: %d stretches, the later ones %s", n, median)
	if n < 40 || median > 6*time.Millisecond {
		t.Errorf("%d stretches, the later ones %s: want slices of 2 ms after the first of 8", n, median)
	}
}

// Where a fiber is made to give way, and where it never is: inside what PHP
// keeps for the thread while it calls PHP code back (cairo_fiber_may_give_way
// in internal/core/giveway.c). No request begins while a request computes
// in such a place, however many are waiting.
func TestTimeSlicePlaces(t *testing.T) {
	get := serveSlices(t, "--time-slice", "1ms")
	quickClients(t, get, 4)
	for _, place := range []struct {
		name     string
		switched bool
	}{
		{"function", true}, {"map", true}, {"generator", true},
		{"sort", false}, {"get", false}, {"destructor", false}, {"autoload", false},
		{"once", false}, {"handler", false}, {"fiber", false},
	} {
		n := beganBeside(t, get("/inside?of="+place.name+"&ms=100"))
		if place.switched && n == 0 {
			t.Errorf("%s: no request began in 100 ms of PHP, want the fiber to give way there", place.name)
		}
		if !place.switched && n != 0 {
			t.Errorf("%s: %d requests began while the fiber computed there, want none", place.name, n)
		}
	}
}

// --time-slice 0: a fiber has its thread until it waits. And work that is
// switched every millisecond, eight requests of it at a time, comes to the result
// of work that never is.
func TestTimeSliceOffAndSameResult(t *testing.T) {
	off := serveSlices(t, "--time-slice", "0")
	quickClients(t, off, 4)
	if n := beganBeside(t, off("/compute?ms=200")); n != 0 {
		t.Errorf("--time-slice 0: %d requests began while another computed, want none", n)
	}
	const work = "/work?n=100000"
	want := off(work)

	sliced := serveSlices(t, "--time-slice", "1ms")
	quickClients(t, sliced, 4)
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if got := sliced(work); got != want {
				t.Errorf("work switched every millisecond came to %q, and to %q undisturbed", got, want)
			}
		}()
	}
	wg.Wait()
}

// What PHP keeps for the thread while its C code calls PHP back is left
// whole: four requests read a property of ONE object through __get(), which
// PHP marks on the object while it runs and for a moment after it returned,
// and every read gets its answer while they are switched every millisecond.
func TestTimeSliceNeverEndsInsideACallback(t *testing.T) {
	get := serveSlices(t, "--time-slice", "1ms")
	start := time.Now()
	for _, wrong := range fourAtOnce(get, "/shared?ms=300") {
		if wrong != "0" {
			t.Errorf("%s reads of the shared object went wrong, want 0", wrong)
		}
	}
	// Each read for 300 ms by the clock: one after the other is 1.2 s.
	if took := time.Since(start); took > 900*time.Millisecond {
		t.Errorf("four requests of 300 ms took %s on one thread, want them switched", took.Round(time.Millisecond))
	}
}

// A persistent connection is one for all requests of a thread. A request
// that has asked on it has its turn until it waits: the request that comes
// while it computes asks after it, and each reads its own answer.
func TestTimeSliceKeepsAQuestionWithItsAnswer(t *testing.T) {
	get := serveSlices(t, "--time-slice", "1ms")
	asked := make(chan string, 4)
	addr := serveConns(t, func(c *net.TCPConn) {
		var line string
		for {
			if _, err := fmt.Fscanln(c, &line); err != nil {
				return
			}
			asked <- line
			fmt.Fprintln(c, "re:"+line)
		}
	})
	first := make(chan string, 1)
	go func() { first <- get("/ask?addr=" + addr + "&say=first&ms=200") }()
	select {
	case <-asked: // the first request has asked, and computes
	case <-time.After(5 * time.Second):
		t.Fatal("the first request never asked")
	}
	if got := get("/ask?addr=" + addr + "&say=second&ms=0"); got != "re:second" {
		t.Errorf("the request that asked second heard %q", got)
	}
	if got := <-first; got != "re:first" {
		t.Errorf("the request that asked first heard %q", got)
	}
}

// fourAtOnce asks path four times at once and returns the answers.
func fourAtOnce(get func(string) string, path string) []string {
	answers := make([]string, 4)
	var wg sync.WaitGroup
	for i := range answers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			answers[i] = get(path)
		}()
	}
	wg.Wait()
	return answers
}

// PHP has one stack of error handlers for a thread. Four requests each set
// a handler for a few statements that compute, again and again, while they
// are switched every millisecond: every notice comes to the handler of the
// request that raised it, because none of them is switched while its
// handler is on.
func TestTimeSliceLeavesAHandlerWithItsCode(t *testing.T) {
	get := serveSlices(t, "--time-slice", "1ms")
	start := time.Now()
	for _, wrong := range fourAtOnce(get, "/guarded?ms=300") {
		if wrong != "0" {
			t.Errorf("%s times a request's notices went to another handler than its own, want 0", wrong)
		}
	}
	if took := time.Since(start); took > 900*time.Millisecond {
		t.Errorf("four requests of 300 ms took %s on one thread, want them switched", took.Round(time.Millisecond))
	}
}

// Cairo\keepTurn(): four requests read a number they share, compute and
// write it back, switched every millisecond. Those that keep their turn from the
// read to the write never find it changed in between, and those that do not
// keep it do, in one round or another: a slice of 1 ms can end up to a tick
// of the kernel's late (4 ms on many), which is longer than the 2 ms from a
// read to a write, so a slice ends there only where a tick falls in the
// second of them, and steps of 2 ms can stay in step with ticks of 4 ms
// for a whole round.
func TestKeepTurn(t *testing.T) {
	get := serveSlices(t, "--time-slice", "1ms")
	for _, lost := range fourAtOnce(get, "/tally?ms=300&keep=1") {
		if lost != "0" {
			t.Errorf("%s times another request wrote during a kept turn, want 0", lost)
		}
	}
	deadline := time.Now().Add(10 * time.Second)
	for all := 0; all == 0; {
		for _, lost := range fourAtOnce(get, "/tally?ms=300") {
			n, _ := strconv.Atoi(lost)
			all += n
		}
		if all == 0 && time.Now().After(deadline) {
			t.Fatal("no request wrote between another's read and write without keepTurn() in 10 s, want the slices to end there")
		}
	}
}

// A library sets a setting of the thread's, works with no wait and puts back
// what it found. Four requests do that again and again while they are
// switched every millisecond: none runs inside another's block, and the
// thread has its own value afterwards. A call that sets what is there keeps
// no turn, so such requests are switched inside theirs.
func TestTimeSliceLeavesASettingWithItsBlock(t *testing.T) {
	get := serveSlices(t, "--time-slice", "1ms")
	start := get("/setting/now")
	for _, entered := range fourAtOnce(get, "/setting?ms=300") {
		if entered != "0" {
			t.Errorf("%s times another request ran between a setting's change and its way back, want 0", entered)
		}
	}
	if now := get("/setting/now"); now != start {
		t.Errorf("the thread's setting is %q after the requests, want %q as before", now, start)
	}
	all := 0
	for _, entered := range fourAtOnce(get, "/setting?ms=300&same=1") {
		n, _ := strconv.Atoi(entered)
		all += n
	}
	if all == 0 {
		t.Error("no request ran inside another's block that set what was there, want the slices to end there")
	}
}

// A fiber that cannot give way where its slice is over, because an argument
// of a call is about to be stored, is asked again by the watcher, and does
// not ask for the next interrupt itself: where that opcode begins code that
// PHP's JIT compiled and leaves at its first step (/builds, the way a
// framework's container builds from a closure), PHP takes an interrupt that
// was asked for from inside the last one before the opcode has run, and the
// request never moved again. The JIT leaves such code there until it has
// compiled the other way too: with opcache.jit_hot_side_exit=0 every time,
// as for the first requests of a server.
func TestTimeSliceInCompiledCode(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "jit.ini"), []byte("opcache.jit_hot_side_exit=0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PHP_INI_SCAN_DIR", dir)
	t.Setenv("CAIRO_TIMEOUT", "5")
	get := serveSlices(t, "--time-slice", "1ms")
	for range 3 {
		start := time.Now()
		built := get("/builds?ms=200")
		if took := time.Since(start); took > time.Second {
			t.Fatalf("200 ms of builds took %s (answer %q)", took.Round(time.Millisecond), built)
		}
	}
}

// A loop that PHP's JIT compiled in pieces that hand over to one another
// (/builds: a method that was compiled before the loop that calls it) takes
// the interrupt in one place only, as a function of PHP's own returns, here
// the clock's. The fiber gives way there, and the requests beside it are
// answered meanwhile: without that, the first of them waited until the loop
// was done.
func TestTimeSliceInACompiledLoop(t *testing.T) {
	get := serveSlices(t)
	get("/builds?ms=200") // compiled from here on
	stop := quickClients(t, get, 4)
	get("/builds?ms=600")
	slowest := stop()
	t.Logf("beside 600 ms of a compiled loop on one thread, the slowest quick request took %s", slowest.Round(time.Millisecond))
	if slowest > 250*time.Millisecond {
		t.Errorf("a quick request waited %s behind the loop, want the loop to give way", slowest.Round(time.Millisecond))
	}
}

// A request that computes past its deadline is stopped there, whether it
// runs then or has given way, and the requests beside it are served all
// along: the deadline of each is its own.
func TestTimeSliceAndTheDeadline(t *testing.T) {
	t.Setenv("CAIRO_TIMEOUT", "0.3")
	addr := serveSlicesAt(t, "--time-slice", "1ms")
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 100 {
				resp, err := http.Get("http://" + addr + "/quick")
				if err != nil {
					t.Errorf("GET /quick: %v", err)
					return
				}
				resp.Body.Close()
				if resp.StatusCode != 200 {
					t.Errorf("GET /quick beside a request past its deadline: status %d", resp.StatusCode)
				}
			}
		}()
	}
	for range 3 {
		start := time.Now()
		resp, err := http.Get("http://" + addr + "/compute?ms=2000")
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if took := time.Since(start); resp.StatusCode != 504 || took > time.Second {
			t.Errorf("two seconds of PHP under a deadline of 0.3 s: status %d after %s, want 504 at the deadline",
				resp.StatusCode, took.Round(time.Millisecond))
		}
	}
	wg.Wait()
}
