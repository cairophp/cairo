package wire

import (
	"bytes"
	"encoding/binary"
	"math/rand"
	"reflect"
	"strings"
	"sync"
	"testing"
)

type row struct {
	ID    int64    `json:"id"`
	Name  string   `json:"name"`
	Price float64  `json:"price"`
	Small float32  `json:"small"`
	Paid  bool     `json:"paid"`
	Tags  []string `json:"tags"`
	Next  *row     `json:"next"`
	By    map[string]row
}

type rowBase struct {
	N    int8   `json:"n"`
	Blob []byte `json:"blob"`
	Any  any    `json:"any"`
}

type named string

type rowOfAll struct {
	rowBase
	In    row       `json:"in"`
	Rows  []row     `json:"rows"`
	Ptrs  []*row    `json:"ptrs"`
	Pairs [][2]int  `json:"pairs"`
	Up    upper     `json:"up"`
	Ups   []*upper  `json:"ups"`
	Named []named   `json:"named"`
	None  struct{}  `json:"none"`
	Empty []bool    `json:"empty"`
	Two   **int     `json:"two"`
	Raw   Raw       `json:"raw"`
	Some  []omitted `json:"some"`
}

type omitted struct {
	A int `json:"a"`
	B int `json:"b,omitempty"`
}

type digits struct {
	One  int `json:"1"`
	Word int `json:"word"`
}

// withRecords has fn run as in a binary whose C side has taken the names.
func withRecords(t testing.TB, fn func()) {
	t.Helper()
	TakeRecords()
	defer taken.Store(false)
	fn()
}

// asMaps writes the value in b again with each record as the map that it
// stands for, which is what the decoder in C makes of it.
func asMaps(t *testing.T, r *reader, out []byte, keys [][]string) []byte {
	t.Helper()
	must := func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	start := r.i
	tag, err := r.tag()
	must(err)
	switch tag {
	case TagRecord:
		number := int(binary.LittleEndian.Uint16(r.b[r.i:]))
		r.i += 2
		out = AppendMap(out, len(keys[number]))
		for _, key := range keys[number] {
			out = asMaps(t, r, AppendKey(out, key), keys)
		}
		return out
	case TagList, TagMap:
		n, err := r.u32()
		must(err)
		out = append(out, r.b[start:r.i]...)
		for range n {
			if tag == TagMap {
				key, err := r.bytes()
				must(err)
				out = AppendKey(out, string(key))
			}
			out = asMaps(t, r, out, keys)
		}
		return out
	}
	r.i = start
	must(r.skip(0))
	return append(out, r.b[start:r.i]...)
}

// alike fails unless v is written with records as Marshal writes it, but
// for its structs being records, and returns what was written.
func alike[T any](t *testing.T, v T) []byte {
	t.Helper()
	want, wantErr := Marshal(v)
	e := EncoderOf[T]()
	var got []byte
	withRecords(t, func() {
		var err error
		got, err = e.Append(nil, &v)
		if (err == nil) != (wantErr == nil) || err != nil && err.Error() != wantErr.Error() {
			t.Errorf("%T: %v, and Marshal: %v", v, err, wantErr)
		}
	})
	if wantErr != nil {
		return nil
	}
	r := reader{b: got}
	if maps := asMaps(t, &r, nil, records); r.i != len(got) || !bytes.Equal(maps, want) {
		t.Errorf("%T: with records % x, which is % x, and Marshal wrote % x", v, got, maps, want)
	}
	return got
}

func TestRecordsAreTheMapsThatMarshalWrites(t *testing.T) {
	one := 1
	ptr := &one
	r := row{ID: 7, Name: "a", Price: 1.5, Small: 0.1, Paid: true, Tags: []string{"x", ""}, Next: &row{Name: "b"}, By: map[string]row{"k": {ID: 1}}}
	all := rowOfAll{rowBase: rowBase{N: -1, Blob: []byte{0, 255}, Any: r}, In: r, Rows: []row{r, {}}, Ptrs: []*row{&r, nil},
		Pairs: [][2]int{{1, 2}}, Up: upper{"u"}, Ups: []*upper{{"v"}, nil}, Named: []named{"n"}, Two: &ptr,
		Raw: AppendInt(nil, 5), Some: []omitted{{1, 0}, {1, 2}}}
	alike(t, r)
	alike(t, &r)
	alike(t, []row{r, r})
	alike(t, []*row{&r, nil})
	alike(t, [][]row{{r}, nil, {}})
	alike(t, all)
	alike(t, rowOfAll{})
	alike(t, []rowOfAll{all, {}})
	alike(t, (*row)(nil))
	alike(t, []row(nil))
	alike(t, map[string]row{"k": r})
	alike[any](t, r)
	alike(t, []int32{1, -1})
	alike(t, []float32{0.1})
	alike(t, struct{ C chan int }{})
	alike(t, []struct{ F func() }{{}})
	random := rand.New(rand.NewSource(17))
	for range 100 {
		alike(t, randomOrder(random))
	}
	// A value that holds itself is refused as Marshal refuses it.
	loop := &row{}
	loop.Next = loop
	alike(t, loop)
	alike(t, *loop)
}

