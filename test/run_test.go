package test

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// program is a PHP file under `cairo run`.
type program struct {
	t    *testing.T
	addr string // CAIRO_HTTP
	cmd  *exec.Cmd
	out  syncBuffer // what the program prints
	logs syncBuffer // the server's log
	done chan struct{}
}

// runProgram starts `cairo run args...` in dir ("": the tests' own).
func runProgram(t *testing.T, dir string, args []string, env ...string) *program {
	t.Helper()
	p := &program{t: t, addr: freeAddr(), done: make(chan struct{})}
	p.cmd = exec.Command(cairoBin, append([]string{"run"}, args...)...)
	p.cmd.Dir = dir
	p.cmd.Env = append(append(os.Environ(), "CAIRO_HTTP="+p.addr), env...)
	p.cmd.Stdout, p.cmd.Stderr = &p.out, io.MultiWriter(os.Stderr, &p.logs)
	if err := p.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() {
		_ = p.cmd.Wait()
		close(p.done)
	}()
	t.Cleanup(func() {
		_ = p.cmd.Process.Kill()
		<-p.done
	})
	return p
}

// serveProgram is runProgram for a program whose first server is CAIRO_HTTP.
func serveProgram(t *testing.T, dir string, args []string, env ...string) *program {
	t.Helper()
	p := runProgram(t, dir, args, env...)
	p.listens(p.addr)
	return p
}

// listens waits for the program's server on addr.
func (p *program) listens(addr string) {
	p.t.Helper()
	if err := waitFor(addr, 10*time.Second); err != nil {
		p.t.Fatalf("%v\n%s%s", err, p.out.String(), p.logs.String())
	}
}

// get is the body of a GET that must answer 200, from the program's first
// server.
func (p *program) get(path string) string {
	p.t.Helper()
	status, body := getBody(p.t, "http://"+p.addr+path)
	if status != 200 {
		p.t.Fatalf("GET %s: status %d: %s\n%s", path, status, body, p.logs.String())
	}
	return body
}

// end waits for the program's end and returns its exit status.
func (p *program) end() int {
	p.t.Helper()
	select {
	case <-p.done:
	case <-time.After(20 * time.Second):
		p.t.Fatalf("the program did not end\n%s%s", p.out.String(), p.logs.String())
	}
	return p.cmd.ProcessState.ExitCode()
}

// stop tells the program to stop and returns its exit status.
func (p *program) stop() int {
	p.t.Helper()
	if err := p.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		p.t.Fatal(err)
	}
	return p.end()
}

// ended checks the program's exit status and all that it printed.
func (p *program) ended(status, want int, out string) {
	p.t.Helper()
	if status != want || p.out.String() != out {
		p.t.Fatalf("exit status %d and %q, want %d and %q\n%s", status, p.out.String(), want, out, p.logs.String())
	}
}

// runScript runs code to its end, and returns what it printed, what it wrote
// to standard error, and its exit status.
func runScript(t *testing.T, code string, args ...string) (stdout, stderr string, status int) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "script.php")
	if err := os.WriteFile(file, []byte("<?php\n"+code), 0o644); err != nil {
		t.Fatal(err)
	}
	p := runProgram(t, "", append([]string{file}, args...))
	status = p.end()
	return p.out.String(), p.logs.String(), status
}

