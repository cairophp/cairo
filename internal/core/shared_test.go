package core

import (
	"fmt"
	"math"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/cairophp/cairo/internal/wire"
)

// The room that shared values take is counted exactly, whatever threads do
// to one map at once: once the map is empty again, all of it is back.
func TestSharedRoomIsGivenBack(t *testing.T) {
	before := sharedUsed.Load()
	m := new(sharedMap)
	var wg sync.WaitGroup
	for w := 0; w < 8; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 2000; i++ {
				key := fmt.Sprint("k", i%17)
				value := wire.Raw(fmt.Sprint("value ", w, i%5))
				step := []int{mapStore, mapLoadOrStore, mapCompareAndSwap, mapDelete, mapCompareAndDelete, mapAll, mapCount}[i%7]
				if i%70 == 6 {
					step = mapClear
				}
				if _, status := m.do(nil, step, key, value, []byte("another value, longer")); status != mapDone {
					t.Errorf("step %d: status %d", step, status)
				}
			}
		}()
	}
	wg.Wait()
	entries, room := 0, 0
	m.entries.Range(func(key, value any) bool {
		entries++
		room += entrySize(key.(string), value.(string))
		return true
	})
	if got := m.count.Load(); got != int64(entries) {
		t.Errorf("the map counts %d entries and has %d", got, entries)
	}
	if got := sharedUsed.Load() - before; got != int64(room) {
		t.Errorf("%d bytes are counted for entries of %d", got, room)
	}
	m.clear()
	if out, _ := m.do(nil, mapAll, "", nil, nil); string(out) != string(wire.AppendList(nil, 0)) {
		t.Errorf("all of an empty map: %q", out)
	}
	if got := sharedUsed.Load() - before; got != 0 || m.count.Load() != 0 {
		t.Errorf("an empty map counts %d bytes and %d entries", got, m.count.Load())
	}
}

// A value has its limit and so have all of them together, and a call that
// was refused took nothing.
func TestSharedValuesAreBounded(t *testing.T) {
	before := sharedUsed.Load()
	m := new(sharedMap)
	entry, inAll := int(sharedEntry.Load()), int(sharedInAll.Load())
	big := make([]byte, entry)
	for _, step := range []int{mapStore, mapLoadOrStore} {
		if _, status := m.do(nil, step, "k", big, nil); status != mapTooLarge {
			t.Errorf("step %d of a value past the limit: status %d", step, status)
		}
	}
	if _, status := m.do(nil, mapCompareAndSwap, "k", []byte("old"), big); status != mapTooLarge {
		t.Errorf("a swap to a value past the limit: status %d", status)
	}
	fits := make([]byte, entry-entryOverhead-len("k00"))
	stored := 0
	for ; stored < 100; stored++ {
		if _, status := m.do(nil, mapStore, fmt.Sprintf("k%02d", stored), fits, nil); status != mapDone {
			if status != mapNoRoomFor {
				t.Errorf("past the room for all values: status %d", status)
			}
			break
		}
	}
	if want := (inAll - int(before)) / entry; stored != want {
		t.Errorf("%d values of the largest size were stored, want %d", stored, want)
	}
	if got := sharedUsed.Load(); got > int64(inAll) {
		t.Errorf("%d bytes are counted, past the limit", got)
	}
	m.clear()
	if got := sharedUsed.Load(); got != before {
		t.Errorf("%d bytes are counted after the map was cleared, %d before it", got, before)
	}
}

// A map at the limit still replaces a value by one that takes no more, a
// key that is there is found with no room for another, and what is refused
// or replaced is counted exactly.
func TestSharedMapReplacesAtTheLimit(t *testing.T) {
	limit := sharedInAll.Load()
	before := sharedUsed.Load()
	t.Cleanup(func() { sharedInAll.Store(limit) })
	value := make([]byte, 1000)
	size := int64(entrySize("k", string(value)))
	sharedInAll.Store(before + size + 10)
	m := new(sharedMap)
	other := append(make([]byte, 999), 1)
	for _, c := range []struct {
		what       string
		step       int
		a, b       []byte
		status     int
		afterwards int64
	}{
		{"the first value", mapStore, value, nil, mapDone, size},
		{"one as long", mapStore, other, nil, mapDone, size},
		{"one that is there", mapLoadOrStore, value, nil, mapDone, size},
		{"a swap for one as long", mapCompareAndSwap, other, value, mapDone, size},
		{"a swap for another than is there", mapCompareAndSwap, other, value[:5], mapDone, size},
		{"one that is longer and fits", mapStore, make([]byte, 1010), nil, mapDone, size + 10},
		{"one that is too long", mapStore, make([]byte, 1011), nil, mapNoRoomFor, size + 10},
		{"a swap for one that is too long", mapCompareAndSwap, make([]byte, 1010), make([]byte, 1011), mapNoRoomFor, size + 10},
		{"a shorter one", mapStore, value[:10], nil, mapDone, size - 990},
	} {
		if _, status := m.do(nil, c.step, "k", c.a, c.b); status != c.status {
			t.Errorf("%s: status %d, want %d", c.what, status, c.status)
		}
		if used := sharedUsed.Load() - before; used != c.afterwards {
			t.Errorf("%s: %d bytes are counted, want %d", c.what, used, c.afterwards)
		}
	}
	m.clear()
	if used := sharedUsed.Load() - before; used != 0 || m.count.Load() != 0 {
		t.Errorf("an empty map counts %d bytes and %d entries", used, m.count.Load())
	}
}

