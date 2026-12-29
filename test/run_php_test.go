package test

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// A program ends as PHP ends a script: its shutdown functions, its
// destructors, and then the output that is still in a buffer.
func TestRunFlushesOpenBuffers(t *testing.T) {
	const script = `
		register_shutdown_function(function () { echo 'level ', ob_get_level(), ' in shutdown;'; });
		class D { function __destruct() { echo 'destructor;'; } }
		$d = new D;
		ob_start(fn ($b) => "[$b]");
		echo 'open;';
		switch ($argv[1]) {
			case 'exit': exit(3);
			case 'throw': throw new Exception('x');
			case 'a task exits': Cairo\go(function () { Cairo\sleep(0.02); exit(4); }); Cairo\sleep(5);
			case 'waits': Cairo\sleep(0.01); echo 'waited;';
		}`
	for _, c := range []struct {
		name, waited string
		status       int
	}{
		{"ends", "", 0}, {"exit", "", 3}, {"throw", "", 255}, {"a task exits", "", 4}, {"waits", "waited;", 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			out, logs, status := runScript(t, script, c.name)
			if want := "[open;" + c.waited + "level 1 in shutdown;destructor;]"; out != want || status != c.status {
				t.Fatalf("exit status %d and %q, want %d and %q\n%s", status, out, c.status, want, logs)
			}
		})
	}
}

// A shutdown function that calls exit() decides the status, as under PHP: the
// error handlers of the frameworks end a script that failed so.
func TestRunStatusOfAShutdownFunction(t *testing.T) {
	serves := `$s = new Cairo\Http\Server('127.0.0.1:0');
		Cairo\go(function () use ($s) { Cairo\sleep(0.05); $s->shutdown(); });
		$s->serve();`
	for _, c := range []struct {
		name, script string
		status       int
	}{
		{"exit", `register_shutdown_function(fn () => exit(7));`, 7},
		{"another than the script's", `register_shutdown_function(fn () => exit(7)); exit(3);`, 7},
		{"none", `register_shutdown_function(fn () => exit(0)); exit(3);`, 0},
		{"a function in a function", `set_exception_handler(function () {
			register_shutdown_function(fn () => register_shutdown_function(fn () => exit(255)));
		}); throw new Exception('x');`, 255},
		{"after a server", `register_shutdown_function(fn () => exit(7));` + serves, 7},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			if out, logs, status := runScript(t, c.script); out != "" || status != c.status {
				t.Fatalf("exit status %d and %q, want %d\n%s", status, out, c.status, logs)
			}
		})
	}
}

// What PHP's command line lets a script do, a program does too.
func TestRunIsPHPsCommandLine(t *testing.T) {
	for _, c := range []struct{ name, script, want string }{
		{"headers", `var_dump(headers_sent(), headers_list());`, "bool(false)\narray(0) {\n}\n"},
		{"session", `ini_set('session.save_path', sys_get_temp_dir()); session_id('cairo' . getmypid()); session_start();
			$_SESSION['a'] = 1; session_write_close(); $_SESSION = []; session_start(); echo $_SESSION['a']; session_destroy();`, "1"},
		{"session in a task", `ini_set('session.save_path', sys_get_temp_dir()); session_id('task' . getmypid());
			Cairo\await(Cairo\async(function () { session_start(); $_SESSION['a'] = 2; echo $_SESSION['a']; session_destroy(); }));`, "2"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			if out, logs, status := runScript(t, "ob_start();"+c.script); out != c.want || status != 0 {
				t.Fatalf("exit status %d and %q, want %q\n%s", status, out, c.want, logs)
			}
		})
	}
}

// set_time_limit() ends a script that computes for longer.
func TestRunTimeLimit(t *testing.T) {
	began := time.Now()
	out, logs, status := runScript(t, `var_dump(set_time_limit(1)); while (true) { }`)
	if status != 255 || out != "bool(true)\n" || !strings.Contains(logs, "Maximum execution time of 1 second exceeded") {
		t.Fatalf("exit status %d and %q\n%s", status, out, logs)
	}
	if took := time.Since(began); took > 10*time.Second {
		t.Errorf("stopped after %v", took)
	}
}

