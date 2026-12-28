package test

import (
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// raceServer is a server with test/testdata/races/server.php.
type raceServer struct {
	addr string
	cmd  *exec.Cmd
	logs *syncBuffer
}

func runRaces(t *testing.T, env []string, args ...string) *raceServer {
	t.Helper()
	s := &raceServer{addr: freeAddr(), logs: &syncBuffer{}}
	s.cmd = exec.Command(cairoBin, append([]string{"serve"}, args...)...)
	s.cmd.Env = append(append(os.Environ(), "CAIRO_HTTP="+s.addr), env...)
	s.cmd.Stdout, s.cmd.Stderr = os.Stderr, s.logs
	if err := s.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if s.cmd.ProcessState == nil {
			_ = s.cmd.Process.Kill()
			_ = s.cmd.Wait()
		}
	})
	if err := waitFor(s.addr, 10*time.Second); err != nil {
		t.Fatalf("%v\n%s", err, s.logs.String())
	}
	return s
}

func (s *raceServer) get(t *testing.T, path string) string {
	t.Helper()
	client := http.Client{Timeout: 20 * time.Second}
	resp, err := client.Get("http://" + s.addr + path)
	if err != nil {
		t.Errorf("%s: %v\n%s", path, err, s.logs.String())
		return ""
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != 200 {
		t.Errorf("%s: %d %s %v\n%s", path, resp.StatusCode, body, err, s.logs.String())
	}
	return string(body)
}

// overlap asks for first, which pauses in the middle, has second run from
// its start to its end meanwhile, and lets first go on.
func (s *raceServer) overlap(t *testing.T, first, second string) {
	t.Helper()
	var paused sync.WaitGroup
	paused.Go(func() { s.get(t, first+"&pause=1") })
	s.get(t, "/in")
	s.get(t, second)
	s.get(t, "/out")
	paused.Wait()
}

// stop ends the server and returns its exit status.
func (s *raceServer) stop(t *testing.T) int {
	t.Helper()
	_ = s.cmd.Process.Signal(os.Interrupt)
	err := s.cmd.Wait()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		t.Fatal(err)
	}
	return s.cmd.ProcessState.ExitCode()
}

// races is the log's reports, one a line.
func (s *raceServer) races() []string {
	var found []string
	for line := range strings.Lines(s.logs.String()) {
		if strings.Contains(line, `msg="race (`) {
			found = append(found, line)
		}
	}
	return found
}

const racesApp = "testdata/races/server.php"

// Each mistake is reported once, with the kind it is and the lines it is
// made of, and the server that found them ends with status 66.
func TestRaceDetector(t *testing.T) {
	s := runRaces(t, nil, racesApp, "--race")
	const stale, foreign = `msg="race (stale write)"`, `msg="race (another request's value)"`
	s.overlap(t, "/untouched?u=a", "/untouched?u=b")
	if found := s.races(); len(found) != 1 || !strings.Contains(found[0], foreign+` property=Untouched::$user `) {
		t.Errorf("the first use of a class's statics: want one report, got:\n%s", strings.Join(found, ""))
	}
	for _, c := range []struct{ kind, property, first, second string }{
		{stale, "stale", "/stale?u=a", "/stale"},
		{stale, "single", "/single?u=a", "/single"},
		{stale, "whole", "/whole?u=a", "/whole?u=b"},
		{stale, "rows", "/flush?u=a", "/log?u=b"},
		{foreign, "user", "/user?u=a", "/user?u=b"},
		{foreign, "list", "/list?u=a", "/list?u=b"},
		{foreign, "sorted", "/sorted?u=a", "/sorted?u=b"},
		{stale, "locale", "/locale?u=fr", "/locale?u=de"},
		{stale, "hidden", "/hidden?u=a", "/hidden"},
		{stale, "dynamic", "/dynamic?u=a", "/dynamic"},
	} {
		before := len(s.races())
		s.overlap(t, c.first, c.second)
		s.overlap(t, c.first, c.second) // told once
		found := s.races()[before:]
		if len(found) != 1 || !strings.Contains(found[0], c.kind+` property=S::$`+c.property+" ") {
			t.Errorf("%s: want one report of S::$%s with %s, got:\n%s", c.first, c.property, c.kind, strings.Join(found, ""))
		}
	}
	s.get(t, "/tasks")
	waitUntil(t, "a race that a time slice makes", func() bool {
		var both sync.WaitGroup
		both.Go(func() { s.get(t, "/sliced") })
		both.Go(func() { s.get(t, "/sliced") })
		both.Wait()
		return strings.Contains(s.logs.String(), `property=S::$sliced `)
	})
	if n := len(s.races()); n != 13 {
		t.Errorf("want 13 reports, one for each property, got %d:\n%s", n, strings.Join(s.races(), ""))
	}
	if got := s.stop(t); got != 66 {
		t.Errorf("exit status %d, want 66", got)
	}
	if !strings.Contains(s.logs.String(), "the race detector found 13 races") {
		t.Errorf("no count at the end:\n%s", s.logs.String())
	}
}

