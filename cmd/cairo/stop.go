package main

import (
	"context"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/cairophp/cairo/internal/httpserver"
	"github.com/cairophp/cairo/internal/sapi"
)

// keepServing keeps the servers up for d after a stop signal, so that whatever
// sends them requests sees the readiness endpoint say no and stops first.
// A second signal ends the wait.
func keepServing(d time.Duration, sig <-chan os.Signal) {
	if d <= 0 {
		return
	}
	select {
	case <-time.After(d):
	case <-sig:
	}
}

// stopServers has every server take no more connections, and waits for the
// requests they have until ctx ends. All at once: one that waited for its turn
// would take new requests meanwhile, and have no time left for them when a
// request of the one before it took all of it.
func stopServers(ctx context.Context, servers []server) {
	var wg sync.WaitGroup
	for _, s := range servers {
		wg.Go(func() { _ = s.Shutdown(ctx) })
	}
	wg.Wait()
}

// removeUploads deletes what the HTTP servers kept of uploads for PHP, which
// has ended.
func removeUploads(servers []server) {
	for _, s := range servers {
		if h, ok := s.(*httpserver.Server); ok {
			h.RemoveUploads()
		}
	}
}

// tlsLinger bounds what a process that ends waits for a peer that is slow to
// read what PHP wrote to it.
const tlsLinger = 30 * time.Second

// finishTLS waits, once PHP has ended and until ctx does, for the last bytes
// of the TLS streams that PHP wrote to and closed: they are sent by Go, which
// has them until the peer takes them.
func finishTLS(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, tlsLinger)
	defer cancel()
	sapi.FinishTLS(ctx)
}

// stopAsked reports whether a stop signal came while the server was shutting
// down to start anew: it is meant for the server, whichever process that is.
// One that comes from now on ends the process, which has nothing left to do.
func stopAsked(sig chan os.Signal) bool {
	signal.Reset(syscall.SIGINT, syscall.SIGTERM)
	select {
	case <-sig:
		return true
	default:
		return false
	}
}