// A program with two HTTP servers, a gRPC server and a task beside them: the
// file runs once, whatever number of threads answers.
func TestRunServers(t *testing.T) {
	for _, threads := range []string{"1", "3"} {
		t.Run(threads+" threads", func(t *testing.T) {
			admin, grpc := freeAddr(), freeAddr()
			p := serveProgram(t, "", []string{"--threads", threads, "../examples/run/server.php"},
				"CAIRO_ADMIN="+admin, "CAIRO_GRPC="+grpc, "SHOP=The shop")
			p.listens(admin)
			p.listens(grpc)

			var wg sync.WaitGroup
			for range 20 {
				wg.Add(1)
				go func() {
					defer wg.Done()
					if status, body := getBody(t, "http://"+p.addr+"/"); status != 200 || body != "The shop" {
						t.Errorf("GET /: %d %s", status, body)
					}
				}()
			}
			wg.Wait()
			for range 5 {
				if got := p.get("/orders/7"); got != `{"queued":7}` {
					t.Fatalf("/orders/7: %s", got)
				}
			}
			waitUntil(t, "the five orders in the statistics", func() bool {
				_, body := getBody(t, "http://"+admin+"/stats")
				return body == `{"orders":5}`
			})
			client, logs, status := runScript(t, `require $argv[1];
				$stock = new Shop\StockClient($argv[2]);
				echo $stock->Get(new Shop\StockRequest(id: 7))->left;`, absolute(t, "../examples/run/gen/autoload.php"), grpc)
			if client != "93" || status != 0 {
				t.Fatalf("the gRPC call: %q, exit status %d\n%s", client, status, logs)
			}
			p.ended(p.stop(), 0, "starting\n"+strings.Repeat("order 7\n", 5)+"stopped\n")
		})
	}
}

func absolute(t *testing.T, path string) string {
	t.Helper()
	abs, err := filepath.Abs(path)
	if err != nil {
		t.Fatal(err)
	}
	return abs
}

// 50 requests that wait for a second do so side by side on one thread, which
// is the program's own, and on a request thread.
func TestRunWaitsSideBySide(t *testing.T) {
	for _, threads := range []string{"1", "2"} {
		t.Run(threads+" threads", func(t *testing.T) {
			t.Parallel()
			p := serveProgram(t, "", []string{"--threads", threads, "../examples/run/server.php"},
				"CAIRO_ADMIN="+freeAddr(), "CAIRO_GRPC="+freeAddr())
			s := nonblockingServer{addr: p.addr, logs: &p.logs}
			took, err := s.together(50, "/wait", "waited")
			if err != nil {
				t.Fatal(err)
			}
			if took > 3*time.Second {
				t.Fatalf("50 waits of 1 s took %s", took)
			}
		})
	}
}

// A script has its arguments, its tasks and its exit status, and nothing of a
// server.
func TestRunScript(t *testing.T) {
	start := time.Now()
	p := runProgram(t, "", []string{"../examples/run/script.php", "x", "--threads", "y"})
	status := p.end()
	if took := time.Since(start); took > 2500*time.Millisecond {
		t.Errorf("three waits of 1 s took %s", took)
	}
	for _, line := range []string{"x done\n", "--threads done\n", "y done\n", "3 waits of 1 s took 1 s\n"} {
		if !strings.Contains(p.out.String(), line) {
			t.Errorf("no %q in %q", line, p.out.String())
		}
	}
	if status != 0 || p.logs.String() != "" {
		t.Errorf("exit status %d, and on standard error %q", status, p.logs.String())
	}

	out, logs, status := runScript(t, `echo implode(',', array_slice($argv, 1)), ' ', PHP_SAPI; exit(7);`, "-r", "a")
	if out != "-r,a cli" || logs != "" || status != 7 {
		t.Errorf("printed %q and %q, exit status %d", out, logs, status)
	}
}

// PHP's own arguments are PHP's, as with the php command.
func TestRunPHPArguments(t *testing.T) {
	out, err := exec.Command(cairoBin, "run", "-r", "echo 6 * 7;").CombinedOutput()
	if err != nil || string(out) != "42" {
		t.Errorf("cairo run -r: %v %q", err, out)
	}
	cmd := exec.Command(cairoBin, "run", "-")
	cmd.Stdin = strings.NewReader("<?php echo 'from standard input';")
	if out, err = cmd.CombinedOutput(); err != nil || string(out) != "from standard input" {
		t.Errorf("cairo run -: %v %q", err, out)
	}
	if out, err = exec.Command(cairoBin, "run", "nothing-here.php").CombinedOutput(); err == nil || !strings.Contains(string(out), "nothing-here.php") {
		t.Errorf("a file that is not there: %v %q", err, out)
	}
}

