package test

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
)

// together is the answers to GETs of paths that are sent at once.
func (p *program) together(paths ...string) []string {
	p.t.Helper()
	answers := make([]string, len(paths))
	var wg sync.WaitGroup
	for i, path := range paths {
		wg.Add(1)
		go func() {
			defer wg.Done()
			status, body := getBody(p.t, "http://"+p.addr+path)
			answers[i] = body
			if status != 200 {
				answers[i] = fmt.Sprintf("status %d: %s", status, body)
			}
		}()
	}
	wg.Wait()
	return answers
}

// eachMode serves testdata/places on one PHP thread, with fibers and one
// request at a time.
func eachMode(t *testing.T, test func(t *testing.T, p *program, flag string)) {
	dir := t.TempDir()
	for _, who := range []string{"a", "b", "c"} {
		if err := os.MkdirAll(filepath.Join(dir, who), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, who, "of-"+who), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, mode := range []string{"fiber", "isolated"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			flag := filepath.Join(t.TempDir(), "flag")
			p := serveProgram(t, "", []string{"--threads", "1", "--mode", mode, "testdata/places/server.php"}, "DIRECTORIES="+dir, "FLAG="+flag)
			test(t, p, flag)
		})
	}
}

// What a function of PHP's keeps for its next call is the request's own: no
// other request of the thread reads it or moves it on, while the request
// waits or after its time slice, and the thread's next request finds none of
// it.
func TestAPlaceOfAFunctionIsTheRequestsOwn(t *testing.T) {
	eachMode(t, func(t *testing.T, p *program, _ string) {
		each := func(path, want string) {
			t.Helper()
			for i, got := range p.together(path+"/a", path+"/b", path+"/c") {
				if want := strings.ReplaceAll(want, "?", string("abc"[i])); got != want {
					t.Errorf("%s: %q, want %q", path, got, want)
				}
			}
		}
		each("/strtok", "?-1 ?-2 ?-3 ?-4")
		each("/sliced", "?-1 ?-2 ?-3 ?-4")
		each("/form", `<form action="p.php"><input type="hidden" name="token" value="?" /></form>`)
		each("/readdir", "of-?")
		if p.get("/begun/a"); p.get("/goes-on") != "false" {
			t.Error("strtok() went on in the text of the request before")
		}
	})
}

func TestResponseHeadersAreTheRequestsOwn(t *testing.T) {
	p := serveProgram(t, "", []string{"--threads", "1", "testdata/places/server.php"})
	if p.get("/headers-left") == "not in this PHP" {
		t.Skip("PHP before 8.4 has no http_get_last_response_headers()")
	}
	for i, got := range p.together("/headers/a", "/headers/b", "/headers/c") {
		if want := "X-Who: " + string("abc"[i]); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
	if got := p.get("/headers-left"); got != "NULL" {
		t.Errorf("a later request read %s", got)
	}
}

// What PHP remembers of the file it looked at last ends with the request, as
// under PHP-FPM: a thread sees that a file has gone.
func TestALaterRequestSeesThatAFileHasGone(t *testing.T) {
	eachMode(t, func(t *testing.T, p *program, flag string) {
		if err := os.WriteFile(flag, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		if got := p.get("/file"); got != "true" {
			t.Fatalf("is_file() of a file: %s", got)
		}
		if err := os.Remove(flag); err != nil {
			t.Fatal(err)
		}
		if got := p.get("/file"); got != "false" {
			t.Errorf("is_file() after the file was removed: %s", got)
		}
	})
}

// A seed of mt_srand() is for its request: it has the numbers of that seed
// whatever runs meanwhile, and no other request's are the same ones each time.
func TestASeedIsTheRequestsOwn(t *testing.T) {
	eachMode(t, func(t *testing.T, p *program, _ string) {
		first := p.together("/seed/7", "/seed/7", "/seed/8")
		if first[0] != first[1] || first[0] == first[2] || !regexp.MustCompile(`^\d+ \d+ \d+$`).MatchString(first[0]) {
			t.Errorf("seeds 7, 7 and 8 gave %q", first)
		}
		p.get("/seed/7")
		one := p.get("/random")
		p.get("/seed/7")
		if two := p.get("/random"); one == two {
			t.Errorf("two requests without a seed both got %s: another request's seed is theirs", one)
		}
	})
}

// mbstring has one search for the thread: a request whose search another one
// took over is refused, and never told of the other's text.
func TestASearchOfAnotherRequestIsRefused(t *testing.T) {
	eachMode(t, func(t *testing.T, p *program, _ string) {
		whole := 0
		for i, got := range p.together("/search/a", "/search/b", "/search/c") {
			who := string("abc"[i])
			if got == who+"-1 "+who+"-2" {
				whole++
			} else if got != "refused" {
				t.Errorf("/search/%s: %q", who, got)
			}
		}
		if whole == 0 {
			t.Error("no request found its own text")
		}
	})
}

// An error handler that a request sets around a call has that request's
// errors alone, also where the call waits, and what the app set is in force
// for the others and again after it. One that waits is lost for nobody, and
// what a request leaves set stays, as a bootstrap file sets it. How many a
// request has set makes no difference.
func TestAnErrorHandlerIsTheRequestsOwn(t *testing.T) {
	eachMode(t, func(t *testing.T, p *program, _ string) {
		for i, got := range p.together("/handler/a", "/handler/b", "/handler/c") {
			if want := strings.ReplaceAll("?:?1 ?:?2 ?:?3", "?", string("abc"[i])); got != want {
				t.Errorf("caught %q, want %q", got, want)
			}
		}
		if got := p.get("/app"); got != "app a, app b, app c" {
			t.Errorf("the app's handler had %q", got)
		}
		depths := []int{7, 8, 9, 40}
		for i, got := range p.together("/nested/a/7", "/nested/b/8", "/nested/c/9", "/nested/d/40") {
			var want []string
			for n := depths[i]; n > 0; n-- {
				want = append(want, fmt.Sprintf("%c%d:%[1]c%[2]d", 'a'+i, n))
			}
			if got != strings.Join(want, " ") {
				t.Errorf("%d nested handlers caught %q", depths[i], got)
			}
		}
		if got := p.get("/app"); got != "app a, app b, app c, app d" {
			t.Errorf("the app's handler had %q beside nested ones", got)
		}
		p.together("/slow-error", "/silent", "/slow-error")
		p.get("/error")
		if got := p.get("/app"); got != "after, plain, slow 1, slow 1" {
			t.Errorf("the app's handler had %q after one that waited", got)
		}
		p.get("/sets")
		p.get("/error")
		if got := p.get("/app"); got != "new plain" {
			t.Errorf("a handler that a request left set: %q", got)
		}
	})
}
