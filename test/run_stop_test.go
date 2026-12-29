package test

import (
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// What a handler cannot have a copy of ends the program as it starts to
// serve, with an error that names the handler's line, the variable and what
// to write instead.
func TestRunRefusesWhatCannotBeCopied(t *testing.T) {
	cases := []struct{ name, line, want string }{
		{"pdo", "errors.php:13", "$db: a PDO belongs to the program's thread. Open it in the handler, or let a Cairo\\Pool open one for each thread"},
		{"reference", "errors.php:17", "$n is used by reference, and the threads share no variables"},
		{"channel", "errors.php:23", "$c: a Cairo\\Channel belongs to the program's thread. Give it a name"},
		{"file", "errors.php:27", "$f: an open file or socket belongs to the program's thread"},
		{"same line", "twice.php:7", "two closures that look the same: put each on a line of its own"},
		{"no name", "errors.php:39", "$o: an object of a class with no name"},
		{"closure of no name", "errors.php:43", "a closure of a class with no name cannot be made on another thread. Give the class a name"},
		{"late server", "errors.php(50)", "the program's servers have started"},
		{"late route", "errors.php(55)", "the program's servers have started"},
		{"twice", "errors.php(61)", "this server is served already"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			p := runProgram(t, "", []string{"--threads", "2", "testdata/run/errors.php", c.name})
			if status := p.end(); status == 0 {
				t.Error("the program ended with status 0")
			}
			if logs := p.logs.String(); !strings.Contains(logs, c.want) || !strings.Contains(logs, c.line) {
				t.Errorf("no %q at %s in\n%s", c.want, c.line, logs)
			}
		})
	}
}

// With one thread the requests are fibers of the program's own thread, which
// have its variables themselves: nothing is copied, so nothing is refused.
func TestRunOnOneThreadSharesVariables(t *testing.T) {
	for _, name := range []string{"pdo", "reference"} {
		p := serveProgram(t, "", []string{"--threads", "1", "testdata/run/errors.php", name})
		var got []string
		for range 3 {
			got = append(got, p.get("/"))
		}
		if want := map[string]string{"pdo": "1 1 1", "reference": "1 2 3"}[name]; strings.Join(got, " ") != want {
			t.Errorf("%s: %v, want %s", name, got, want)
		}
		if status := p.stop(); status != 0 {
			t.Errorf("%s: exit status %d", name, status)
		}
	}
}

// Every way to end: the request in flight is answered, the code after serve()
// runs, and a wait that nothing else would end does not keep the process.
func TestRunEnds(t *testing.T) {
	cases := []struct {
		name    string
		signal  bool // told to stop, or it ends by itself
		status  int
		out     string
		failure string // what the log says once
	}{
		{"after serve", true, 0, "cleaned\n", ""},
		{"wait group", true, 0, "cleaned\n", ""},
		{"for ever", true, 0, "canceled\n", ""},
		{"sleeping", true, 0, "", ""},
		{"exit", true, 3, "", ""},
		{"task fails", false, 255, "", "the worker broke"},
		{"task exits", false, 4, "", ""},
		{"file throws", false, 255, "", "the file broke"},
		{"ends", false, 0, "ended\n", ""},
	}
	for _, c := range cases {
		for _, threads := range []string{"1", "2"} {
			t.Run(c.name+", threads "+threads, func(t *testing.T) {
				t.Parallel()
				p := serveProgram(t, "", []string{"--threads", threads, "--grace", "5s", "testdata/run/stop.php", c.name})
				slow := make(chan string, 1)
				go func() {
					body, err := nonblockingServer{addr: p.addr, logs: &p.logs}.fetch("/slow")
					if err != nil {
						body = err.Error()
					}
					slow <- body
				}()
				time.Sleep(200 * time.Millisecond) // the request is under way
				var status int
				if c.signal {
					status = p.stop()
				} else {
					status = p.end()
				}
				if body := <-slow; body != "slow" {
					t.Errorf("the request in flight got %q", body)
				}
				p.ended(status, c.status, c.out)
				logs := p.logs.String()
				if c.failure == "" && strings.Contains(logs, "level=ERROR") {
					t.Errorf("an error in the log:\n%s", logs)
				}
				if c.failure != "" && strings.Count(logs, c.failure) != 1 {
					t.Errorf("the log has %q %d times:\n%s", c.failure, strings.Count(logs, c.failure), logs)
				}
			})
		}
	}
}

// A script whose task fails ends with an error, once in its output.
func TestRunScriptWhoseTaskFails(t *testing.T) {
	out, logs, status := runScript(t, `
		register_shutdown_function(function () { echo "shutdown\n"; });
		Cairo\go(function () { Cairo\sleep(0.05); throw new RuntimeException('the task broke'); });
		Cairo\sleep(5);
		echo "not here\n";`)
	if status != 255 || !strings.HasSuffix(out, "shutdown\n") || strings.Contains(out, "not here") || strings.Count(out+logs, "the task broke") != 1 {
		t.Errorf("exit status %d, printed %q and %q", status, out, logs)
	}
}

