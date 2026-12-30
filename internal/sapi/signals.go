package sapi

/*
#include "signals.h"
*/
import "C"

import (
	"context"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/cairophp/cairo/internal/core"
)

// Signals for the scripts of `cairo php` and `cairo run`. PHP's pcntl says
// which signals a script handles (signals.c tells Go around pcntl_signal());
// os/signal receives them, on whatever thread they land, and deliverSignal
// brings each to the script's thread, where PHP runs the script's handler.

var (
	signalsMu   sync.Mutex
	signalsIn   = map[syscall.Signal]chan os.Signal{} // of each signal that the script handles
	signalsWoke = make(chan struct{}, 1)              // a signal waits for a fiber to raise it
)

func init() {
	registerC(&C.cairo_signals)
	registerC(&C.cairo_pcntl_waits)
	registerPHP("signals.php", `Cairo\Internal\Signals`)
	core.RegisterOp("signals.wait", waitForSignal)
}

// goSignalListen is called before PHP installs the script's handler of
// signo.
//
//export goSignalListen
func goSignalListen(signo C.int) {
	s := syscall.Signal(signo)
	signalsMu.Lock()
	defer signalsMu.Unlock()
	if signalsIn[s] != nil {
		return // one handler takes the place of another
	}
	// Signals that nobody took yet count once when the channel is full, as they do for the system.
	in := make(chan os.Signal, 64)
	signalsIn[s] = in
	signal.Notify(in, s)
	core.MainTakes(s, true)
	go deliverSignal(s, in)
}

// goSignalStop is called once the script no longer handles signo.
//
//export goSignalStop
func goSignalStop(signo C.int) {
	s := syscall.Signal(signo)
	signalsMu.Lock()
	defer signalsMu.Unlock()
	if in := signalsIn[s]; in != nil {
		giveBack(s, in)
	}
}

// goSignalsEnd is called once the script is over and PHP has given all of its
// signals back.
//
//export goSignalsEnd
func goSignalsEnd() {
	signalsMu.Lock()
	defer signalsMu.Unlock()
	for s, in := range signalsIn {
		giveBack(s, in)
	}
}

// giveBack ends the listening for s on in: s is Cairo's again, which stops a
// program's servers for SIGTERM, or else Go's. A channel for each signal,
// because signal.Reset() would take s from whoever else listens too. Cairo is
// told first, so that no signal falls between the two. Holds signalsMu.
func giveBack(s syscall.Signal, in chan os.Signal) {
	core.MainTakes(s, false)
	delete(signalsIn, s)
	signal.Stop(in)
	close(in)
}

// deliverSignal brings each s that arrives to the script's thread, until in
// is closed and nothing waits any more.
func deliverSignal(s syscall.Signal, in chan os.Signal) {
	// While a signal waits for a fiber, the thread is asked again: the
	// interrupt may have found it inside Cairo's own code, where no handler
	// runs, and asking again from there would spin. The kick may have come
	// just before that code began to wait, so some of the asks bring another:
	// after 1 ms, 2, 4 and so on, because a call that is made again for each
	// signal would never end with one every millisecond.
	var again <-chan time.Time
	var asked uint
	for in != nil || again != nil {
		select {
		case _, open := <-in:
			if !open {
				in = nil
				continue
			}
			if C.cairo_signal_deliver(C.int(s)) == 0 {
				nobodyTook(s, in)
				continue
			}
			select {
			case signalsWoke <- struct{}{}:
			default:
			}
			again, asked = time.After(time.Millisecond), 0
		case <-again:
			again = nil
			asked++
			if C.cairo_signals_ask_again(C.int(powerOfTwo(asked))) != 0 {
				again = time.After(time.Millisecond)
			}
		}
	}
}

// nobodyTook is told of an s that came on in and found no handler of the
// script's. One that the script gave back came before that, while it still
// handled s, and is dropped, as PHP drops it. Otherwise something else took
// the handler away without a word: s does what it does without one.
func nobodyTook(s syscall.Signal, in chan os.Signal) {
	signalsMu.Lock()
	gone := signalsIn[s] == in
	if gone {
		giveBack(s, in)
	}
	signalsMu.Unlock()
	if gone {
		_ = syscall.Kill(syscall.Getpid(), s)
	}
}

// waitForSignal is what the fiber of Cairo\Internal\Signals waits in, until
// a signal is there for it to raise or the script ends.
func waitForSignal(ctx context.Context, _ []byte) (any, error) {
	select {
	case <-signalsWoke:
		return nil, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// powerOfTwo is 1 for 1, 2, 4 and so on, and 0 for any other number.
func powerOfTwo(n uint) int {
	if n&(n-1) == 0 {
		return 1
	}
	return 0
}