// The threads that answer never run the file, and have what it made: classes,
// functions, constants, settings, and the objects its handlers lead to.
func TestRunCopiesWhatHandlersUse(t *testing.T) {
	for _, threads := range []string{"1", "3"} {
		t.Run(threads+" threads", func(t *testing.T) {
			p := serveProgram(t, "", []string{"--threads", threads, "testdata/run/state.php"})
			calls := map[string]int{}
			for range 12 {
				var got []any
				decode(t, p.get("/users/ann"), &got)
				if got[0] != "hi ann" || got[2] != true {
					t.Fatalf("/users/ann: %v", got)
				}
				calls["all"]++
			}
			cwd, err := os.Getwd()
			if err != nil {
				t.Fatal(err)
			}
			want, _ := json.Marshal(map[string]any{
				"constants": "7demo", "precision": "5", "zone": "Africa/Cairo", "env": "secret",
				"statics": map[string]int{"made": 2}, "global": 15, "enum": true,
				"date": "2026-01-02T03:04:05+02:00", "bag": 1, "closures": 32, "generator": []int{6, 4, 2}, "pool": 42, "cwd": cwd,
			})
			for range 6 {
				var got map[string]any
				decode(t, p.get("/state"), &got)
				delete(got, "mode")
				if have, _ := json.Marshal(got); string(have) != string(want) {
					t.Fatalf("/state:\n%s\nwant\n%s", have, want)
				}
			}
			p.ended(p.stop(), 0, "top\n")
		})
	}
}

// What the program sets of a request's own values is what each request
// starts from, and no request's change reaches the program or another one.
func TestRunRequestLocalValues(t *testing.T) {
	for _, threads := range []string{"1", "2"} {
		t.Run(threads+" threads", func(t *testing.T) {
			p := serveProgram(t, "", []string{"--threads", threads, "testdata/run/local.php"})
			s := nonblockingServer{addr: p.addr, logs: &p.logs}
			for range 3 {
				if _, err := s.together(10, "/", "default main, changed changed"); err != nil {
					t.Fatal(err)
				}
			}
			p.ended(p.stop(), 0, "default main\n")
		})
	}
}

// cairo.yml has the settings of the program and, by their addresses, of its
// servers, in every mode.
func TestRunReadsCairoYML(t *testing.T) {
	for _, mode := range []string{"fibers", "isolated", "classic"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			addr, other, unused := freeAddr(), freeAddr(), freeAddr()
			file := filepath.Join(t.TempDir(), "cairo.yml")
			yml := "app:\n  mode: " + mode + "\nthreads: 2\nini:\n  precision: 9\nhttp:\n  - listen: " + addr +
				"\n    compress: true\n    health: true\n  - listen: " + unused + "\n"
			if err := os.WriteFile(file, []byte(yml), 0o644); err != nil {
				t.Fatal(err)
			}
			p := runProgram(t, "", []string{"--config", file, "testdata/run/yml/server.php"}, "CAIRO_HTTP="+addr, "CAIRO_OTHER="+other)
			p.listens(addr)
			p.listens(other)

			req, err := http.NewRequest("GET", "http://"+addr+"/", nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Accept-Encoding", "gzip")
			resp, err := http.DefaultTransport.RoundTrip(req)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if got := resp.Header.Get("Content-Encoding"); resp.StatusCode != 200 || got != "gzip" {
				t.Errorf("compress: status %d, encoding %q", resp.StatusCode, got)
			}
			if status, _ := getBody(t, "http://"+addr+"/healthz"); status != 200 {
				t.Errorf("health: status %d", status)
			}
			if _, got := getBody(t, "http://"+other+"/"); got != "precision 9" {
				t.Errorf("ini: %s", got)
			}
			if want := "cairo.yml has settings for the http server on " + unused; !strings.Contains(p.logs.String(), want) {
				t.Errorf("no %q in the log", want)
			}
			p.ended(p.stop(), 0, "serving\nend\n")
		})
	}
}

