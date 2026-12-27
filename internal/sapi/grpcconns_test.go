package sapi

import (
	"fmt"
	"testing"
	"time"
)

// The table of a client's connections is bounded: at its limit a new target
// gets a place only when a connection that no call uses can go.
func TestTheClientsConnectionsAreBounded(t *testing.T) {
	t.Cleanup(func() {
		grpcConnsMu.Lock()
		defer grpcConnsMu.Unlock()
		for key, k := range grpcConns {
			k.conn.Close()
			delete(grpcConns, key)
		}
	})
	target := func(i int) string { return fmt.Sprintf("127.0.0.1:%d", 20000+i) }
	for i := range grpcConnsMax {
		if _, err := grpcConn(target(i), grpcClientTLS{}); err != nil {
			t.Fatal(err)
		}
	}
	first, err := grpcConn(target(0), grpcClientTLS{})
	if err != nil {
		t.Fatalf("a target that has its connection: %v", err)
	}
	if _, err := grpcConn(target(grpcConnsMax), grpcClientTLS{}); err == nil {
		t.Fatal("one target more than the table holds got a connection while every other was just asked for")
	}

	// Every connection but the first was last asked for long ago, and none
	// ever made a call.
	grpcConnsMu.Lock()
	for key, k := range grpcConns {
		if key.target != target(0) {
			k.used = time.Now().Add(-2 * grpcConnRests)
		}
	}
	grpcConnsMu.Unlock()
	if _, err := grpcConn(target(grpcConnsMax), grpcClientTLS{}); err != nil {
		t.Fatalf("a new target once the others rest: %v", err)
	}
	grpcConnsMu.Lock()
	kept := len(grpcConns)
	grpcConnsMu.Unlock()
	if kept != 2 {
		t.Errorf("%d connections are kept, want the one just asked for and the new one", kept)
	}
	if again, err := grpcConn(target(0), grpcClientTLS{}); err != nil || again != first {
		t.Errorf("the connection that was just asked for was not kept (%v)", err)
	}
}
