package test

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"
)

// startWorlds serves examples/worlds: a "framework" that keeps its state in
// statics, and a booted app, with its world, for each request in flight.
func startWorlds(t *testing.T, mode string, threads int) string {
	t.Helper()
	addr := freeAddr()
	cmd := exec.Command(cairoBin, "serve", "../examples/worlds/server.php", "--threads", fmt.Sprint(threads))
	cmd.Env = append(os.Environ(), "CAIRO_HTTP="+addr, "CAIRO_MODE="+mode)
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Signal(os.Interrupt)
		_ = cmd.Wait()
	})
	if err := waitFor(addr, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	return addr
}

type worldTenant struct {
	App, Served int
	Region      string
	Before      struct{ Tenant, Trace string }
	After       struct{ Tenant, Trace string }
}

// together fetches path(i) for n requests at once and decodes each answer.
func together[T any](t *testing.T, n int, path func(i int) string) []T {
	t.Helper()
	out := make([]T, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() { decode(t, fetchBody(t, path(i)), &out[i]) })
	}
	wg.Wait()
	return out
}

// 50 requests on ONE PHP thread each take a booted app, set the tenant in a
// plain static of it, wait 200 ms while the others run, and read it back
// from an async() task. Nothing is registered: each must see its own value,
// on an app of its own, and the 50 must still run side by side. The next
// request of an app then finds what the app's last one left, while a
// registered static starts from its boot value in every request.
func TestWorldsKeepEachAppsStatics(t *testing.T) {
	addr := startWorlds(t, "fibers", 1)
	const n = 50
	start := time.Now()
	first := together[worldTenant](t, n, func(i int) string { return fmt.Sprintf("http://%s/tenant?name=t%d", addr, i) })
	elapsed := time.Since(start)
	left, served := map[int]string{}, map[int]int{}
	for i, r := range first {
		want := fmt.Sprintf("t%d", i)
		if r.After.Tenant != want || r.After.Trace != want || r.Before.Tenant != "none" || r.Before.Trace != "boot" || r.Region != "eu" || r.Served != 1 {
			t.Errorf("request %d: %+v, want tenant and trace %s after, none and boot before, region eu, served 1", i, r, want)
		}
		left[r.App], served[r.App] = want, 1
	}
	if len(left) != n {
		t.Errorf("%d requests in flight ran on %d apps", n, len(left))
	}
	t.Logf("%d requests, each on a booted app in its world, each waiting 200 ms, on 1 PHP thread: %s", n, elapsed.Round(time.Millisecond))
	if elapsed > time.Second {
		t.Errorf("took %s: the requests did not run side by side", elapsed)
	}

	for i := range 5 {
		var r worldTenant
		name := fmt.Sprintf("next%d", i)
		decode(t, fetchBody(t, "http://"+addr+"/tenant?name="+name), &r)
		if r.Before.Tenant != left[r.App] || r.Served != served[r.App]+1 || r.Before.Trace != "boot" || r.After.Tenant != name {
			t.Errorf("app %d's next request: %+v, want before=%s served=%d trace=boot after=%s", r.App, r, left[r.App], served[r.App]+1, name)
		}
		left[r.App], served[r.App] = name, r.Served
	}

	var outside struct {
		Tenant, Region string
		App            *int
	}
	decode(t, fetchBody(t, "http://"+addr+"/outside"), &outside)
	if outside.Tenant != "none" || outside.Region != "eu" || outside.App != nil {
		t.Errorf("outside every world: %+v, want what server.php left (none, eu, no app)", outside)
	}
}

