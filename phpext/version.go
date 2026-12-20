package phpext

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// A Version is a version as Composer reads one (1.2.3, v6.3.0, 6.4.0RC3,
// 2.0.0-beta.2): four numbers, a stability and its number, and whether it
// is the development version that comes before all of them (-dev).
type Version struct {
	nums    [4]int
	stab    int // dev, alpha, beta, RC, stable, patch: 0 to 5
	stabNum int
	dev     bool // 2.0.0-beta2-dev: just before 2.0.0-beta2
}

const (
	stabDev = iota
	stabAlpha
	stabBeta
	stabRC
	stabStable
	stabPatch
)

var versionRE = lazy(`(?i)^v?(\d{1,9})(?:\.(\d{1,9}))?(?:\.(\d{1,9}))?(?:\.(\d{1,9}))?` +
	`(?:[._-]?(stable|beta|b|rc|alpha|a|patch|pl|p)(?:[.-]?(\d{1,9}))?)?([.-]?dev)?$`)

// ParseVersion reads a version. A branch (dev-main) is no version.
func ParseVersion(s string) (Version, error) {
	m := versionRE.re().FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return Version{}, fmt.Errorf("%q is not a version", s)
	}
	var v Version
	for i := range 4 {
		if m[i+1] != "" {
			v.nums[i], _ = strconv.Atoi(m[i+1])
		}
	}
	v.stab = stabStable
	switch strings.ToLower(m[5]) {
	case "alpha", "a":
		v.stab = stabAlpha
	case "beta", "b":
		v.stab = stabBeta
	case "rc":
		v.stab = stabRC
	case "patch", "pl", "p":
		v.stab = stabPatch
	}
	if m[6] != "" {
		v.stabNum, _ = strconv.Atoi(m[6])
	}
	switch {
	case m[7] == "":
	case m[5] == "":
		v.stab = stabDev // 1.2.0-dev: before 1.2.0-alpha
	default:
		v.dev = true
	}
	return v, nil
}

// Stable says whether v is a release that Composer takes as stable: no
// alpha, beta, RC or -dev (a patch, 1.0.0-p1, is stable).
func (v Version) Stable() bool { return v.stab >= stabStable && !v.dev }

// Compare is -1, 0 or 1 as v is before, the same as or after w.
func (v Version) Compare(w Version) int {
	for i := range 4 {
		if c := cmpInt(v.nums[i], w.nums[i]); c != 0 {
			return c
		}
	}
	if c := cmpInt(v.stab, w.stab); c != 0 {
		return c
	}
	if c := cmpInt(v.stabNum, w.stabNum); c != 0 {
		return c
	}
	switch {
	case v.dev == w.dev:
		return 0
	case v.dev:
		return -1
	}
	return 1
}

func cmpInt(a, b int) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// lowest is the first version of v's numbers: Composer's v-dev, which a
// lower bound and an upper one without a stability of their own mean, so
// that <8.7 leaves out 8.7.0RC1 as well.
func (v Version) lowest() Version {
	return Version{nums: v.nums, stab: stabDev}
}

// from is the lower bound that v names: v-dev for a version with no
// stability of its own, and v itself for one that has it, so that
// ^1.2.3-beta2 leaves out 1.2.3-beta1.
func (v Version) from() Version {
	if v.stab == stabStable && !v.dev {
		return v.lowest()
	}
	return v
}

// A Constraint is a set of versions as Composer writes one: alternatives
// (| or ||) of conditions that all hold (separated by a comma or a space),
// each an operator and a version (>=8.2, <8.7, ^6.0, ~1.2, 8.1.*, *, or a
// range 1.0 - 2.0).
type Constraint struct {
	any [][]cond
}

type cond struct {
	op string // =, !=, <, <=, >, >=
	v  Version
}

var errConstraint = errors.New("is not a version constraint")

// ParseConstraint reads a constraint. What it does not know is an error,
// never a constraint that holds.
func ParseConstraint(s string) (Constraint, error) {
	var c Constraint
	for _, alt := range orRE.re().Split(strings.TrimSpace(s), -1) {
		conds, err := parseAll(alt)
		if err != nil {
			return Constraint{}, fmt.Errorf("%q %w", s, err)
		}
		c.any = append(c.any, conds)
	}
	return c, nil
}

