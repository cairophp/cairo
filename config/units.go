package config

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

// Duration is a time written with its unit, such as 5s, 100ms or 1m30s.
// A bare 0 needs none.
type Duration time.Duration

// Seconds is the duration as PHP's settings take it.
func (d Duration) Seconds() float64 { return time.Duration(d).Seconds() }

func (d *Duration) decodeScalar(n *yaml.Node) error {
	if n.Value == "0" {
		*d = 0
		return nil
	}
	v, err := time.ParseDuration(n.Value)
	if err != nil || v < 0 {
		return fmt.Errorf("want a time with its unit, such as 5s or 100ms, got %q", n.Value)
	}
	*d = Duration(v)
	return nil
}

// Size is a number of bytes, written as such or with K, M or G (1024 of the
// one before), as php.ini writes them: 8M, 512K.
type Size int64

func (s *Size) decodeScalar(n *yaml.Node) error {
	v, err := parseSize(n.Value)
	if err != nil {
		return err
	}
	*s = Size(v)
	return nil
}

func parseSize(text string) (int64, error) {
	t := strings.TrimSuffix(strings.ToUpper(strings.TrimSpace(text)), "B")
	unit := int64(1)
	if t != "" {
		switch t[len(t)-1] {
		case 'K':
			unit = 1 << 10
		case 'M':
			unit = 1 << 20
		case 'G':
			unit = 1 << 30
		}
		if unit > 1 {
			t = t[:len(t)-1]
		}
	}
	v, err := strconv.ParseInt(t, 10, 64)
	if err != nil || v < 0 || v > (1<<62)/unit {
		return 0, fmt.Errorf("want a size such as 8M, 512K or a number of bytes, got %q", text)
	}
	return v * unit, nil
}

// Count is "auto" (zero: Cairo decides) or a number above 0.
type Count int

// Auto reports whether Cairo decides.
func (c Count) Auto() bool { return c == 0 }

func (c *Count) decodeScalar(n *yaml.Node) error {
	if n.Value == "auto" {
		*c = 0
		return nil
	}
	v, err := strconv.Atoi(n.Value)
	if err != nil || v <= 0 {
		return fmt.Errorf(`want "auto" or a number above 0, got %q`, n.Value)
	}
	*c = Count(v)
	return nil
}

// Switch is a setting that is off (false), on with Cairo's default (true),
// or on with a value of its own, such as a path or an address.
type Switch struct {
	On    bool
	Value string // "" for Cairo's default
}

// Or is the switch's value, or def when it has none of its own.
func (s Switch) Or(def string) string {
	if s.Value == "" {
		return def
	}
	return s.Value
}

func (s *Switch) decodeScalar(n *yaml.Node) error {
	switch {
	case n.Value == "false":
		*s = Switch{}
	case n.Value == "true":
		*s = Switch{On: true}
	case n.Value == "":
		return fmt.Errorf("want true, false or a value")
	default:
		*s = Switch{On: true, Value: n.Value}
	}
	return nil
}