// A class that the requests load after the server started, whose statics
// are declared with constant expressions: 20 requests on 20 apps load it,
// wait before any has used it, then each changes its statics and waits
// again. Each app finds them as declared and reads its own back. On two
// threads, so that one of them has the class from opcache.
func TestWorldsStartAClassLoadedLaterAsDeclared(t *testing.T) {
	addr := startWorlds(t, "fibers", 2)
	const n = 20
	for round := range 2 {
		got := together[map[string]any](t, n, func(i int) string { return fmt.Sprintf("http://%s/late?name=u%d", addr, i) })
		fresh := 0
		for i, r := range got {
			name := fmt.Sprintf("u%d", i)
			before, _ := r["before"].(map[string]any)
			roles, _ := r["roles"].(map[string]any)
			seen, _ := before["roles"].(map[string]any)
			limit, _ := before["limit"].(float64)
			if roles["root"] != "admin" || roles[name] != "member" || len(roles) != len(seen)+boolInt(seen[name] == nil) || r["owner"] != name || r["limit"] != limit+1 {
				t.Errorf("round %d, request %d: %v, want its own changes on top of what its app had", round, i, r)
			}
			if before["owner"] == nil {
				fresh++
				if len(seen) != 1 || seen["root"] != "admin" || limit != 20 {
					t.Errorf("round %d, request %d: an app that had not used the class found %v, want it as declared", round, i, before)
				}
			}
		}
		if round == 0 && fresh != n {
			t.Errorf("%d of %d apps found the class as declared in the first round", fresh, n)
		}
	}
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// A task that takes an app of its own runs in that app's world and leaves
// its request's alone, and a fiber that the app made runs in the world of
// the code that resumed it.
func TestWorldsOfTasksAndOfTheAppsFibers(t *testing.T) {
	addr := startWorlds(t, "fibers", 1)
	var nested struct {
		App    int
		Tenant string
		Inner  struct {
			App    int
			Tenant string
		}
	}
	decode(t, fetchBody(t, "http://"+addr+"/nested?name=outer"), &nested)
	if nested.Tenant != "outer" || nested.Inner.Tenant != "none" || nested.Inner.App == nested.App {
		t.Errorf("a task on an app of its own: %+v, want the request's tenant still outer and the task's app another, as declared", nested)
	}
	got := together[struct {
		Tenant string
		App    int
	}](t, 10, func(i int) string { return fmt.Sprintf("http://%s/fiber?name=f%d", addr, i) })
	apps := map[int]bool{}
	for i, r := range got {
		if want := fmt.Sprintf("f%d!", i); r.Tenant != want {
			t.Errorf("request %d has tenant %q after its fiber, want %s", i, r.Tenant, want)
		}
		apps[r.App] = true
	}
	if len(apps) != 10 {
		t.Errorf("10 requests in flight ran on %d apps", len(apps))
	}
}

// Where one request runs at a time on a thread, a world is entered and left
// the same way: the app's statics are its own, and outside they are as
// server.php left them.
func TestWorldsInTheOtherModes(t *testing.T) {
	for _, mode := range []string{"isolated", "classic"} {
		t.Run(mode, func(t *testing.T) {
			addr := startWorlds(t, mode, 1)
			for i := range 3 {
				var r worldTenant
				name := fmt.Sprintf("m%d", i)
				decode(t, fetchBody(t, "http://"+addr+"/tenant?name="+name), &r)
				before := "none"
				if mode == "isolated" && i > 0 {
					before = fmt.Sprintf("m%d", i-1) // the thread's one app, from its last request
				}
				if r.After.Tenant != name || r.Before.Tenant != before || r.Before.Trace != "boot" || r.Region != "eu" {
					t.Errorf("request %d: %+v, want tenant %s after and %s before", i, r, name, before)
				}
				var outside struct{ Tenant string }
				decode(t, fetchBody(t, "http://"+addr+"/outside"), &outside)
				if outside.Tenant != "none" {
					t.Errorf("outside every world the tenant is %q, want none", outside.Tenant)
				}
			}
		})
	}
}

// A static that is registered as request-local once a World was made has a
// value per world already: the registration is refused, and says what to do.
func TestRequestLocalRegisteredAfterAWorld(t *testing.T) {
	cmd := exec.Command(cairoBin, "serve", "testdata/worlds-registered-late/server.php", "--threads", "1")
	cmd.Env = append(os.Environ(), "CAIRO_HTTP="+freeAddr())
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("the server started and stopped without an error:\n%s", out)
	}
	if want := "Tenant::$current has a value per world already: register it before the first"; !strings.Contains(string(out), want) {
		t.Errorf("the server's output does not say %q:\n%s", want, out)
	}
}