var (
	// orRE separates alternatives: ^1.0 || ^2.0, and Composer's old ^1.0 | ^2.0.
	orRE = lazy(`\s*\|\|?\s*`)
	// hyphenRE is a range, 1.0 - 2.0.
	hyphenRE = lazy(`^(\S+) +- +(\S+)$`)
	// opSpaceRE is an operator with spaces after it (>= 8.2).
	opSpaceRE = lazy(`([<>=!^~]=?)\s+`)
	// andRE separates the conditions that all must hold: a comma or spaces.
	andRE = lazy(`\s*,\s*|\s+`)
)

func parseAll(s string) ([]cond, error) {
	if s == "" {
		return nil, errConstraint
	}
	if m := hyphenRE.re().FindStringSubmatch(s); m != nil {
		return parseRange(m[1], m[2])
	}
	// A comma, or spaces between two conditions, is an and; an operator
	// may have spaces after it (>= 8.2).
	s = opSpaceRE.re().ReplaceAllString(s, "$1")
	var all []cond
	for _, one := range andRE.re().Split(s, -1) {
		conds, err := parseOne(one)
		if err != nil {
			return nil, err
		}
		all = append(all, conds...)
	}
	return all, nil
}

func parseRange(from, to string) ([]cond, error) {
	lo, err := ParseVersion(from)
	if err != nil {
		return nil, errConstraint
	}
	hi, parts, err := parsePartial(to)
	if err != nil {
		return nil, errConstraint
	}
	low := cond{">=", lo.from()}
	if parts < 4 && hi.stab == stabStable && !hi.dev {
		// 1.0 - 2.0 takes every 2.0.x.
		return []cond{low, {"<", bump(hi, parts-1).lowest()}}, nil
	}
	return []cond{low, {"<=", hi}}, nil
}

var opRE = lazy(`^(<=|>=|<|>|==|=|!=|\^|~)?(.+)$`)

func parseOne(s string) ([]cond, error) {
	if s == "*" {
		return []cond{{">=", Version{stab: stabDev}}}, nil
	}
	m := opRE.re().FindStringSubmatch(s)
	if m == nil {
		return nil, errConstraint
	}
	op, ver := m[1], m[2]
	if strings.HasSuffix(ver, ".*") || strings.HasSuffix(ver, ".x") {
		if op != "" {
			return nil, errConstraint
		}
		v, parts, err := parsePartial(ver[:len(ver)-2])
		if err != nil {
			return nil, errConstraint
		}
		return []cond{{">=", v.lowest()}, {"<", bump(v, parts-1).lowest()}}, nil
	}
	v, parts, err := parsePartial(ver)
	if err != nil {
		return nil, errConstraint
	}
	plain := v.stab == stabStable && !v.dev
	switch op {
	case "^":
		// ^1.2.3 is up to the next major, ^0.3 up to the next minor.
		at := 0
		for at < parts-1 && v.nums[at] == 0 {
			at++
		}
		return []cond{{">=", v.from()}, {"<", bump(v, at).lowest()}}, nil
	case "~":
		// ~1.2 is up to 2.0, ~1.2.3 up to 1.3.
		at := max(parts-2, 0)
		return []cond{{">=", v.from()}, {"<", bump(v, at).lowest()}}, nil
	case "<", ">=":
		if plain {
			v = v.lowest()
		}
		return []cond{{op, v}}, nil
	case "", "=", "==":
		return []cond{{"=", v}}, nil
	}
	return []cond{{op, v}}, nil
}

// parsePartial reads a version and says how many of its numbers it gave.
func parsePartial(s string) (Version, int, error) {
	v, err := ParseVersion(s)
	if err != nil {
		return v, 0, err
	}
	m := versionRE.re().FindStringSubmatch(strings.TrimSpace(s))
	parts := 0
	for i := 1; i <= 4 && m[i] != ""; i++ {
		parts++
	}
	return v, parts, nil
}

// bump is v with the number at i one higher and those after it zero.
func bump(v Version, i int) Version {
	w := Version{stab: stabStable}
	copy(w.nums[:i], v.nums[:i])
	w.nums[i] = v.nums[i] + 1
	return w
}

// Allows says whether v is in the set.
func (c Constraint) Allows(v Version) bool {
	for _, all := range c.any {
		ok := true
		for _, k := range all {
			if !k.holds(v) {
				ok = false
				break
			}
		}
		if ok {
			return true
		}
	}
	return false
}

func (k cond) holds(v Version) bool {
	c := v.Compare(k.v)
	switch k.op {
	case "=":
		return c == 0
	case "!=":
		return c != 0
	case "<":
		return c < 0
	case "<=":
		return c <= 0
	case ">":
		return c > 0
	}
	return c >= 0
}