func TestWhichStructsAreRecords(t *testing.T) {
	isRecord := func(b []byte) bool { return len(b) > 0 && b[0] == TagRecord }
	for name, c := range map[string]struct {
		written []byte
		want    bool
	}{
		"a struct":                        {alike(t, row{}), true},
		"one with an embedded struct":     {alike(t, rowBase{}), true},
		"one with omitempty":              {alike(t, omitted{}), false},
		"one with a key that is a number": {alike(t, digits{}), false},
		"one that writes itself":          {alike(t, upper{}), false},
		"one behind an embedded pointer":  {alike(t, struct{ *rowBase }{&rowBase{}}), false},
		"one with no field":               {alike(t, struct{}{}), false},
		"one with a long key": {alike(t, reflect.New(reflect.StructOf([]reflect.StructField{
			{Name: "A" + strings.Repeat("a", MaxRecordKey), Type: reflect.TypeFor[int]()}})).Elem().Interface()), false},
	} {
		if got := isRecord(c.written); got != c.want {
			t.Errorf("%s: a record: %v, want %v", name, got, c.want)
		}
	}
	// 64 fields, and one more.
	for n, want := range map[int]int{MaxRecordFields: len(records) + 1, MaxRecordFields + 1: 0} {
		fields := make([]Field, n)
		for i := range fields {
			fields[i].Key = "k" + strings.Repeat("x", i)
		}
		outlining.Lock()
		if got := numberRecord(fields); got != want {
			t.Errorf("a struct of %d fields: record %d, want %d", n, got, want)
		}
		outlining.Unlock()
	}
}

// A type that comes once C has the names crosses as a map: C has no number
// for it.
func TestATypeThatComesLateIsAMap(t *testing.T) {
	type late struct{ A, B int }
	withRecords(t, func() {
		v := late{1, 2}
		got, err := EncoderOf[late]().Append(nil, &v)
		if want, _ := Marshal(v); err != nil || !bytes.Equal(got, want) {
			t.Errorf("% x (%v), want % x", got, err, want)
		}
	})
}

// Types whose plans and outlines are made by many goroutines at once, one
// that contains itself among them.
func TestPlansAreMadeOnceForAll(t *testing.T) {
	type leaf struct{ N int }
	type tree struct {
		Leaf leaf
		Kids []tree
		Up   *tree
		By   map[string]*tree
	}
	v := tree{Leaf: leaf{1}, Kids: []tree{{Leaf: leaf{2}}}, Up: &tree{}, By: map[string]*tree{"k": {Leaf: leaf{3}}}}
	want := mustMarshal(t, v)
	var all sync.WaitGroup
	for range 32 {
		all.Go(func() {
			var got tree
			if err := DecoderOf[tree]().Unmarshal(want, &got); err != nil {
				t.Error(err)
			}
			if b, err := EncoderOf[tree]().Append(nil, &got); err != nil || !bytes.Equal(b, want) {
				t.Errorf("% x (%v), want % x", b, err, want)
			}
		})
	}
	all.Wait()
}

// A list of rows as a map each, as records, and by Marshal.
func BenchmarkRows(b *testing.B) {
	type line struct {
		ID    int64   `json:"id"`
		Name  string  `json:"name"`
		Price float64 `json:"price"`
		Paid  bool    `json:"paid"`
	}
	rows := make([]line, 50)
	for i := range rows {
		rows[i] = line{int64(i), "a name", 1.5, true}
	}
	e := EncoderOf[[]line]()
	out := make([]byte, 0, 1<<14)
	run := func(name string, write func() ([]byte, error)) {
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for range b.N {
				if _, err := write(); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
	run("marshal", func() ([]byte, error) { return AppendMarshal(out, rows) })
	run("maps", func() ([]byte, error) { return e.Append(out, &rows) })
	withRecords(b, func() { run("records", func() ([]byte, error) { return e.Append(out, &rows) }) })
}