// A server with no address has that of cairo.yml's first server, or of
// --listen in its place, and is told where cairo.yml has none.
func TestRunAddressFromCairoYML(t *testing.T) {
	dir, addr, given := t.TempDir(), freeAddr(), freeAddr()
	for name, text := range map[string]string{
		"cairo.yml":  "http:\n  - listen: " + addr + "\n    health: true\n  - listen: 127.0.0.1:1\n",
		"empty.yml":  "threads: 1\n",
		"server.php": "<?php\n$s = new Cairo\\Http\\Server();\n$s->get('/', fn () => Cairo\\Http\\Response::text('hi'));\n$s->serve();\necho 'end';\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	file := filepath.Join(dir, "server.php")
	for at, args := range map[string][]string{addr: nil, given: {"--listen", given}} {
		p := runProgram(t, "", append(args, "--config", filepath.Join(dir, "cairo.yml"), file))
		p.listens(at)
		if status, _ := getBody(t, "http://"+at+"/healthz"); status != 200 {
			t.Errorf("%v: the server has not the settings of cairo.yml: /healthz is %d", args, status)
		}
		p.ended(p.stop(), 0, "end")
	}
	p := runProgram(t, "", []string{"--config", filepath.Join(dir, "empty.yml"), file})
	p.ended(p.end(), 255, "")
	if want := "cairo.yml declares no http server: name the address to listen on"; !strings.Contains(p.logs.String(), want) {
		t.Errorf("no %q in the log:\n%s", want, p.logs.String())
	}
}

// A folder is a site, and a file with a Cairo\App is served as before.
func TestRunServesFoldersAndApps(t *testing.T) {
	site, addr := t.TempDir(), freeAddr()
	if err := os.WriteFile(filepath.Join(site, "index.php"), []byte(`<?php echo 'hello ', $_GET['name'];`), 0o644); err != nil {
		t.Fatal(err)
	}
	p := runProgram(t, "", []string{"--listen", addr, site})
	p.listens(addr)
	if status, body := getBody(t, "http://"+addr+"/?name=ann"); status != 200 || body != "hello ann" {
		t.Errorf("a folder: %d %q", status, body)
	}
	if status := p.stop(); status != 0 {
		t.Errorf("a folder: exit status %d", status)
	}

	p = serveProgram(t, "", []string{"--threads", "2", "testdata/reload/server.php"})
	if status, body := getBody(t, "http://"+p.addr+"/"); status != 200 || body == "" {
		t.Errorf("an App: %d %q", status, body)
	}
	if status := p.stop(); status != 0 {
		t.Errorf("an App: exit status %d", status)
	}
}

// `cairo php` names `cairo run` for a file that makes its own servers.
func TestPHPNamesRunForServers(t *testing.T) {
	cmd := exec.Command(cairoBin, "php", "testdata/run/yml/server.php")
	cmd.Env = append(os.Environ(), "CAIRO_HTTP="+freeAddr())
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || !strings.Contains(string(out), "`cairo run`") {
		t.Errorf("%v %s", err, out)
	}
}

// `cairo serve` runs such a file as a program too, with its options on either
// side: with no file named it is what the images start.
func TestServeRunsAProgram(t *testing.T) {
	file, err := filepath.Abs("testdata/run/yml/server.php")
	if err != nil {
		t.Fatal(err)
	}
	app := t.TempDir()
	if err := os.Symlink(file, filepath.Join(app, "server.php")); err != nil {
		t.Fatal(err)
	}
	for name, args := range map[string][]string{"named": {file, "--threads", "2"}, "the image's": nil} {
		t.Run(name, func(t *testing.T) {
			addr := freeAddr()
			cmd := exec.Command(cairoBin, append([]string{"serve"}, args...)...)
			cmd.Dir = app
			cmd.Env = append(os.Environ(), "CAIRO_HTTP="+addr, "CAIRO_OTHER="+freeAddr())
			var out strings.Builder
			cmd.Stdout, cmd.Stderr = &out, os.Stderr
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			if err := waitFor(addr, 10*time.Second); err != nil {
				_ = cmd.Process.Kill()
				t.Error(err)
			} else if status, _ := getBody(t, "http://"+addr+"/"); status != 200 {
				t.Errorf("status %d", status)
			}
			_ = cmd.Process.Signal(syscall.SIGTERM)
			if err := cmd.Wait(); err != nil || out.String() != "serving\nend\n" {
				t.Errorf("%v, and the program printed %q", err, out.String())
			}
		})
	}
}
