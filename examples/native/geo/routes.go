package geo

import (
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"strconv"
	"strings"

	"github.com/cairophp/cairo"
)

// A route that Go answers by itself: server.php declares it with
// new GoRoute('geo.near'), and its requests never reach PHP.
func init() {
	cairo.Route("geo.near", http.HandlerFunc(near))
}

// near answers GET /near/{point} ("30.04,31.24") with the nearest store,
// from Go's copy of the stores, as server.php's /nearest does through PHP.
func near(w http.ResponseWriter, r *http.Request) {
	to, ok := parsePoint(r.PathValue("point"))
	if !ok {
		answer(w, http.StatusUnprocessableEntity, map[string]string{"error": "invalid"})
		return
	}
	n, err := Nearest(to)
	var e cairo.Error
	switch {
	case errors.As(err, &e) && e.Kind == "not_ready":
		answer(w, http.StatusServiceUnavailable, map[string]string{"error": e.Kind})
	case errors.As(err, &e):
		answer(w, http.StatusUnprocessableEntity, map[string]string{"error": e.Kind})
	default:
		answer(w, http.StatusOK, Near{Store: n.Store, Km: math.Round(n.Km*10) / 10})
	}
}

// parsePoint reads "lat,lng".
func parsePoint(s string) (Point, bool) {
	lat, lng, ok := strings.Cut(s, ",")
	if !ok {
		return Point{}, false
	}
	a, err1 := strconv.ParseFloat(lat, 64)
	b, err2 := strconv.ParseFloat(lng, 64)
	return Point{Lat: a, Lng: b}, err1 == nil && err2 == nil
}

func answer(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}
