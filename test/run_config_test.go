package test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// configProgram starts code, which has Cairo\Config and its kin imported, as
// a program in a directory of its own that also has files.
func configProgram(t *testing.T, code string, files map[string]string, args []string, env ...string) *program {
	t.Helper()
	dir := t.TempDir()
	write := func(name, text string) {
		t.Helper()
		file := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for name, text := range files {
		write(name, text)
	}
	write("server.php", "<?php\nuse Cairo\\{Config, Hook, Native};\nuse Cairo\\Http\\{Response, Server};\n"+
		"use function Cairo\\{go, handle, sleep};\n"+code)
	return runProgram(t, dir, append(args, "server.php"), env...)
}

// Config has each setting that App has for the process, and sets the same.
func TestConfigSetsWhatAppSets(t *testing.T) {
	p := runProgram(t, "", []string{"testdata/run/config/same.php"})
	p.ended(p.end(), 0, "compared 21\n")
}

// The example: its threads, and a report of a slow request.
func TestConfigExample(t *testing.T) {
	p := serveProgram(t, "", []string{"../examples/run/settings.php"})
	if got := p.get("/report"); got != "done" {
		t.Errorf("/report: %s", got)
	}
	waitUntil(t, "the slow request's line", func() bool {
		return strings.Contains(p.logs.String(), "slow request") && strings.Contains(p.logs.String(), "/report")
	})
	if !strings.Contains(p.logs.String(), "request_threads=2") {
		t.Errorf("not 2 threads:\n%s", p.logs.String())
	}
	if status, got := getBody(t, "http://"+p.addr+"/late"); status != 409 || !strings.HasPrefix(got, "Cairo\\Config::threads()") {
		t.Errorf("/late: %d %s", status, got)
	}
	p.ended(p.stop(), 0, "")
}

// What a program sets is what the threads that serve it have, in each mode.
func TestConfigReachesTheServers(t *testing.T) {
	for _, mode := range []string{"fibers", "isolated", "classic"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			p := serveProgram(t, "", []string{"testdata/run/config/server.php"}, "MODE="+mode, "THREADS=2")
			if got := p.get("/slow"); got != "slow" {
				t.Errorf("/slow: %s", got)
			}
			for i := range 8 {
				p.get(fmt.Sprintf("/keeps/%d", i))
			}
			if resets := p.get("/resets"); (resets != "0") != (mode == "isolated") {
				t.Errorf("resetAfterRequest() ran %s times", resets)
			}
			if got, want := p.get("/late"), "Cairo\\Config::maxMemory() is for the program itself"; !strings.HasPrefix(got, want) {
				t.Errorf("a setting in a request: %s", got)
			}
			for range 50 {
				p.get("/resets")
			}
			p.ended(p.stop(), 0, "main\ntask\nend\n")

			logs := p.logs.String()
			for want, in := range map[string]bool{
				`msg="php threads started" request_threads=2 offload_threads=1`:             true,
				`msg="slow request" route="GET /slow"`:                                      true,
				`msg="static changed by a request" route="GET /keeps/{name}" static=Kept::`: mode != "classic", // a request's statics end with it
				`reason=max_requests`: mode != "classic", // which serves its requests one after another as PHP requests
			} {
				if strings.Contains(logs, want) != in {
					t.Errorf("in the log: %v, want %v: %s\n%s", !in, in, want, logs)
				}
			}
		})
	}
}

// With threads(1) the requests run beside the program, on its own thread,
// and share its variables; --threads says otherwise.
func TestConfigThreads(t *testing.T) {
	const code = `Config::threads(1);
		$n = 40;
		$s = new Server(getenv('CAIRO_HTTP'));
		$s->get('/', function () use (&$n) { return Response::text((string) ++$n); });
		go(function () use (&$n) { $n++; });
		$s->serve();
		echo $n;`
	p := configProgram(t, code, nil, nil)
	p.listens(p.addr)
	p.get("/")
	if got := p.get("/"); got != "43" {
		t.Errorf("the second request counts %s, want 43", got)
	}
	p.ended(p.stop(), 0, "43")

	p = configProgram(t, code, nil, []string{"--threads", "2"})
	p.ended(p.end(), 255, "")
	if want := "$n"; !strings.Contains(p.logs.String(), want) || !strings.Contains(p.logs.String(), "reference") {
		t.Errorf("two threads cannot share a reference, and the log does not say so:\n%s", p.logs.String())
	}
}

