package test

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// channelServer serves examples/shared on threads PHP threads in mode.
func channelServer(t *testing.T, mode string, threads int) nonblockingServer {
	t.Helper()
	s := serveArgsIn(t, "", freeAddr(), []string{"../examples/shared/server.php"}, "CAIRO_MODE="+mode, fmt.Sprint("CAIRO_THREADS=", threads))
	// A burst of short requests leaves connections that the client dialed
	// and never used, and a server waits 5 s for such a one as it stops.
	t.Cleanup(http.DefaultClient.CloseIdleConnections)
	return s
}

// job is what /job/take answers.
type job struct {
	N, From, By int
	None        string
}

// each makes a request of every path at once: their bodies, in the order
// of the paths.
func (s nonblockingServer) each(t *testing.T, paths []string) []string {
	t.Helper()
	bodies := make([]string, len(paths))
	var wg sync.WaitGroup
	for i, path := range paths {
		wg.Add(1)
		go func() {
			defer wg.Done()
			body, err := s.fetch(path)
			if err != nil {
				t.Error(err)
			}
			bodies[i] = body
		}()
	}
	wg.Wait()
	return bodies
}

// numbered is path n times, each with its number: "/job?n=0", "/job?n=1".
func numbered(path string, n int) []string {
	paths := make([]string, n)
	for i := range paths {
		paths[i] = fmt.Sprint(path, i)
	}
	return paths
}

// taken reads what requests of /job/take answered: the jobs' numbers, in
// order, and whether one of them was taken on another thread than sent it.
func taken(t *testing.T, bodies []string) (numbers []int, crossed bool) {
	t.Helper()
	for _, body := range bodies {
		var got job
		decode(t, body, &got)
		if got.None != "" {
			t.Errorf("a request took no job: %s", body)
			continue
		}
		numbers = append(numbers, got.N)
		crossed = crossed || got.From != got.By
	}
	sort.Ints(numbers)
	return numbers, crossed
}

func upTo(n int) []int {
	all := make([]int, n)
	for i := range all {
		all[i] = i
	}
	return all
}

// A channel with a name is one for the server: what requests on four PHP
// threads send, requests on four threads receive, each value once.
func TestASharedChannelIsOneForEveryThread(t *testing.T) {
	for _, mode := range []string{"fibers", "isolated", "classic"} {
		t.Run(mode, func(t *testing.T) {
			s := channelServer(t, mode, 4)
			s.each(t, numbered("/job?n=", 40))
			numbers, crossed := taken(t, s.each(t, numbered("/job/take?wait=5&i=", 40)))
			if fmt.Sprint(numbers) != fmt.Sprint(upTo(40)) {
				t.Errorf("40 jobs were sent, and these were taken: %v", numbers)
			}
			if !crossed {
				t.Error("every job was taken on the thread that sent it: the test showed nothing of two threads")
			}
		})
	}
}

// A wait on a shared channel is its fiber's: 50 requests wait for a job on
// ONE PHP thread, which serves the 50 requests that send them meanwhile.
func TestAWaitOnASharedChannelSuspendsItsFiber(t *testing.T) {
	s := channelServer(t, "fibers", 1)
	start := time.Now()
	var bodies []string
	var waiting sync.WaitGroup
	waiting.Add(1)
	go func() {
		defer waiting.Done()
		bodies = s.each(t, numbered("/job/take?wait=10&i=", 50))
	}()
	time.Sleep(200 * time.Millisecond) // the takers wait by now, or take what is there: both are right
	s.each(t, numbered("/job?n=", 50))
	waiting.Wait()
	if numbers, _ := taken(t, bodies); fmt.Sprint(numbers) != fmt.Sprint(upTo(50)) {
		t.Errorf("50 jobs were sent to 50 requests that waited, and these were taken: %v", numbers)
	}
	if took := time.Since(start); took > 3*time.Second {
		t.Errorf("50 waits on one PHP thread and their 50 jobs took %v", took)
	}
	// 50 that wait for nothing give up together.
	start = time.Now()
	for _, body := range s.each(t, numbered("/job/take?wait=0.5&i=", 50)) {
		if !strings.Contains(body, `"none":"in time"`) {
			t.Errorf("a wait for no job: %s", body)
		}
	}
	if took := time.Since(start); took > 2*time.Second {
		t.Errorf("50 waits of half a second on one PHP thread took %v", took)
	}
}

