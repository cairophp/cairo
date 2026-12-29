package sapi

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/cairophp/cairo/internal/core"
	"github.com/cairophp/cairo/internal/wire"
)

// Signals that a program has on a channel (Cairo\Signal::notify(),
// php/notify.php). os/signal receives them and one fiber of the program takes
// them from here, so nothing interrupts PHP and pcntl is not needed.

// notified has those that the program has not taken yet. There is one program.
var notified = make(chan os.Signal, 64)

func init() {
	registerPHP("notify.php", `Cairo\Signal`)
	core.RegisterOp("signals.notify", notifySignal)
	core.RegisterTakingOp("signals.next", nextSignal)
}

// notifySignal has a signal come here from now on: Cairo leaves it to the
// program.
func notifySignal(_ context.Context, payload []byte) (any, error) {
	var in struct {
		Signal int `json:"signal"`
	}
	if err := wire.Unmarshal(payload, &in); err != nil {
		return nil, err
	}
	s := syscall.Signal(in.Signal)
	signal.Notify(notified, s)
	core.MainTakes(s, true)
	return nil, nil
}

func nextSignal(ctx context.Context, _ []byte) (any, error) {
	select {
	case s := <-notified:
		return int(s.(syscall.Signal)), nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