// changing is a program that a test can change while it runs.
func changing(t *testing.T, args []string, env ...string) (p *program, write func(answer string)) {
	t.Helper()
	dir := t.TempDir()
	write = func(answer string) {
		t.Helper()
		code := `<?php
use Cairo\Http\{Response, Server};
echo "run ` + answer + `\n";
$s = new Server(getenv('CAIRO_HTTP'));
$s->get('/', fn () => Response::text('` + answer + `'));
$s->get('/die', function () {
    ini_set('memory_limit', '8M');
    return Response::text(str_repeat('x', 100_000_000));
});
$s->serve();
`
		if err := os.WriteFile(filepath.Join(dir, "server.php"), []byte(code), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("one")
	p = serveProgram(t, dir, append([]string{"--threads", "2"}, append(args, "server.php")...), env...)
	if got := p.get("/"); got != "one" {
		t.Fatalf("GET /: %s", got)
	}
	return p, write
}

// adminSocket is a place for an admin socket, which only the user may use.
func adminSocket(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "admin")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(dir, "admin.sock")
}

// New code needs a new run of the program, so the process starts anew in
// place: for the reload signal, the admin API, --watch, and a thread that
// has to load the changed file because the one before it died.
func TestRunStartsAnewForNewCode(t *testing.T) {
	socket := adminSocket(t)
	cases := []struct {
		name string
		args []string
		ask  func(t *testing.T, p *program)
	}{
		{"signal", nil, func(t *testing.T, p *program) { _ = p.cmd.Process.Signal(syscall.SIGUSR1) }},
		{"watch", []string{"--watch"}, func(*testing.T, *program) {}},
		{"admin", []string{"--admin-socket", socket}, func(t *testing.T, _ *program) {
			if out, err := exec.Command(cairoBin, "admin", "--socket", socket, "reload").CombinedOutput(); err != nil {
				t.Errorf("cairo admin reload: %v\n%s", err, out)
			}
		}},
		{"a thread that died", nil, func(t *testing.T, p *program) {
			needsMemoryLimit(t)
			if status, _ := getBody(t, "http://"+p.addr+"/die"); status != 500 {
				t.Errorf("GET /die: status %d", status)
			}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			p, write := changing(t, c.args)
			pid := p.cmd.Process.Pid
			write("two")
			c.ask(t, p)
			if err := waitForAnswer("http://"+p.addr+"/", "two", 10*time.Second); err != nil {
				t.Fatalf("%v\n%s", err, p.logs.String())
			}
			for range 6 {
				if got := p.get("/"); got != "two" {
					t.Fatalf("GET /: %s", got)
				}
			}
			if p.cmd.Process.Pid != pid {
				t.Error("another process")
			}
			p.ended(p.stop(), 0, "run one\nrun two\n")
		})
	}
}

// With --watch, a program that ends by itself is run again at the next change
// of its files: an error in the code that was just saved ends no watching.
func TestRunWatchesOnAfterAnError(t *testing.T) {
	file := filepath.Join(t.TempDir(), "server.php")
	save := func(code string) {
		t.Helper()
		if err := os.WriteFile(file, []byte("<?php\n"+code), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	server := func(answer string) string {
		return `$api = new Cairo\Http\Server(getenv('CAIRO_HTTP'));
$api->get('/', fn () => Cairo\Http\Response::text('` + answer + `'));
$api->serve();`
	}
	save(server("one"))
	p := serveProgram(t, "", []string{"--watch", "--threads", "2", file})
	waits := func(times int) {
		t.Helper()
		waitUntil(t, "the program waits for a change", func() bool {
			return strings.Count(p.logs.String(), "waiting for a change") == times
		})
	}
	for i, broken := range []string{"$api = ;", "throw new LogicException();", "exit(0);"} {
		save(broken)
		waits(i + 1)
		text := "after " + broken
		save(server(text))
		if err := waitForAnswer("http://"+p.addr+"/", text, 10*time.Second); err != nil {
			t.Fatalf("%v\n%s", err, p.logs.String())
		}
	}
	save("exit(3);")
	waits(4)
	if status := p.stop(); status != 3 {
		t.Errorf("a stopped wait ended with status %d, want the program's own, 3", status)
	}
}

// A thread that dies is replaced from the same copy: the file does not run
// again.
func TestRunReplacesAThreadThatDied(t *testing.T) {
	needsMemoryLimit(t)
	p, _ := changing(t, nil)
	for range 4 {
		if status, _ := getBody(t, "http://"+p.addr+"/die"); status != 500 {
			t.Fatalf("GET /die: status %d", status)
		}
		for range 4 {
			if got := p.get("/"); got != "one" {
				t.Fatalf("GET /: %s", got)
			}
		}
	}
	p.ended(p.stop(), 0, "run one\n")
}

// Told to stop, a program finishes what its requests left running, also for a
// client that had its answer or has left, for as long as the grace time: with
// one thread, which is the program's own, as with several.
func TestRunFinishesWhatRequestsLeft(t *testing.T) {
	cases := []struct {
		path, seconds, grace string
		finished             bool
	}{
		{"/left", "1", "10s", true},
		{"/deferred", "1", "10s", true},
		{"/task", "1", "10s", true},
		{"/sleeps", "1", "10s", true},
		{"/deferred", "30", "1s", false},
	}
	for _, c := range cases {
		for _, threads := range []string{"1", "2"} {
			t.Run(c.path+" "+c.seconds+", threads "+threads, func(t *testing.T) {
				t.Parallel()
				p := serveProgram(t, "", []string{"--threads", threads, "--grace", c.grace, "testdata/run/late.php", c.seconds})
				client := http.Client{Timeout: 300 * time.Millisecond}
				res, err := client.Get("http://" + p.addr + c.path)
				if err == nil {
					res.Body.Close()
				}
				if left := c.path == "/left"; left != (err != nil) {
					t.Fatalf("the client got %v, %v", res, err)
				}
				began := time.Now()
				p.ended(p.stop(), 0, "the end\n")
				if took := time.Since(began); took > 5*time.Second {
					t.Errorf("the end took %s", took)
				}
				if finished := strings.Contains(p.logs.String(), "all of it ran"); finished != c.finished {
					t.Errorf("finished: %v, want %v\n%s", finished, c.finished, p.logs.String())
				}
			})
		}
	}
}
