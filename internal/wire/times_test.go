package wire

import (
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// A number of seconds that no time.Duration holds is how PHP code says
// "never" (PHP_INT_MAX, INF). It is thirty years on every CPU, where the
// float's own conversion is the most negative duration on amd64.
func TestSecondsThatNoDurationHolds(t *testing.T) {
	const longest = 1e9 * time.Second
	for _, c := range []struct {
		seconds float64
		want    time.Duration
	}{
		{0, 0},
		{0.25, 250 * time.Millisecond},
		{5, 5 * time.Second},
		{-1, -time.Second},
		{86400, 24 * time.Hour},
		{1e9 - 1, longest - time.Second},
		{1e9, longest},
		{9.2e9, longest},
		{1e10, longest},
		{math.MaxInt64, longest},
		{math.MaxFloat64, longest},
		{math.Inf(1), longest},
		{-1e10, -longest},
		{math.Inf(-1), -longest},
		{math.NaN(), 0},
	} {
		if got := Seconds(c.seconds); got != c.want {
			t.Errorf("Seconds(%v) = %v, want %v", c.seconds, got, c.want)
		}
	}
	// A cache adds the two times of an answer, each of which may be the longest.
	if sum := Seconds(math.Inf(1)) + Seconds(math.Inf(1)); sum != 2*longest {
		t.Errorf("two of the longest add up to %v", sum)
	}
}

// A time that nanoseconds since 1970 do not count to is told as none: no
// number stands for it, and Time.UnixNano gives one all the same.
func TestUnixNanoOnlyWhereNanosecondsCount(t *testing.T) {
	now := time.Now()
	for _, c := range []struct {
		name string
		at   time.Time
		told bool
	}{
		{"now", now, true},
		{"thirty years from now", now.Add(Seconds(math.Inf(1))), true},
		{"the last whole day", time.Date(2262, 4, 10, 0, 0, 0, 0, time.UTC), true},
		{"the day the count ends", time.Date(2262, 4, 12, 0, 0, 0, 0, time.UTC), false},
		{"292 years from now, the longest a gRPC client asks for", now.Add(math.MaxInt64), false},
		{"the year 2600, which wraps to 2015", time.Date(2600, 1, 1, 0, 0, 0, 0, time.UTC), false},
		{"the year 9999", time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC), false},
		{"the first whole day", time.Date(1677, 9, 22, 0, 0, 0, 0, time.UTC), true},
		{"the zero time", time.Time{}, false},
	} {
		ns, told := UnixNano(c.at)
		switch {
		case told != c.told:
			t.Errorf("%s: told %v, want %v", c.name, told, c.told)
		case told && ns != c.at.UnixNano():
			t.Errorf("%s: %d, want %d", c.name, ns, c.at.UnixNano())
		case !told && ns != 0:
			t.Errorf("%s: %d for a time that is not told", c.name, ns)
		}
	}
}

// Seconds is the one place where a number of seconds becomes a duration:
// the conversion written by hand is right until the number is too large,
// and then wrong in a way of its own on each CPU.
func TestSecondsAreConvertedInOnePlace(t *testing.T) {
	byHand := regexp.MustCompile(`\*\s*float64\(time\.Second\)`)
	root := filepath.Join("..", "..")
	here := filepath.Join(root, "internal", "wire", "times.go")
	// Not the server's own code: apps, tools and the tests.
	others := map[string]bool{"examples": true, "test": true, "scripts": true, "rust": true, "third_party": true}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if name := d.Name(); others[name] || name != ".." && strings.HasPrefix(name, ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") || path == here {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for i, line := range strings.Split(string(src), "\n") {
			if byHand.MatchString(line) {
				t.Errorf("%s:%d converts seconds by hand: use wire.Seconds()", path, i+1)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
