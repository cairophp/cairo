package phpext

import "testing"

func TestVersionOrder(t *testing.T) {
	// Each is before the next.
	order := []string{"1.0", "1.2.0-dev", "1.2.0-alpha1", "1.2.0beta2-dev", "1.2.0beta2", "1.2.0-RC1", "1.2.0RC2", "v1.2.0", "1.2.0-patch1", "1.2.1", "1.10.0", "2"}
	for i := 0; i+1 < len(order); i++ {
		a, err := ParseVersion(order[i])
		if err != nil {
			t.Fatal(err)
		}
		b, err := ParseVersion(order[i+1])
		if err != nil {
			t.Fatal(err)
		}
		if a.Compare(b) != -1 || b.Compare(a) != 1 {
			t.Errorf("%s should come before %s", order[i], order[i+1])
		}
	}
	a, _ := ParseVersion("v5.1.28")
	b, _ := ParseVersion("5.1.28.0")
	if a.Compare(b) != 0 {
		t.Error("v5.1.28 and 5.1.28.0 should be the same")
	}
	for _, bad := range []string{"", "dev-main", "1.2.3.4.5", "abc", "1.2;rm", "1..2"} {
		if _, err := ParseVersion(bad); err == nil {
			t.Errorf("%q was read as a version", bad)
		}
	}
}

func TestStable(t *testing.T) {
	for s, stable := range map[string]bool{"6.3.0": true, "v1.2": true, "1.0.0-p1": true,
		"6.4.0RC3": false, "2.0.0-beta.2": false, "1.0.0alpha1": false, "1.2.0-dev": false, "1.2.0beta2-dev": false} {
		v, err := ParseVersion(s)
		if err != nil {
			t.Fatal(err)
		}
		if v.Stable() != stable {
			t.Errorf("%s: Stable() is %v", s, v.Stable())
		}
	}
}

func TestConstraintAllows(t *testing.T) {
	tests := []struct {
		constraint string
		in, out    []string
	}{
		// As Composer has it, >= takes the pre-releases of its version too.
		{">= 7.4.0", []string{"7.4.0", "7.4.0RC1", "8.6.0", "9.0.0"}, []string{"7.3.99"}},
		{">=8.2,<8.7", []string{"8.2.0", "8.6.13"}, []string{"8.1.30", "8.7.0", "8.7.0RC1", "8.7.0-dev"}},
		{">=1.0.0,<1.21.16|>=2.0.0,<2.1.16|>=2.2.0,<2.5.10", []string{"1.21.15", "2.1.0", "2.5.9"}, []string{"1.21.16", "2.1.16", "2.5.10", "2.6.0", "0.9"}},
		{">=2.2.0 <2.5.1|>=2.0.0,<2.1.9", []string{"2.2.0", "2.5.0", "2.1.8"}, []string{"2.5.1", "2.1.9"}},
		{"<1.21.2", []string{"1.21.1", "1.0.0"}, []string{"1.21.2", "1.22.0"}},
		{"^8.1", []string{"8.1.0", "8.6.0"}, []string{"8.0.30", "9.0.0"}},
		{"^0.3", []string{"0.3.0", "0.3.9"}, []string{"0.4.0", "0.2.9"}},
		{"~8.1", []string{"8.1.0", "8.9.0"}, []string{"9.0.0", "8.0.0"}},
		{"~8.1.2", []string{"8.1.2", "8.1.9"}, []string{"8.2.0", "8.1.1"}},
		{"8.1.*", []string{"8.1.0", "8.1.30"}, []string{"8.2.0", "8.0.9"}},
		{"*", []string{"0.0.1", "8.6.0"}, nil},
		{"8.1 - 8.3", []string{"8.1.0", "8.3.99"}, []string{"8.4.0", "8.0.99"}},
		{"8.1 - 8.3.2", []string{"8.3.2"}, []string{"8.3.3"}},
		{"!=8.3.0", []string{"8.3.1"}, []string{"8.3.0"}},
		{"8.3.0 || 8.4.1", []string{"8.3.0", "8.4.1"}, []string{"8.4.0"}},
	}
	for _, tt := range tests {
		c, err := ParseConstraint(tt.constraint)
		if err != nil {
			t.Fatalf("%q: %v", tt.constraint, err)
		}
		for _, s := range tt.in {
			v, _ := ParseVersion(s)
			if !c.Allows(v) {
				t.Errorf("%q should allow %s", tt.constraint, s)
			}
		}
		for _, s := range tt.out {
			v, _ := ParseVersion(s)
			if c.Allows(v) {
				t.Errorf("%q should not allow %s", tt.constraint, s)
			}
		}
	}
}

func TestConstraintRefusesWhatItDoesNotKnow(t *testing.T) {
	for _, bad := range []string{"", "dev-main", ">=", "~", "1.0 -", ">=1.0,", "^1.0 @dev", "1.*.3", ">=8.2 || "} {
		if _, err := ParseConstraint(bad); err == nil {
			t.Errorf("%q was read as a constraint", bad)
		}
	}
}
