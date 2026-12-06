package geo

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"sync/atomic"
	"time"

	"github.com/cairophp/cairo"
)

// The other direction: Go calls PHP. The app's stores are PHP's (its
// database, its models), and geo.nearest wants them in memory, so Go asks
// the handler that server.php declares as stores.all once the server has
// started and again every GEO_REFRESH (a duration; a minute when unset).
func init() {
	cairo.OnStart(keepStores)
	cairo.QuickFunc("geo.nearest", Nearest)
}

// Store is one of the app's stores, as its PHP returns them.
type Store struct {
	Name string `json:"name"`
	Point
}

var stores atomic.Pointer[[]Store]

// keepStores loads the stores and keeps them fresh until the server stops.
func keepStores(ctx context.Context) error {
	every, err := time.ParseDuration(os.Getenv("GEO_REFRESH"))
	if err != nil || every <= 0 {
		every = time.Minute
	}
	for {
		var e cairo.Error
		if err := loadStores(ctx); errors.As(err, &e) && e.Kind == "unknown_handler" {
			return nil // an app with no stores
		} else if err != nil {
			slog.Warn("geo: the stores were not loaded", "err", err)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(every):
		}
	}
}

// loadStores asks PHP for the stores. The handler runs as a request does,
// and the call's context gives it five seconds.
func loadStores(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var list []Store
	if err := cairo.Call(ctx, "stores.all", nil, &list); err != nil {
		return err
	}
	stores.Store(&list)
	return nil
}

// Near is what geo.nearest returns.
type Near struct {
	Store string  `json:"store"`
	Km    float64 `json:"km"`
}

// Nearest is the store nearest to a point. It reads Go's copy of the
// stores, so it never waits and is a quick function.
func Nearest(to Point) (Near, error) {
	list := stores.Load()
	if list == nil || len(*list) == 0 {
		return Near{}, cairo.Error{Kind: "not_ready", Message: "the stores are not loaded yet"}
	}
	var best Near
	for i, s := range *list {
		km, err := Distance(Points{From: to, To: s.Point})
		if err != nil {
			return Near{}, err
		}
		if i == 0 || km < best.Km {
			best = Near{Store: s.Name, Km: km}
		}
	}
	return best, nil
}