// With no capacity a send waits for its receiver, which may be on another
// thread, and a receiver for its sender.
func TestASharedChannelWithNoCapacity(t *testing.T) {
	s := channelServer(t, "fibers", 4)
	var given atomic.Bool
	var giving sync.WaitGroup
	giving.Add(1)
	go func() {
		defer giving.Done()
		if body := mustFetch(t, s, "/handover?give=first"); body != `{"taken":true}` {
			t.Errorf("the sender: %s", body)
		}
		given.Store(true)
	}()
	time.Sleep(300 * time.Millisecond)
	if given.Load() {
		t.Error("a send to a channel with no capacity returned before anybody received")
	}
	if body := mustFetch(t, s, "/handover"); !strings.Contains(body, `"given":"first"`) {
		t.Errorf("the receiver: %s", body)
	}
	giving.Wait()
	// Twenty of each at once, on four threads: each value once.
	paths := append(numbered("/handover?give=", 20), numbered("/handover?i=", 20)...)
	got := map[string]int{}
	for _, body := range s.each(t, paths)[20:] {
		var answer struct{ Given string }
		decode(t, body, &answer)
		got[answer.Given]++
	}
	for i := 0; i < 20; i++ {
		if got[fmt.Sprint(i)] != 1 {
			t.Errorf("value %d was received %d times", i, got[fmt.Sprint(i)])
		}
	}
}

// A wait that its timeout ends took no value: jobs that arrive while
// receivers give up again and again are each received once.
func TestATimeoutOnASharedChannelTakesNoValue(t *testing.T) {
	const jobs = 300
	s := channelServer(t, "fibers", 4)
	var sending sync.WaitGroup
	sending.Add(1)
	go func() {
		defer sending.Done()
		for i := 0; i < jobs; i++ {
			if _, err := s.fetch(fmt.Sprint("/job?n=", i)); err != nil {
				t.Error(err)
				return
			}
		}
	}()
	var mu sync.Mutex
	seen, gaveUp := map[int]int{}, 0
	end := time.Now().Add(30 * time.Second)
	var taking sync.WaitGroup
	for w := 0; w < 8; w++ {
		taking.Add(1)
		go func() {
			defer taking.Done()
			for time.Now().Before(end) {
				body, err := s.fetch("/job/take?wait=0.002")
				if err != nil {
					t.Error(err)
					return
				}
				var got job
				decode(t, body, &got)
				mu.Lock()
				if got.None != "" {
					gaveUp++
				} else {
					seen[got.N]++
				}
				done := len(seen) == jobs
				mu.Unlock()
				if done {
					return
				}
			}
		}()
	}
	sending.Wait()
	taking.Wait()
	for i := 0; i < jobs; i++ {
		if seen[i] != 1 {
			t.Errorf("job %d was received %d times", i, seen[i])
		}
	}
	if gaveUp == 0 {
		t.Error("no wait gave up: the test showed nothing of a timeout")
	}
	if body := mustFetch(t, s, "/job/take?wait=0.05"); !strings.Contains(body, `"none":"in time"`) {
		t.Errorf("a job is left that nobody sent: %s", body)
	}
}

// A closed channel still gives every thread what it holds, then says that
// it is closed, to those that wait too, and takes nothing more.
func TestASharedChannelThatIsClosed(t *testing.T) {
	s := channelServer(t, "fibers", 4)
	var waiting sync.WaitGroup
	var woken []string
	waiting.Add(1)
	go func() {
		defer waiting.Done()
		woken = s.each(t, numbered("/job/take?wait=10&i=", 8))
	}()
	time.Sleep(200 * time.Millisecond)
	start := time.Now()
	if body := mustFetch(t, s, "/jobs/close"); body != `{"closed":true}` {
		t.Errorf("/jobs/close: %s", body)
	}
	waiting.Wait()
	for _, body := range woken {
		if !strings.Contains(body, `"none":"closed"`) {
			t.Errorf("a request that waited when the channel was closed: %s", body)
		}
	}
	if took := time.Since(start); took > 2*time.Second {
		t.Errorf("the close woke the waiting requests after %v", took)
	}
	if status, _ := s.answer(t, "/job?n=1"); status != 500 {
		t.Errorf("a send to a closed channel: status %d, want the 500 of an uncaught Channel\\Closed", status)
	}
}

// In a script a named channel is what it is in a server.
func TestASharedChannelInAScript(t *testing.T) {
	want := strings.Join([]string{
		`new: [2,0,false]`,
		`values: [false,1,true,false,null]`,
		`one channel by its name: [true,null,false]`,
		`another capacity: LogicException, LogicException`,
		`across threads: [2,"from the offload thread",true,"an object"]`,
		`no capacity: [false,"handed over",0]`,
		`closed: [true,true,["left in it"],false,"Cairo\\Channel\\Closed","Cairo\\Channel\\Closed","Cairo\\Channel\\Closed"]`,
		`refused: {"select":"LogicException","select to send":"LogicException","a closure":"Exception","no name":"LengthException","too many places":"InvalidArgumentException","the most places":"nothing","negative":"InvalidArgumentException","a value past the limit":"LengthException","cloned":"Error"}`,
		`memory: ["OverflowException",67,"nothing"]`,
	}, "\n") + "\n"
	got := runCLI(t, cliRun{args: []string{"php", "testdata/shared/channel.php"}})
	if got.status != 0 || got.stdout != want {
		t.Errorf("status %d, stdout:\n%s\nwant:\n%s\nstderr: %s", got.status, got.stdout, want, got.stderr)
	}
}
