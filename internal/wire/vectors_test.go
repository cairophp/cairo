package wire

import (
	"bufio"
	"bytes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
)

// vector is a line of testdata/vectors.txt: a value in wire's form and, when
// it must decode, what it is.
type vector struct {
	name  string
	bytes []byte
	json  string // empty for a malformed value
}

func vectors(t *testing.T) []vector {
	t.Helper()
	f, err := os.Open("testdata/vectors.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var out []vector
	lines := bufio.NewScanner(f)
	for n := 1; lines.Scan(); n++ {
		line := lines.Text()
		if n == 1 && line != fmt.Sprintf("# Cairo wire format, version %d.", Version) {
			t.Fatalf("the vectors are not those of version %d: %q", Version, line)
		}
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Split(line, "\t")
		if len(fields) < 2 || len(fields) > 3 {
			t.Fatalf("line %d has %d fields", n, len(fields))
		}
		v := vector{name: fields[0]}
		if fields[1] != "-" {
			if v.bytes, err = hex.DecodeString(fields[1]); err != nil {
				t.Fatalf("line %d: %v", n, err)
			}
		}
		if len(fields) == 3 {
			v.json = fields[2]
		}
		out = append(out, v)
	}
	if len(out) == 0 {
		t.Fatal("no vectors")
	}
	return out
}

// fromJSON is the value that a vector's JSON stands for: a number with a
// fraction or an exponent is a float, any other an integer.
func fromJSON(t *testing.T, text string) any {
	t.Helper()
	d := json.NewDecoder(strings.NewReader(text))
	d.UseNumber()
	var v any
	if err := d.Decode(&v); err != nil {
		t.Fatalf("%s: %v", text, err)
	}
	return numbers(t, v)
}

func numbers(t *testing.T, v any) any {
	switch v := v.(type) {
	case json.Number:
		if strings.ContainsAny(v.String(), ".eE") {
			f, err := v.Float64()
			if err != nil {
				t.Fatal(err)
			}
			return f
		}
		i, err := v.Int64()
		if err != nil {
			t.Fatal(err)
		}
		return i
	case []any:
		for i := range v {
			v[i] = numbers(t, v[i])
		}
	case map[string]any:
		for k := range v {
			v[k] = numbers(t, v[k])
		}
	}
	return v
}

// The format is what testdata/vectors.txt says, for this package and for
// any other code that reads or writes it.
func TestVectors(t *testing.T) {
	for _, v := range vectors(t) {
		var got any
		err := Unmarshal(v.bytes, &got)
		if v.json == "" {
			if err == nil {
				t.Errorf("%s: decoded as %#v", v.name, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", v.name, err)
			continue
		}
		want := fromJSON(t, v.json)
		if strings.Contains(v.name, "json text") {
			want, got = normal(want), normal(got) // JSON text has one kind of number
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %#v, want %#v", v.name, got, want)
			continue
		}
		if strings.HasPrefix(v.name, "decode only") {
			continue
		}
		for how, b := range map[string][]byte{"Encode": Encode(want), "Marshal": mustMarshal(t, want)} {
			if !bytes.Equal(b, v.bytes) {
				t.Errorf("%s: %s wrote %x", v.name, how, b)
			}
		}
	}
}

func mustMarshal(t *testing.T, v any) []byte {
	t.Helper()
	b, err := Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
