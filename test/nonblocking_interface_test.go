package test

import "testing"

// A listed extension's interfaces are left as they are: only its classes
// make objects, and what PHP calls for a class that implements an interface
// is in the place where a class has what makes its objects.
func TestAClassImplementsAnInterfaceOfAListedExtension(t *testing.T) {
	for path, want := range map[string]string{"/json": `"mine"`, "/session": "read a"} {
		t.Run(path[1:], func(t *testing.T) {
			s := serveOnOneThread(t, "testdata/nonblocking-interface/server.php")
			for range 2 {
				if body, err := s.fetch(path); err != nil || body != want {
					t.Fatalf("GET %s: %q, %v, want %q\n%s", path, body, err, want, s.logs.String())
				}
			}
		})
	}
}
