package test

import (
	"net"
	"net/http"
	"strings"
	"syscall"
	"testing"
	"time"
)

// stops runs the program of testdata/run/notify.php, sends it the signals
// (or asks for path) while a request is in flight, and returns it once it has
// ended by itself, with that request answered.
func stops(t *testing.T, args []string, do, path string, signals ...syscall.Signal) (p *program, second string) {
	t.Helper()
	second = freeAddr()
	p = serveProgram(t, "", append(args, "testdata/run/notify.php"), "DO="+do, "SECOND="+second)
	slow := make(chan string, 1)
	go func() {
		res, err := http.Get("http://" + p.addr + "/slow")
		if err != nil {
			slow <- err.Error()
			return
		}
		res.Body.Close()
		slow <- res.Status
	}()
	waitUntil(t, "the request under way", func() bool { return strings.Contains(p.logs.String(), "a slow page") })
	for _, s := range signals {
		if err := p.cmd.Process.Signal(s); err != nil {
			t.Fatal(err)
		}
		time.Sleep(100 * time.Millisecond)
	}
	if path != "" {
		p.get(path)
	}
	status := p.end()
	if answer := <-slow; answer != "200 OK" {
		t.Errorf("the request in flight got %q", answer)
	}
	if status != 0 {
		t.Errorf("exit status %d\n%s", status, p.logs.String())
	}
	return p, second
}

// A program stops its servers itself, one after another, when a signal or a
// request says so: each answers what it has, and the others go on.
func TestRunShutdown(t *testing.T) {
	term := syscall.SIGTERM
	cases := []struct {
		do, path string
		signals  []syscall.Signal
		out      string
	}{
		{"main waits", "", []syscall.Signal{term}, "TERM\nthe first took 1 s\nthe second is up\nthe end\n"},
		{"a task waits", "", []syscall.Signal{syscall.SIGUSR1, term}, "USR1\nTERM\nalso TERM\nthe end\n"},
		{"a request asks", "/stop", nil, "a request\nthe end\n"},
		{"the wait ends", "", []syscall.Signal{term}, "not yet\nthe rest took 1 s\nthe end\n"},
		{"before serve", "", nil, "the second never listened\nthe end\n"},
		{"nobody listens", "", []syscall.Signal{term}, "full\nthe end\n"},
	}
	for _, c := range cases {
		for _, args := range [][]string{{"--threads", "1"}, {"--threads", "2"}} {
			t.Run(c.do+", threads "+args[1], func(t *testing.T) {
				t.Parallel()
				p, second := stops(t, args, c.do, c.path, c.signals...)
				p.ended(0, 0, c.out)
				if logs := p.logs.String(); strings.Contains(logs, "shutting down") || strings.Contains(logs, "restarting") || strings.Contains(logs, "ERROR") {
					t.Errorf("Cairo did more than the program asked for:\n%s", logs)
				}
				if c, err := net.Dial("tcp", second); err == nil {
					c.Close()
					t.Error("the second server still listens")
				}
			})
		}
	}
}

// The example: every job that a request queued is done before the program ends.
func TestRunShutdownExample(t *testing.T) {
	p := serveProgram(t, "", []string{"../examples/run/shutdown.php"})
	want := ""
	for _, id := range []string{"1", "2", "3"} {
		resp, err := http.Post("http://"+p.addr+"/jobs/"+id, "", nil)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		want += "job " + id + " is done\n"
	}
	p.ended(p.stop(), 0, "TERM: no new jobs\n"+want+"every job is done\n")
}

// The same in each mode, for a gRPC server, and beside pcntl's handler of the
// same signal.
func TestRunShutdownInEachMode(t *testing.T) {
	for _, mode := range []string{"fibers", "isolated", "classic"} {
		for _, threads := range []string{"1", "2"} {
			t.Run(mode+", threads "+threads, func(t *testing.T) {
				t.Parallel()
				grpc := freeAddr()
				config := cairoYML(t, "app:\n  mode: "+mode+"\nthreads: "+threads+"\n")
				p := serveProgram(t, "", []string{"--config", config, "testdata/run/notify_grpc.php"}, "SECOND="+grpc)
				p.listens(grpc)
				called := make(chan string, 1)
				go func() {
					out, errOut, _ := runScript(t, `require $argv[1];
						echo (new Shop\StockClient($argv[2]))->Get(new Shop\StockRequest(id: 7))->left;`,
						absolute(t, "../examples/run/gen/autoload.php"), grpc)
					called <- out + errOut
				}()
				waitUntil(t, "the call is under way", func() bool {
					return strings.Contains(p.logs.String(), "the call is here")
				})
				p.ended(p.stop(), 0, "gRPC took 1 s\nFast is the same\nhandled 1\n")
				if got := <-called; got != "5" {
					t.Errorf("the call in flight got %q", got)
				}
			})
		}
	}
}

// Both are the program's: a handler, whose thread may be another, is told so.
func TestRunNotifyInARequest(t *testing.T) {
	for _, threads := range []string{"1", "2"} {
		p := serveProgram(t, "", []string{"--threads", threads, "testdata/run/notify.php"}, "DO=a request asks", "SECOND="+freeAddr())
		if got := p.get("/refused"); !strings.HasPrefix(got, "Signal::notify() is for a program") {
			t.Errorf("threads %s: %s", threads, got)
		}
		p.ended(p.stop(), 0, "the end\n")
	}
}

// A script with no server has its signals on a channel too, whatever it waits
// for, or while it computes.
func TestRunNotifyInAScript(t *testing.T) {
	const notify = "use Cairo\\Channel; use Cairo\\Signal;\n$stop = new Channel(1); Signal::notify($stop, Signal::INT);\n" +
		"Cairo\\go(static function () { Cairo\\sleep(0.2); posix_kill(posix_getpid(), SIGINT); });\n"
	for name, c := range map[string]struct{ code, out string }{
		"waits":    {"echo $stop->recv()->name;", "INT"},
		"sleeps":   {"while (!$stop->tryRecv($s)) { usleep(10000); } echo $s->name;", "INT"},
		"computes": {"Cairo\\sleep(0.1); $n = 0; $end = microtime(true) + 5; while (!$stop->tryRecv($s) && microtime(true) < $end) { $n++; } echo $s?->name;", "INT"},
		"goes on":  {"Cairo\\sleep(0.5); echo count($stop);", "1"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if out, errOut, status := runScript(t, notify+c.code); out != c.out || status != 0 {
				t.Errorf("%q, %q, status %d, want %q", out, errOut, status, c.out)
			}
		})
	}
	out, errOut, status := runScript(t, "Cairo\\Signal::notify(new Cairo\\Channel(1));")
	if status != 255 || !strings.Contains(out+errOut, "ArgumentCountError") {
		t.Errorf("no signal named: %q, %q, status %d", out, errOut, status)
	}
}
