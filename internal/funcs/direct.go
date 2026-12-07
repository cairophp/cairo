package funcs

import "strings"

// A function is also a PHP function of its own, which the adapter makes
// when the server starts: geo.distance is Native\Geo\distance(). What it
// needs for that is here, in no language's terms: the parameters, what
// PHP passes for each, and what comes back.

// Kind is what PHP passes for a parameter, or gets as a result.
type Kind uint8

const (
	Mixed  Kind = iota // any value that can cross
	Bool               // bool
	Int                // int
	Float              // float (an int is taken too)
	String             // string, of any bytes
	Array              // array, or an object that becomes one on the way
)

// Param is one parameter of a function's own PHP function. A call's
// arguments cross as the map that Call reads, each under its Name.
type Param struct {
	Name string // a PHP identifier
	Kind Kind
	// Null is whether null is passed on, as a parameter that is not passed
	// is: the function then finds its zero value.
	Null bool
	// Optional is whether a call may leave it out. Every parameter after
	// an optional one is optional.
	Optional bool
	// Doc is the type as PHP's tools read it (`array{lat: float, lng:
	// float}`, `list<string>`), for the stubs.
	Doc string
}

// MaxParams is the most parameters a function's own PHP function has. A
// function with more takes the one array.
const MaxParams = 32

// MaxSlots is the most parameters that cross as eight bytes each.
const MaxSlots = 8

// Scalars is a quick function called with numbers alone: each parameter
// as eight bytes in slots (an int as an int64, a float as a float64's
// bits, a bool as 0 or 1), the result the same way.
type Scalars func(slots []uint64) (uint64, *Failure)

// PHPName is the PHP function that the function registered as name is:
// under the namespace Native, each word before the last a part of the
// namespace in the form PSR-4 has for one (user_profile.get is
// Native\UserProfile\get), and the last word the function's name as it is.
func PHPName(name string) string {
	parts := strings.Split(name, ".")
	var b strings.Builder
	b.WriteString("Native")
	for _, part := range parts[:len(parts)-1] {
		b.WriteByte('\\')
		for _, word := range strings.Split(part, "_") {
			if word != "" {
				b.WriteString(strings.ToUpper(word[:1]) + word[1:])
			}
		}
	}
	return b.String() + `\` + parts[len(parts)-1]
}
