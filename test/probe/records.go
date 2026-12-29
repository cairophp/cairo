package probe

import (
	"context"
	"strings"
)

func init() {
	both("probe.records", records)
	both("probe.record", func(ctx context.Context, in Rows) (Row, error) {
		in.Rows = 1
		rows, err := records(ctx, in)
		return rows[0], err
	})
	both("probe.nested", func(_ context.Context, in struct {
		Levels int `json:"levels"`
	}) (*Nested, error) {
		var top *Nested
		for range min(in.Levels, 1000) {
			top = &Nested{Inside: top}
		}
		return top, nil
	})
}

// Rows is what probe.records takes: how many rows, and how long the text of
// each is.
type Rows struct {
	Rows int `json:"rows"`
	Text int `json:"text"`
}

// Row is a struct with each kind of field that a record holds, and with
// structs that cross as maps inside it.
type Row struct {
	ID    int            `json:"id"`
	Price float64        `json:"price"`
	Small float32        `json:"small"`
	Open  bool           `json:"open"`
	Text  string         `json:"text"`
	Place Place          `json:"place"`
	Lines []Line         `json:"lines"`
	None  []Line         `json:"none"`
	Next  *Line          `json:"next"`
	Any   any            `json:"any"`
	Map   map[string]Dot `json:"map"`
	Omits Omits          `json:"omits"`
	Digit Digit          `json:"digit"`
	Empty struct{}       `json:"empty"`
	Maybe Maybe          `json:"maybe"`
	Stamp
}

// Place is a struct whose fields come from two.
type Place struct {
	Name string `json:"name"`
	Dot
}

// Dot is a struct that others embed.
type Dot struct {
	X int32 `json:"x"`
	Y uint8 `json:"y"`
}

// Omits is written without the field that has nothing.
type Omits struct {
	Always int    `json:"always"`
	Seldom string `json:"seldom,omitempty"`
}

// Digit has a name that PHP makes an integer of.
type Digit struct {
	Seven string `json:"7"`
}

// Stamp is the struct that Row embeds.
type Stamp struct {
	At string `json:"at"`
}

// Maybe embeds a struct by a pointer: its field is there when the pointer is.
type Maybe struct {
	*Late
}

// Late is embedded by a pointer.
type Late struct {
	By int `json:"by"`
}

// Nested is a struct inside itself.
type Nested struct {
	Inside *Nested `json:"inside"`
}

// records is the rows that records.php expects.
func records(_ context.Context, in Rows) ([]Row, error) {
	rows := make([]Row, min(in.Rows, 100_000))
	for i := range rows {
		dot := Dot{X: int32(-i), Y: uint8(i)}
		rows[i] = Row{
			ID: i, Price: float64(i) + 0.5, Small: 0.25, Open: i%2 == 1, Text: strings.Repeat("t", min(in.Text, 100_000)),
			Place: Place{Name: "p", Dot: dot}, Lines: []Line{{SKU: "a", Qty: i}, {SKU: "b", Qty: 2}},
			Any: Line{SKU: "any", Qty: 1}, Map: map[string]Dot{"k": dot},
			Omits: Omits{Always: 1}, Digit: Digit{Seven: "7"}, Stamp: Stamp{At: "now"},
		}
		if i%2 == 1 {
			rows[i].Next, rows[i].Maybe.Late, rows[i].Omits.Seldom = &Line{SKU: "n", Qty: i}, &Late{By: i}, "s"
		}
	}
	return rows, nil
}
