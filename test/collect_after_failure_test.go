package test

import (
	"testing"
)

// When a request of which something failed is over, Cairo has PHP collect
// what it left in cycles, after the request's context has ended. What is
// freed then can wait (a destructor, or a statement that tells PostgreSQL
// it is gone) as cleanup does, and what it throws is logged: the thread
// serves on. It ended there, and the requests that it held failed with it.
func TestCollectionAfterAFailedRequest(t *testing.T) {
	for _, mode := range []string{"fibers", "isolated"} {
		for _, leaves := range []string{"waits", "throws", "statement"} {
			t.Run(mode+"/"+leaves, func(t *testing.T) {
				if leaves == "statement" {
					pgsqlEnv(t)
				}
				fetch := startSupervise(t, "CAIRO_CONCURRENCY="+mode)
				code, boot := fetch("/leftover?leaves=" + leaves)
				if code != 200 || boot == "" {
					t.Fatalf("/leftover: %d %q", code, boot)
				}
				if leaves == "waits" {
					waitUntil(t, "the destructor went on after its wait", func() bool {
						code, freed := fetch("/freed")
						return code == 200 && freed == "1"
					})
				}
				if code, now := fetch("/boot"); code != 200 || now != boot {
					t.Errorf("/boot after the collection: %d %q, want the thread %q that served the request", code, now, boot)
				}
			})
		}
	}
}