// A setting that cannot be is refused, with the line that asks for it.
func TestConfigRefuses(t *testing.T) {
	const serve = "\n$s = new Server(getenv('CAIRO_HTTP')); $s->get('/', fn () => Response::text('x'));"
	for name, c := range map[string]struct {
		code, yml string
		want      []string
	}{
		"a value that is none": {`Config::threads(-3);`, "", []string{"threads", "server.php(5)"}},
		"a mode that is none":  {`Config::concurrency('some');`, "", []string{"concurrency", "server.php(5)"}},
		"after serve()": {serve + "go(function () { sleep(0.1); Config::threads(4); });\n$s->serve();", "",
			[]string{"the program's servers have started"}},
		"in cairo.yml too": {`Config::threads(4);`, "threads: 2\n", []string{"cairo.yml:1", "server.php:5"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var files map[string]string // an empty cairo.yml is refused
			if c.yml != "" {
				files = map[string]string{"cairo.yml": c.yml}
			}
			p := configProgram(t, c.code, files, nil)
			if status := p.end(); status != 255 {
				t.Errorf("exit status %d, want 255", status)
			}
			for _, want := range c.want {
				if !strings.Contains(p.logs.String(), want) {
					t.Errorf("no %q in the log:\n%s", want, p.logs.String())
				}
			}
		})
	}

	// A folder's script, and a file with a Cairo\App, are no programs.
	site, addr := t.TempDir(), freeAddr()
	page := `<?php try { Cairo\Config::threads(2); } catch (LogicException $e) { echo $e->getMessage(); }`
	if err := os.WriteFile(filepath.Join(site, "index.php"), []byte(page), 0o644); err != nil {
		t.Fatal(err)
	}
	p := runProgram(t, "", []string{"--listen", addr, site})
	p.listens(addr)
	if _, got := getBody(t, "http://"+addr+"/"); !strings.HasPrefix(got, `Cairo\Config::threads() is for a program`) {
		t.Errorf("in a folder: %s", got)
	}
}

// The program's own thread takes a setting at the call, with no server too:
// its tasks have it.
func TestConfigOfTheProgramsOwnThread(t *testing.T) {
	// ticks is how often a task that sleeps 1 ms at a time gets the thread
	// while another computes for 100 ms, in code that can give way anywhere.
	const ticks = `
		$n = 0; $done = false;
		go(function () use (&$n, &$done) { while (!$done) { sleep(0.001); $n++; } });
		go(function () use (&$done) { for ($end = hrtime(true) + 100e6; hrtime(true) < $end;) { for ($i = 0; $i < 1000; $i++) { } } $done = true; });
		sleep(0.001);
		while (!$done) { sleep(0.005); }
		echo $n > 3 ? 'gives way' : "keeps the thread";`
	// waits is whether a task runs while PHP's own usleep() waits; no slice
	// ends beside it, which would let the task run too.
	const waits = `
		Config::timeSlice(0);
		$n = 0;
		go(function () use (&$n) { sleep(0.001); $n++; });
		usleep(50000);
		echo $n > 0 ? 'beside' : 'alone';`
	for name, c := range map[string]struct {
		code, want string
		args       []string
	}{
		"timeSlice()":                {`Config::timeSlice(0.002);` + ticks, "gives way", nil},
		"timeSlice(0)":               {`Config::timeSlice(0);` + ticks, "keeps the thread", nil},
		"--time-slice over it":       {`Config::timeSlice(0.002);` + ticks, "keeps the thread", []string{"--time-slice", "0"}},
		"hooks(NONE)":                {`Config::hooks(Hook::NONE);` + waits, "alone", nil},
		"hooks(NONE), and back":      {`Config::hooks(Hook::NONE); Config::hooks(Hook::ALL);` + waits, "beside", nil},
		"offloadThreads() to a file": {`Config::offloadThreads(2); echo Cairo\offload('strtoupper', 'done');`, "DONE", nil},
	} {
		t.Run(name, func(t *testing.T) {
			p := configProgram(t, c.code, nil, c.args)
			p.ended(p.end(), 0, c.want)
		})
	}

	// A list of extensions is the thread's: not while a task is inside one.
	p := configProgram(t, `Config::nonBlocking(['standard:pclose']);
		go(function () { $p = popen('sleep 0.3', 'r'); pclose($p); echo "closed\n"; });
		sleep(0.1);
		try { Config::nonBlocking(['ctype']); } catch (LogicException $e) { echo "refused\n"; }
		sleep(0.5);
		Config::nonBlocking(['ctype']);
		echo "listed\n";`, nil, nil)
	p.ended(p.end(), 0, "refused\nclosed\nlisted\n")
}