// The program has a session of its own, and its requests have theirs where
// a PHP request is one request's, with the save handler that the program set.
func TestRunSessions(t *testing.T) {
	for _, mode := range []string{"fibers", "isolated", "classic"} {
		for _, threads := range []int{1, 2} {
			t.Run(mode+" "+strconv.Itoa(threads), func(t *testing.T) {
				t.Parallel()
				yml := cairoYML(t, "app:\n  mode: "+mode+"\nthreads: "+strconv.Itoa(threads)+"\n")
				p := serveProgram(t, "", []string{"--config", yml, "testdata/run/session.php"}, "SESSIONS="+t.TempDir())
				visit := func() string {
					req, err := http.NewRequest("GET", "http://"+p.addr+"/", nil)
					if err != nil {
						t.Fatal(err)
					}
					req.AddCookie(&http.Cookie{Name: "PHPSESSID", Value: "visitor"})
					resp, err := http.DefaultClient.Do(req)
					if err != nil {
						t.Fatal(err)
					}
					defer resp.Body.Close()
					body, err := io.ReadAll(resp.Body)
					if resp.StatusCode != 200 || err != nil {
						t.Fatalf("status %d, %v: %s\n%s", resp.StatusCode, err, body, p.logs.String())
					}
					return string(body)
				}
				for _, n := range []string{"1", "2", "3"} {
					want := "visitor " + n
					if mode == "fibers" {
						want = "refused: session_start()"
					}
					if got := visit(); got != want {
						t.Fatalf("%q, want %q", got, want)
					}
				}
				limit := "false"
				if mode == "classic" {
					limit = "true" // the PHP request is the request's own
				}
				if got := p.get("/limit"); got != limit {
					t.Errorf("set_time_limit() in a handler: %s, want %s", got, limit)
				}
				p.ended(p.stop(), 0, "the program: 10\n")
				if logs := p.logs.String(); strings.Contains(logs, "Warning") {
					t.Error(logs)
				}
			})
		}
	}
}

// cairoYML writes a cairo.yml and returns its path.
func cairoYML(t *testing.T, settings string) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "cairo.yml")
	if err := os.WriteFile(file, []byte(settings), 0o644); err != nil {
		t.Fatal(err)
	}
	return file
}

// A task that only computes gives way to the program's others after each time
// slice, in every mode of the requests, with a server beside it and without.
func TestRunTasksTakeTurns(t *testing.T) {
	for _, c := range []struct {
		name, yml, file string
		turns           bool
	}{
		{"a script", "threads: 2\n", "script", true},
		{"no slices", "limits:\n  time_slice: 0\n", "script", false},
		{"one thread", "threads: 1\n", "server", true},
		{"two threads", "threads: 2\n", "server", true},
		{"isolated", "app:\n  mode: isolated\nthreads: 2\n", "server", true},
		{"isolated, one thread", "app:\n  mode: isolated\nthreads: 1\n", "server", true},
		{"classic", "app:\n  mode: classic\nthreads: 2\n", "server", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			p := runProgram(t, "", []string{"--config", cairoYML(t, c.yml), "testdata/run/turns.php", c.file})
			p.ended(p.end(), 0, map[bool]string{true: "took turns\n", false: "kept the thread\n"}[c.turns])
		})
	}
}

// CAIRO_SCHEDULER=off has `cairo run` run a script as PHP's command line does,
// for a library with an event loop of its own for fibers. What needs the
// scheduler is refused: a file that makes servers, and the options of one.
func TestRunWithoutTheScheduler(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	write := func(name, code string) string {
		file := filepath.Join(dir, name)
		if err := os.WriteFile(file, []byte("<?php\n"+code), 0o644); err != nil {
			t.Fatal(err)
		}
		return file
	}
	script := write("script.php", `echo Fiber::getCurrent() === null ? 'main' : 'fiber', ' ', implode(',', array_slice($argv, 1)), ' ', ini_get('precision'); exit(3);`)
	server := write("server.php", `use Cairo\Http\Server; (new Server('127.0.0.1:0'))->serve();`)
	off := []string{"CAIRO_SCHEDULER=off"}
	for _, c := range []struct {
		name        string
		run         cliRun
		status      int
		out, errors string
	}{
		{"on", cliRun{args: []string{"run", "-d", "precision=9", script, "a", "-b"}}, 3, "fiber a,-b 9", ""},
		{"off", cliRun{args: []string{"run", "-d", "precision=9", script, "a", "-b"}, env: off}, 3, "main a,-b 9", ""},
		{"off, a server", cliRun{args: []string{"run", server}, env: off}, 1, "", "makes servers"},
		{"off, an option of a server", cliRun{args: []string{"run", "--threads", "2", script}, env: off}, 1, "", "--threads has no effect with CAIRO_SCHEDULER=off"},
		{"help", cliRun{args: []string{"run", "-h"}}, 0, "", "Usage of run:"},
	} {
		got := runCLI(t, c.run)
		if got.status != c.status || got.stdout != c.out || !strings.Contains(got.stderr, c.errors) || strings.Contains(got.stderr, "help requested") {
			t.Errorf("%s: status %d, %q and %.300q, want %d, %q and %q", c.name, got.status, got.stdout, got.stderr, c.status, c.out, c.errors)
		}
	}
}
