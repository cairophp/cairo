package wire

import (
	"math"
	"time"
)

// maxSeconds is the longest time a number of seconds is counted for: thirty
// years, as long as PHP's own contexts count (Context::LONGEST), and short
// enough to add a few such times together.
const maxSeconds = 1e9

// Seconds returns the duration of s seconds, which is how PHP names a time:
// a timeout of the declaration, of an operation's arguments. A float that
// no time.Duration holds converts as the CPU has it, to the most negative
// duration on amd64 and to the longest on arm64, so a time of thirty years
// or more (PHP_INT_MAX, INF) is thirty years here, whatever the CPU. A
// negative time stays negative, for a caller to whom that is no time at
// all, and what is no number is 0.
func Seconds(s float64) time.Duration {
	switch {
	case s >= maxSeconds:
		return maxSeconds * time.Second
	case s <= -maxSeconds:
		return -maxSeconds * time.Second
	case math.IsNaN(s):
		return 0
	}
	return time.Duration(s * float64(time.Second))
}

// UnixNano returns t in nanoseconds since 1970, and whether they tell it:
// they count to the year 2262, and Time.UnixNano is undefined past it. A
// gRPC client may ask for 292 years. A deadline that far away is none to
// whoever counts in nanoseconds, as a PHP thread's clock does.
func UnixNano(t time.Time) (int64, bool) {
	const most = math.MaxInt64 / int64(time.Second)
	if s := t.Unix(); s <= -most || s >= most {
		return 0, false
	}
	return t.UnixNano(), true
}