// detectBlocking() watches the program's own thread where that serves.
func TestConfigDetectsBlockingBesideTheProgram(t *testing.T) {
	for _, threads := range []string{"1", "2"} {
		t.Run(threads+" threads", func(t *testing.T) {
			t.Parallel()
			p := configProgram(t, `Config::threads((int) getenv('THREADS'));
				Config::detectBlocking(0.05);
				$s = new Server(getenv('CAIRO_HTTP'));
				$s->get('/', function () { hash_pbkdf2('sha256', 'a', 'b', 900000); return Response::text('x'); });
				$s->serve();`, nil, nil, "THREADS="+threads)
			p.listens(p.addr)
			p.get("/")
			waitUntil(t, "the report of the blocking call", func() bool { return strings.Contains(p.logs.String(), "kept its PHP thread busy") })
			p.ended(p.stop(), 0, "")
		})
	}
}

// detectRaces() has the program start once more, with the detector, and the
// exit status tells of a race, of a script's too.
func TestConfigDetectsRaces(t *testing.T) {
	const race = `
		final class Stock { public static int $left = 10; }
		function buy(): void { $left = Stock::$left; sleep(0.01); Stock::$left = $left - 1; }
		go(buy(...)); go(buy(...)); sleep(0.05); echo "sold\n";`
	for name, c := range map[string]struct {
		code   string
		args   []string
		out    string
		status int
	}{
		"in the file":       {"Config::detectRaces();\necho \"main\\n\";" + race, nil, "main\nsold\n", 66},
		"--race":            {race, []string{"--race"}, "sold\n", 66},
		"--race=false wins": {"Config::detectRaces();" + race, []string{"--race=false"}, "sold\n", 0},
		"no detector":       {race, nil, "sold\n", 0},
		"no race":           {`Config::detectRaces(); echo "ok";`, nil, "ok", 0},
		"its own status":    {`Config::detectRaces(); exit(3);`, nil, "", 3},
		"ignored":           {`Config::detectRaces(ignore: ['Stock::$left']);` + race, nil, "sold\n", 0},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p := configProgram(t, c.code, nil, c.args)
			p.ended(p.end(), c.status, c.out)
		})
	}
}

// The files of Composer run on every thread that answers requests. What
// they set is set once, by the program.
func TestConfigInAComposerFile(t *testing.T) {
	files := map[string]string{
		"vendor/autoload.php":               `<?php require_once __DIR__ . '/composer/autoload_real.php'; require_once __DIR__ . '/../settings.php';`,
		"vendor/composer/autoload_real.php": `<?php`,
		"settings.php": `<?php Cairo\Config::threads(2); Cairo\Config::hooks(Cairo\Hook::ALL);
			Cairo\handle('from.a.file', fn () => null); file_put_contents(__DIR__ . '/ran', "x", FILE_APPEND);`,
	}
	p := configProgram(t, `require __DIR__ . '/vendor/autoload.php';
		$s = new Server(getenv('CAIRO_HTTP'));
		$s->get('/', fn () => Response::text(file_get_contents(__DIR__ . '/ran')));
		$s->serve();`, files, nil)
	p.listens(p.addr)
	if got := p.get("/"); got != "xxx" {
		t.Errorf("the file ran %d times, want 3: the program and its two threads", len(got))
	}
	p.ended(p.stop(), 0, "")
	if strings.Contains(p.logs.String(), "level=ERROR") {
		t.Errorf("errors in the log:\n%s", p.logs.String())
	}
}

// Go calls a handler that a program declares, on a thread of the servers.
func TestHandleInAProgram(t *testing.T) {
	needsNative(t)
	for _, threads := range []string{"1", "2"} {
		t.Run(threads+" threads", func(t *testing.T) {
			t.Parallel()
			p := configProgram(t, `Config::threads((int) getenv('THREADS'));
				$greeting = 'hello ';
				handle('greet', fn (array $args) => $greeting . $args['name']);
				$s = new Server(getenv('CAIRO_HTTP'));
				$s->get('/', fn () => Response::json(Native::call('probe.callback', ['handler' => 'greet', 'args' => ['name' => 'Go']])));
				$s->serve();`, nil, nil, "THREADS="+threads)
			p.listens(p.addr)
			var got string
			if err := json.Unmarshal([]byte(p.get("/")), &got); err != nil || got != "hello Go" {
				t.Errorf("the handler's answer: %q, %v", got, err)
			}
			p.ended(p.stop(), 0, "")
		})
	}
}