// What tasks share on purpose is not reported, and a server that found
// nothing ends as any other.
func TestRaceDetectorIsQuiet(t *testing.T) {
	s := runRaces(t, nil, racesApp, "--race")
	for _, path := range []string{"steps", "memo", "cache", "bounded", "registry", "counted", "restored",
		"service", "local", "same", "rate"} {
		s.overlap(t, "/"+path+"?u=a", "/"+path+"?u=b")
		s.overlap(t, "/"+path+"?u=c", "/"+path+"?u=d")
	}
	s.overlap(t, "/world?u=a", "/world?u=b")
	if found := s.races(); len(found) != 0 {
		t.Errorf("reports of no race:\n%s", strings.Join(found, ""))
	}
	if !strings.Contains(s.logs.String(), "requests run in worlds") {
		t.Errorf("not told that worlds are not watched:\n%s", s.logs.String())
	}
	if got := s.stop(t); got != 0 {
		t.Errorf("exit status %d, want 0\n%s", got, s.logs.String())
	}
}

// Where a thread runs one request at a time, its tasks still share.
func TestRaceDetectorInIsolatedMode(t *testing.T) {
	s := runRaces(t, []string{"RACES_MODE=isolated"}, racesApp, "--race")
	for _, u := range []string{"a", "b", "c"} {
		s.get(t, "/user?u="+u)
		s.get(t, "/list?u="+u)
		s.get(t, "/stale?u="+u)
	}
	s.get(t, "/tasks")
	if found := s.races(); len(found) != 1 || !strings.Contains(found[0], `property=S::$tasks `) {
		t.Errorf("want the race of two tasks alone:\n%s", strings.Join(found, ""))
	}
	if got := s.stop(t); got != 66 {
		t.Errorf("exit status %d, want 66", got)
	}
}

