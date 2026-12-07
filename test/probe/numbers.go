package probe

import (
	"context"
	"errors"
	"strings"

	"github.com/cairophp/cairo"
)

// Functions whose parameters and result are numbers and bools: the PHP
// function of a quick one passes those as they are, with nothing packed
// (funcs.Scalars), and its answers must be those of every other way.

func init() {
	both("probe.sum", sum)
	both("probe.scale", func(_ context.Context, in Scale) (float64, error) {
		if in.Halve {
			return in.Value * in.By / 2, nil
		}
		return in.Value * in.By, nil
	})
	both("probe.same", func(_ context.Context, in struct {
		A float64 `json:"a"`
		B float64 `json:"b"`
	}) (bool, error) {
		return in.A == in.B, nil
	})
	both("probe.eight", func(_ context.Context, in Eight) (float64, error) {
		return in.A + 2*in.B + 3*in.C + 4*in.D + 5*in.E + 6*in.F + 7*in.G + 8*in.H, nil
	})
	both("probe.nine", func(_ context.Context, in Nine) (float64, error) {
		return in.A + 2*in.B + 3*in.C + 4*in.D + 5*in.E + 6*in.F + 7*in.G + 8*in.H + 9*in.I, nil
	})
	both("user_profile.is_adult", func(_ context.Context, in struct {
		Age int `json:"age"`
	}) (bool, error) {
		return in.Age >= 18, nil
	})
}

// Sum has a parameter of each kind that crosses as it is.
type Sum struct {
	A     int64 `json:"a"`
	B     int64 `json:"b"`
	Twice bool  `json:"twice"`
	// How is the way the call fails: see sum.
	How int `json:"how,omitempty"`
}

func sum(_ context.Context, in Sum) (int64, error) {
	switch in.How {
	case 1:
		return 0, cairo.Error{Kind: "overflow", Message: "too large to add"}
	case 2:
		return 0, errors.New(strings.Repeat("e", 5000))
	case 3:
		panic("a bug in a function of numbers")
	}
	if in.Twice {
		return 2 * (in.A + in.B), nil
	}
	return in.A + in.B, nil
}

// Scale has a parameter at its end that a call may leave out.
type Scale struct {
	Value float64 `json:"value"`
	By    float64 `json:"by"`
	Halve bool    `json:"halve,omitempty"`
}

// Eight is as many parameters as cross with nothing packed.
type Eight struct {
	A float64 `json:"a"`
	B float64 `json:"b"`
	C float64 `json:"c"`
	D float64 `json:"d"`
	E float64 `json:"e"`
	F float64 `json:"f"`
	G float64 `json:"g"`
	H float64 `json:"h"`
}

// Nine is one more, which are packed.
type Nine struct {
	A float64 `json:"a"`
	B float64 `json:"b"`
	C float64 `json:"c"`
	D float64 `json:"d"`
	E float64 `json:"e"`
	F float64 `json:"f"`
	G float64 `json:"g"`
	H float64 `json:"h"`
	I float64 `json:"i"`
}