// A value that fits is never refused because another thread asks for room
// that there is not.
func TestSharedRoomIsNotTakenByWhatIsRefused(t *testing.T) {
	limit := sharedInAll.Load()
	t.Cleanup(func() { sharedInAll.Store(limit) })
	sharedInAll.Store(sharedUsed.Load() + 1000)
	stop, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		for {
			select {
			case <-stop:
				return
			default:
				if sharedTake(1001) {
					t.Error("room past the limit was given")
					return
				}
			}
		}
	}()
	refused := 0
	for i := 0; i < 1000000; i++ {
		if !sharedTake(1) {
			refused++
			continue
		}
		sharedTake(-1)
	}
	close(stop)
	<-stopped
	if refused != 0 {
		t.Errorf("1 byte of 1000 free was refused %d times", refused)
	}
}

// A name is one object however many threads ask for it at once, a kind has
// its number of names, and a number that PHP made up is no object.
func TestSharedNames(t *testing.T) {
	var table sharedTable[atomic.Int64]
	var made atomic.Int64
	ids := make([]int, 64)
	var wg sync.WaitGroup
	for i := range ids {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ids[i], _ = table.named(fmt.Sprint("name", i%4), func() *atomic.Int64 { made.Add(1); return new(atomic.Int64) })
		}()
	}
	wg.Wait()
	if made.Load() != 4 {
		t.Errorf("4 names made %d objects", made.Load())
	}
	for i, id := range ids {
		if id != ids[i%4] {
			t.Errorf("name%d is %d for one caller and %d for another", i%4, id, ids[i%4])
		}
	}
	for _, name := range []string{"", string(make([]byte, sharedName+1))} {
		if _, limit := table.named(name, nil); limit != limitNameSize {
			t.Errorf("a name of %d bytes: limit %q", len(name), limit)
		}
	}
	for i := 4; i < int(sharedNames.Load()); i++ {
		if _, limit := table.named(fmt.Sprint("more", i), func() *atomic.Int64 { return new(atomic.Int64) }); limit != "" {
			t.Fatalf("name %d: limit %q", i, limit)
		}
	}
	if _, limit := table.named("one too many", nil); limit != limitNames {
		t.Errorf("past the last name: limit %q", limit)
	}
	if id, limit := table.named("name1", nil); limit != "" || id != ids[1] {
		t.Errorf("a name that is there, with the table full: %d, limit %q", id, limit)
	}
	for _, id := range []int{-1, int(sharedNames.Load()), 1 << 40} {
		if _, err := table.at(id); err == nil {
			t.Errorf("number %d is an object", id)
		}
	}
}

// A step with no key, or without the values it takes, is no step, and
// neither is a number that names none: PHP code can call with anything.
func TestSharedMapRefusesHalfACall(t *testing.T) {
	m := new(sharedMap)
	for name, call := range map[string]struct {
		what int
		key  string
		a, b []byte
	}{
		"no key":              {mapLoad, "", nil, nil},
		"store, no value":     {mapStore, "k", nil, nil},
		"swap, one value":     {mapCompareAndSwap, "k", []byte("a"), nil},
		"delete if, no value": {mapCompareAndDelete, "k", nil, nil},
		"no such step":        {mapCount + 1, "k", nil, nil},
		"a negative step":     {-1, "k", nil, nil},
	} {
		if _, status := m.do(nil, call.what, call.key, call.a, call.b); status != mapUnknown {
			t.Errorf("%s: status %d", name, status)
		}
	}
	if m.count.Load() != 0 {
		t.Errorf("%d entries after calls that were refused", m.count.Load())
	}
}