// The ways to turn it on and off: the flag, the environment, cairo.yml and
// server.php, which has the process start anew in place.
func TestRaceDetectorSwitches(t *testing.T) {
	yml := filepath.Join(t.TempDir(), "cairo.yml")
	app, err := filepath.Abs(racesApp)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(yml, []byte("app:\n  entry: "+app+"\ndiagnostics:\n  detect_races: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name string
		env  []string
		args []string
		on   bool
	}{
		{"nothing", nil, []string{racesApp}, false},
		{"environment", []string{"CAIRO_RACE=on"}, []string{racesApp}, true},
		{"environment off", []string{"CAIRO_RACE=off", "RACES_DECLARED=on"}, []string{racesApp}, false},
		{"flag over environment", []string{"CAIRO_RACE=on"}, []string{racesApp, "--race=false"}, false},
		{"server.php", []string{"RACES_DECLARED=on"}, []string{racesApp}, true},
		{"server.php off", []string{"RACES_DECLARED=off"}, []string{racesApp}, false},
		{"flag over server.php", []string{"RACES_DECLARED=on"}, []string{racesApp, "--race=false"}, false},
		{"cairo.yml", nil, []string{"--config", yml}, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			s := runRaces(t, c.env, c.args...)
			if off := s.get(t, "/jit") == "disable"; off != c.on {
				t.Errorf("the JIT is off: %v, want %v", off, c.on)
			}
			s.overlap(t, "/stale?u=a", "/stale")
			want := 0
			if c.on {
				want = 66
			}
			if n := len(s.races()); (n == 1) != c.on {
				t.Errorf("%d reports, detector on: %v\n%s", n, c.on, s.logs.String())
			}
			if got := s.stop(t); got != want {
				t.Errorf("exit status %d, want %d\n%s", got, want, s.logs.String())
			}
		})
	}
}

// A server that starts anew in place still knows at its end what it found
// before.
func TestRaceDetectorCountsAcrossARestart(t *testing.T) {
	code, err := os.ReadFile(racesApp)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "server.php")
	if err := os.WriteFile(file, code, 0o600); err != nil {
		t.Fatal(err)
	}
	s := runRaces(t, []string{"RACES_DECLARED=on"}, file, "--watch")
	s.overlap(t, "/stale?u=a", "/stale")
	more := strings.Replace(string(code), "return $app;", `$route('/more', static fn () => 'more'); return $app;`, 1)
	if err := os.WriteFile(file, []byte(more), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := waitForAnswer("http://"+s.addr+"/more", "more", 10*time.Second); err != nil {
		t.Fatalf("%v\n%s", err, s.logs.String())
	}
	if got := s.get(t, "/jit"); got != "disable" {
		t.Errorf("opcache.jit is %q in the new process", got)
	}
	if got := s.stop(t); got != 66 || len(s.races()) != 1 {
		t.Errorf("exit status %d, want 66\n%s", got, s.logs.String())
	}
}

// A property that App::detectRaces() is told to ignore is ignored however
// the detector was turned on, and counts for nothing.
func TestRaceDetectorIgnores(t *testing.T) {
	for _, args := range [][]string{{racesApp}, {racesApp, "--race"}} {
		s := runRaces(t, []string{"RACES_DECLARED=on"}, args...)
		s.overlap(t, "/ignored?u=a", "/ignored")
		if found := s.races(); len(found) != 0 {
			t.Errorf("%v: %s", args, strings.Join(found, ""))
		}
		if got := s.stop(t); got != 0 {
			t.Errorf("%v: exit status %d, want 0", args, got)
		}
	}
}

// examples/races: the first three routes race, their other versions do not.
func TestRacesExample(t *testing.T) {
	s := runRaces(t, nil, "../examples/races/server.php", "--race")
	twice := func(a, b string) {
		var both sync.WaitGroup
		both.Go(func() { s.get(t, a) })
		both.Go(func() { s.get(t, b) })
		both.Wait()
	}
	twice("/safe/buy", "/safe/buy")
	twice("/safe/pay", "/safe/pay")
	twice("/safe/hello/ada", "/safe/hello/bob")
	twice("/safe/client", "/safe/client")
	if found := s.races(); len(found) != 0 {
		t.Errorf("reports of the safe routes:\n%s", strings.Join(found, ""))
	}
	for property, ask := range map[string][2]string{
		"Stock::$left":       {"/buy", "/buy"},
		"CurrentUser::$name": {"/hello/ada", "/hello/bob"},
	} {
		waitUntil(t, "a report of "+property, func() bool {
			twice(ask[0], ask[1])
			return strings.Contains(s.logs.String(), "property="+property+" ")
		})
	}
	if got := s.stop(t); got != 66 {
		t.Errorf("exit status %d, want 66", got)
	}
}
