package phpext

import (
	"bufio"
	"os"
	"strings"
	"testing"
)

// composerData is testdata/composer-semver.txt: what composer/semver itself
// answers for the versions and constraints of its own tests.
type composerData struct {
	versions    []string
	orders      [][3]string // <, = or >, and the two versions
	constraints [][2]string // the constraint and a mark for each version
}

func readComposerData(t *testing.T) composerData {
	t.Helper()
	f, err := os.Open("testdata/composer-semver.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var d composerData
	for lines := bufio.NewScanner(f); lines.Scan(); {
		fields := strings.Split(lines.Text(), "\t")
		switch {
		case strings.HasPrefix(fields[0], "#"):
		case fields[0] == "V" && len(fields) == 2:
			d.versions = append(d.versions, fields[1])
		case fields[0] == "C" && len(fields) == 3:
			d.constraints = append(d.constraints, [2]string{fields[1], fields[2]})
		case len(fields) == 3 && strings.Contains("<=>", fields[0]):
			d.orders = append(d.orders, [3]string{fields[0], fields[1], fields[2]})
		default:
			t.Fatalf("composer-semver.txt: %q", lines.Text())
		}
	}
	if len(d.versions) == 0 || len(d.orders) == 0 || len(d.constraints) == 0 {
		t.Fatal("composer-semver.txt has no data")
	}
	return d
}

// The parser of versions and constraints is phpext's own, so it is held to
// Composer's: whatever it reads, it orders and takes as composer/semver
// does. It may refuse what Composer reads (a branch, an alias, build
// metadata), which is an error to whoever asked and never a wrong answer,
// and what it refuses is written down below, so that a change which makes
// it refuse more, or read something it should not, shows.
func TestVersionsAndConstraintsAsComposerReadsThem(t *testing.T) {
	d := readComposerData(t)
	refused := map[string]bool{}
	read := map[string]Version{}
	for _, s := range d.versions {
		v, err := ParseVersion(s)
		if err != nil {
			refused["V\t"+s] = true
			continue
		}
		read[s] = v
	}
	for _, o := range d.orders {
		a, ok := read[o[1]]
		b, also := read[o[2]]
		if !ok || !also {
			continue
		}
		if got := "<=>"[a.Compare(b)+1 : a.Compare(b)+2]; got != o[0] {
			t.Errorf("%s %s %s, and Composer has %s", o[1], got, o[2], o[0])
		}
	}
	for _, c := range d.constraints {
		constraint, err := ParseConstraint(c[0])
		if err != nil {
			refused["C\t"+c[0]] = true
			continue
		}
		if len(c[1]) != len(d.versions) {
			t.Fatalf("%q has %d marks for %d versions", c[0], len(c[1]), len(d.versions))
		}
		for i, s := range d.versions {
			v, ok := read[s]
			if !ok {
				continue
			}
			if got, want := constraint.Allows(v), c[1][i] == '+'; got != want {
				t.Errorf("%q takes %s: %v, and Composer has %v", c[0], s, got, want)
			}
		}
	}
	want, err := os.ReadFile("testdata/composer-refused.txt")
	if err != nil {
		t.Fatal(err)
	}
	listed := map[string]bool{}
	for _, line := range strings.Split(strings.TrimSpace(string(want)), "\n") {
		if !strings.HasPrefix(line, "#") {
			listed[line] = true
		}
	}
	for line := range refused {
		if !listed[line] {
			t.Errorf("refused, and not in composer-refused.txt: %q", line)
		}
	}
	for line := range listed {
		if !refused[line] {
			t.Errorf("in composer-refused.txt, and read now: %q", line)
		}
	}
}
