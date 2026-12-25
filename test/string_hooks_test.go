package test

import (
	"net/http"
	"reflect"
	"slices"
	"testing"
)

// PHP's is_uploaded_file() and move_uploaded_file() take what PHP converts
// to a string where they take a string: an object that has __toString(),
// which is how Symfony's and Laravel's UploadedFile::move() names the place
// to move to. An upload that Cairo read is the request's upload either way,
// a file that is no upload is none, and PHP reads each object once a call.
func TestAnUploadNamedByAnObjectIsTheRequestsUpload(t *testing.T) {
	type answer struct {
		Is, Other, Moved bool
		Content          any
		Read             []int
	}
	cases := []struct {
		query string
		read  []int
	}{
		{"from=string&to=string", []int{0, 0}},
		{"from=object&to=string", []int{2, 0}},
		{"from=string&to=object", []int{0, 1}},
		{"from=object&to=object", []int{2, 1}},
	}
	for _, mode := range []string{"fiber", "isolated", "classic"} {
		t.Run(mode, func(t *testing.T) {
			s := serveOnOneThread(t, "testdata/string-hooks/server.php", "CAIRO_CONCURRENCY="+mode)
			for _, c := range cases {
				status, body := upload(t, "http://"+s.addr+"/upload?"+c.query, 8)
				if status != http.StatusOK {
					t.Fatalf("%s: status %d: %s", c.query, status, body)
				}
				var got answer
				decode(t, body, &got)
				if want := (answer{Is: true, Moved: true, Content: "xxxxxxxx", Read: c.read}); !reflect.DeepEqual(got, want) {
					t.Errorf("%s: %+v, want %+v", c.query, got, want)
				}
			}
		})
	}
}

// What PHP's two functions refuse of a call about an upload is PHP's to
// refuse, with its own error, and the upload is still the request's: an
// argument too many, a NUL byte in the place to move to, and an object from
// a file that declares strict types. What PHP says as it converts an
// argument (a null) is said once.
func TestACallAboutAnUploadThatPHPRefuses(t *testing.T) {
	cases := []struct {
		how    string
		result any
		heard  []string
	}{
		{"too-many", "ArgumentCountError: is_uploaded_file() expects exactly 1 argument, 2 given", nil},
		{"nul", "ValueError: move_uploaded_file(): Argument #2 ($to) must not contain any null bytes", nil},
		{"null", false, []string{"is_uploaded_file(): Passing null to parameter #1 ($filename) of type string is deprecated"}},
		{"strict", "TypeError: move_uploaded_file(): Argument #2 ($to) must be of type string, Text given", nil},
	}
	for _, mode := range []string{"fiber", "isolated", "classic"} {
		t.Run(mode, func(t *testing.T) {
			s := serveOnOneThread(t, "testdata/string-hooks/server.php", "CAIRO_CONCURRENCY="+mode)
			for _, c := range cases {
				status, body := upload(t, "http://"+s.addr+"/upload/refused?how="+c.how, 8)
				if status != http.StatusOK {
					t.Fatalf("%s: status %d: %s", c.how, status, body)
				}
				var got struct {
					Result any
					Heard  []string
					Left   bool
				}
				decode(t, body, &got)
				if got.Result != c.result || !slices.Equal(got.Heard, c.heard) || !got.Left {
					t.Errorf("%s: %+v, want %v, PHP saying %q, and the upload left", c.how, got, c.result, c.heard)
				}
			}
		})
	}
}

// A lookup of a name that PHP converts to a string lets its thread go on, as
// one of a string does: gethostbyname() and gethostbynamel() in a task,
// whose starter goes on before the task has its answer. PHP reads the object
// once a call.
func TestALookupOfAConvertedNameSuspendsItsFiber(t *testing.T) {
	s := serveOnOneThread(t, "testdata/string-hooks/server.php")
	for _, c := range []struct {
		as   string
		read int
	}{{"string", 0}, {"object", 2}} {
		body, err := s.fetch("/lookup?as=" + c.as)
		if err != nil {
			t.Fatal(err)
		}
		var got struct {
			Order   []string
			Address string
			Listed  bool
			Read    int
		}
		decode(t, body, &got)
		if !slices.Equal(got.Order, []string{"begun", "went on", "found"}) {
			t.Errorf("%s: the task and its starter ran as %q: the lookup held the thread", c.as, got.Order)
		}
		if got.Address != "127.0.0.1" || !got.Listed || got.Read != c.read {
			t.Errorf("%s: %+v, want 127.0.0.1, listed, and the name read %d times", c.as, got, c.read)
		}
	}
}

// What PHP's lookups refuse is PHP's to refuse inside a fiber too, with its
// own error or warning: an argument too many, a NUL byte in the name, a name
// longer than a host's can be, and an object from a file that declares
// strict types.
func TestALookupThatPHPRefuses(t *testing.T) {
	s := serveOnOneThread(t, "testdata/string-hooks/server.php")
	for _, c := range []struct {
		how    string
		result any
		heard  []string
	}{
		{"too-many", "ArgumentCountError: gethostbyname() expects exactly 1 argument, 2 given", nil},
		{"nul", "ValueError: gethostbyname(): Argument #1 ($hostname) must not contain any null bytes", nil},
		{"long", "the name", []string{"gethostbyname(): Host name cannot be longer than 255 characters"}},
		{"long-list", false, []string{"gethostbynamel(): Host name cannot be longer than 255 characters"}},
		{"strict", "TypeError: gethostbyname(): Argument #1 ($hostname) must be of type string, Text given", nil},
	} {
		body, err := s.fetch("/lookup/refused?how=" + c.how)
		if err != nil {
			t.Fatal(err)
		}
		var got struct {
			Result any
			Heard  []string
		}
		decode(t, body, &got)
		if got.Result != c.result || !slices.Equal(got.Heard, c.heard) {
			t.Errorf("%s: %v, PHP said %q; want %v and %q", c.how, got.Result, got.Heard, c.result, c.heard)
		}
	}
}

// Symfony's UploadedFile::move(), which Laravel's uploaded file has too,
// names the place to move to as an object: an upload that Cairo read is
// moved there.
func TestSymfonyMovesAnUpload(t *testing.T) {
	for _, mode := range []string{"fibers", "isolated"} {
		t.Run(mode, func(t *testing.T) {
			status, body := upload(t, startFrameworks(t, mode)+"/sf/move", 8)
			if status != http.StatusOK || body != `{"moved":"xxxxxxxx"}` {
				t.Fatalf("POST /sf/move: %d %s", status, body)
			}
		})
	}
}
