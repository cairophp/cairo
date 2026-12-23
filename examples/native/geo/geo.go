// Package geo is the Go code of examples/native: two functions that the
// app's PHP calls as Native\Geo\distance() and Native\Geo\geocode(). A
// binary has them once a file of its package main imports this package.
package geo

import (
	"context"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"

	"github.com/cairophp/cairo"
)

func init() {
	cairo.QuickFunc("geo.distance", Distance)
	cairo.Func("geo.geocode", Geocode)
}

// Point is a place on the globe, in degrees.
type Point struct {
	Lat float64 `json:"lat"`
	Lng float64 `json:"lng"`
}

// Points is what geo.distance takes. Its fields are the parameters of the
// PHP function: distance(from: ['lat' => ..., 'lng' => ...], to: [...]).
type Points struct {
	From Point `json:"from"`
	To   Point `json:"to"`
}

const earthKm = 6371.0088

// Distance is the length in kilometers of the great circle between two
// points. It only computes, so it is a quick function: it runs on the PHP
// thread that calls it.
func Distance(in Points) (float64, error) {
	for _, p := range []Point{in.From, in.To} {
		if !(math.Abs(p.Lat) <= 90 && math.Abs(p.Lng) <= 180) {
			return 0, cairo.Error{Kind: "out_of_range", Message: "a latitude is within 90 degrees and a longitude within 180"}
		}
	}
	rad := math.Pi / 180
	dLat, dLng := (in.To.Lat-in.From.Lat)*rad, (in.To.Lng-in.From.Lng)*rad
	h := math.Pow(math.Sin(dLat/2), 2) + math.Cos(in.From.Lat*rad)*math.Cos(in.To.Lat*rad)*math.Pow(math.Sin(dLng/2), 2)
	return 2 * earthKm * math.Asin(math.Min(1, math.Sqrt(h))), nil
}

// Query is what geo.geocode takes: geocode(q: 'Cairo').
type Query struct {
	Q string `json:"q"`
}

// Place is a name that the geocoder knows.
type Place struct {
	Name string `json:"name"`
	Point
}

// The most that is read of the geocoder's answer.
const maxAnswer = 64 << 10

// Geocode asks the service at GEOCODER_URL where a place is. It waits, so
// it is a Func: the fiber that called is suspended meanwhile, and ctx,
// which is the request's, ends the HTTP call at the request's deadline or
// when its client leaves.
func Geocode(ctx context.Context, in Query) (Place, error) {
	base := os.Getenv("GEOCODER_URL")
	if base == "" {
		return Place{}, cairo.Error{Kind: "unavailable", Message: "GEOCODER_URL names no geocoder"}
	}
	if in.Q == "" || len(in.Q) > 200 {
		return Place{}, cairo.Error{Kind: "invalid", Message: "q is 1 to 200 bytes"}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"?q="+url.QueryEscape(in.Q), nil)
	if err != nil {
		return Place{}, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return Place{}, cairo.Error{Kind: "unavailable", Message: "the geocoder did not answer"}
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return Place{}, cairo.Error{Kind: "not_found", Message: "no such place"}
	default:
		return Place{}, cairo.Error{Kind: "unavailable", Message: "the geocoder answered " + resp.Status}
	}
	var place Place
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxAnswer)).Decode(&place); err != nil {
		return Place{}, cairo.Error{Kind: "unavailable", Message: "the geocoder's answer is not a place"}
	}
	return place, nil
}
