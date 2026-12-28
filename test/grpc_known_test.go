package test

import (
	"os"
	"os/exec"
	"testing"
)

// A method's request and reply may be a google.protobuf type, and is then
// what protojson has for it in PHP: a string for a StringValue or a
// Timestamp, an array for a Struct, also an empty one. The generated
// interface and client have the types of these values, in unary calls and in
// a stream, and Cairo\Grpc\Client takes and returns them without generated
// classes. Its .proto files and the server's may have one name.
func TestGRPCKnownTypes(t *testing.T) {
	gen := t.TempDir()
	if out, err := exec.Command(cairoBin, "gen", "--out", gen, "../codegen/testdata/known.proto").CombinedOutput(); err != nil {
		t.Fatalf("cairo gen: %v\n%s", err, out)
	}
	s := serveOnOneThread(t, "testdata/grpc-known/server.php", "CAIRO_GRPC="+freeAddr(), "CAIRO_GEN="+gen)
	for path, want := range map[string]string{
		"/generated": `{"store":[{"a":1.5,"in":{"x":null},"list":[]},[],["zero","one"]],` +
			`"name":["CAIRO",""],"later":"2026-12-28T10:01:30Z","ping":[],"names":["hi a","hi b"]}`,
		"/generic": `{"name":"CAIRO","eu":{"sku":"x-1"},"us":{"number":"7"}}`,
	} {
		got, err := s.fetch(path)
		if err != nil {
			t.Error(err)
		} else if got != want {
			t.Errorf("%s: got %s\nwant %s", path, got, want)
		}
	}
	if t.Failed() {
		_, _ = os.Stderr.WriteString(s.logs.String())
	}
}