// An atomic does its steps, and a number or a step that names none is refused.
func TestSharedAtomicSteps(t *testing.T) {
	id, limit := atomics.named("TestSharedAtomicSteps", func() *sharedAtomic { n := new(sharedAtomic); n.bits.Store(5); return n })
	if limit != "" {
		t.Fatal(limit)
	}
	for _, step := range []struct {
		what, a, b, want int64
	}{
		{atomicLoad, 0, 0, 5}, {atomicAdd, 3, 0, 8}, {atomicSwap, 2, 0, 8}, {atomicCompareAndSwap, 2, 9, 1},
		{atomicCompareAndSwap, 2, 7, 0}, {atomicStore, 4, 0, 0}, {atomicLoad, 0, 0, 4},
	} {
		if got, ok := atomicStep(int(step.what), id, step.a, step.b); !ok || got != step.want {
			t.Errorf("step %d (%d, %d): %d, %v; want %d", step.what, step.a, step.b, got, ok, step.want)
		}
	}
	// What a caller takes for a float or a bool is refused, and so is a step that is none.
	for _, bad := range [][2]int{{atomicLoad, -1}, {atomicLoad, 1 << 30}, {atomicCompareAndSwap + 1, id}, {-1, id}, {atomicLoad | atomicFloat<<4, id}, {atomicStore | atomicBool<<4, id}} {
		if _, ok := atomicStep(bad[0], bad[1], 0, 0); ok {
			t.Errorf("step %d on %d was done", bad[0], bad[1])
		}
	}
}

// A float is added to by many goroutines at once with no addition lost,
// and a bool takes no addition.
func TestSharedAtomicKinds(t *testing.T) {
	bits := func(f float64) int64 { return int64(math.Float64bits(f)) }
	float, _ := atomics.named("TestSharedAtomicKinds.float", func() *sharedAtomic {
		n := &sharedAtomic{kind: atomicFloat}
		n.bits.Store(bits(0.5))
		return n
	})
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 1000; i++ {
				atomicStep(atomicAdd|atomicFloat<<4, float, bits(0.25), 0)
			}
		}()
	}
	wg.Wait()
	if got, ok := atomicStep(atomicLoad|atomicFloat<<4, float, 0, 0); !ok || got != bits(2000.5) {
		t.Errorf("0.5 and 8,000 times 0.25: %v, %v", math.Float64frombits(uint64(got)), ok)
	}
	if _, ok := atomicStep(atomicLoad, float, 0, 0); ok {
		t.Error("a float was read as an int")
	}
	flag, _ := atomics.named("TestSharedAtomicKinds.bool", func() *sharedAtomic { return &sharedAtomic{kind: atomicBool} })
	if _, ok := atomicStep(atomicAdd|atomicBool<<4, flag, 1, 0); ok {
		t.Error("a bool was added to")
	}
	if got, ok := atomicStep(atomicSwap|atomicBool<<4, flag, 1, 0); !ok || got != 0 {
		t.Errorf("a swap of a bool that was false: %d, %v", got, ok)
	}
}

// The limits are the first caller's: every thread runs server.php, and a
// reload that names others must not change them under a running server.
func TestSharedLimitsAreSetOnce(t *testing.T) {
	names, entry, inAll := sharedNames.Load(), sharedEntry.Load(), sharedInAll.Load()
	t.Cleanup(func() {
		sharedNames.Store(names)
		sharedEntry.Store(entry)
		sharedInAll.Store(inAll)
		sharedSet.Store(false)
	})
	for _, bad := range [][3]int64{{-1, 0, 0}, {mostNames + 1, 0, 0}, {0, leastEntry - 1, 0}, {0, mostEntry + 1, 0}, {0, 0, leastInAll - 1}} {
		if err := setSharedLimits(bad[0], bad[1], bad[2]); err == nil {
			t.Errorf("limits %v were taken", bad)
		}
	}
	if sharedSet.Load() {
		t.Fatal("limits that were refused count as set")
	}
	if err := setSharedLimits(2048, 0, 128<<20); err != nil {
		t.Fatal(err)
	}
	if err := setSharedLimits(16, 4096, 1<<20); err != nil {
		t.Fatal(err)
	}
	if got := [3]int64{sharedNames.Load(), sharedEntry.Load(), sharedInAll.Load()}; got != [3]int64{2048, entry, 128 << 20} {
		t.Errorf("the limits are %v", got)
	}
}
