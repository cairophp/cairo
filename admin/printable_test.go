package admin

import (
	"bytes"
	"testing"
)

func TestPrintableWritesWhatATerminalActsOnAsText(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"plain line\n", "plain line\n"},
		{"tab\tok\n", "tab\tok\n"},
		{"\x1b]52;c;aGk=\x07title\n", `\x1b]52;c;aGk=\x07title` + "\n"},
		{"over\rwrite", `over\x0dwrite`},
		{"\u009b2J", `\u009b2J`},
		{"bad \xff byte", `bad \xff byte`},
		{"café ok", "café ok"},
	} {
		var out bytes.Buffer
		if _, err := Printable(&out).Write([]byte(c.in)); err != nil || out.String() != c.want {
			t.Errorf("%q: got %q, %v; want %q", c.in, out.String(), err, c.want)
		}
	}
}

// A character split between two writes is written whole.
func TestPrintableKeepsACharacterAcrossWrites(t *testing.T) {
	var out bytes.Buffer
	w := Printable(&out)
	euro := []byte("€")
	for _, part := range [][]byte{[]byte("a"), euro[:1], euro[1:2], append(euro[2:], 'b')} {
		if n, err := w.Write(part); err != nil || n != len(part) {
			t.Fatalf("write %q: %d, %v", part, n, err)
		}
	}
	if out.String() != "a€b" {
		t.Errorf("got %q, want %q", out.String(), "a€b")
	}
}
