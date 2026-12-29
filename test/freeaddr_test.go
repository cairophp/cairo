package test

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// The ports freeAddr hands out lie below the system's ephemeral range: a port
// from that range, freed for cairo to take, can be given meanwhile to an
// outgoing connection of any test (a client, a database), and cairo then
// fails to listen on it.
//
// Test binaries that run at once (parts_test.go) each hand out the ports of a
// block of their own, whose first port they listen on for as long as they run:
// that is how the next one sees that the block is taken.
const (
	lowestPort = 10000
	portBlock  = 1000 // twenty blocks and more, where a run has six at most
)

var ports struct {
	sync.Mutex
	block             net.Listener
	first, next, last int
}

// freeAddr is a local address that nothing listens on, and that no other
// call of this process got.
func freeAddr() string {
	ports.Lock()
	defer ports.Unlock()
	if ports.block == nil {
		takeBlock()
	}
	for range portBlock {
		port := ports.next
		if ports.next++; ports.next > ports.last {
			ports.next = ports.first
		}
		addr := "127.0.0.1:" + strconv.Itoa(port)
		if isFree(addr) {
			return addr
		}
	}
	panic(fmt.Sprintf("no free port between %d and %d", ports.first, ports.last))
}

// takeBlock finds a block of ports that no other test binary has.
func takeBlock() {
	end := ephemeralStart()
	for first := lowestPort; first+portBlock <= end; first += portBlock {
		ln, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(first))
		if err == nil {
			ports.block, ports.first, ports.next, ports.last = ln, first+1, first+1, first+portBlock-1
			return
		}
	}
	panic(fmt.Sprintf("every block of ports between %d and %d is taken", lowestPort, end))
}

// isFree tells whether addr can be listened on, and leaves nothing listening
// there. No process starts meanwhile: a child that a parallel test forks holds
// a copy of every descriptor until its exec, the probe's socket among them, so
// the port stayed open for about a millisecond after the Close, and a dial
// that waited for cairo to listen got through to nobody.
func isFree(addr string) bool {
	syscall.ForkLock.RLock()
	defer syscall.ForkLock.RUnlock()
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return false
	}
	ln.Close()
	return true
}

// ephemeralStart is where the system's ports for outgoing connections begin.
func ephemeralStart() int {
	if b, err := os.ReadFile("/proc/sys/net/ipv4/ip_local_port_range"); err == nil {
		if f := strings.Fields(string(b)); len(f) == 2 {
			if n, err := strconv.Atoi(f[0]); err == nil && n >= lowestPort+portBlock {
				return n
			}
		}
	}
	return 32768
}

// A port that freeAddr found free is closed when it says so, whatever other
// tests start meanwhile: nobody answers a dial to it.
func TestFreeAddrLeavesNothingListening(t *testing.T) {
	addr := freeAddr()
	var stop atomic.Bool
	var starting sync.WaitGroup
	for range 2 {
		starting.Add(1)
		go func() {
			defer starting.Done()
			for !stop.Load() {
				_ = exec.Command(cairoBin, "version").Run()
			}
		}()
	}
	defer starting.Wait()
	defer stop.Store(true)
	for end := time.Now().Add(500 * time.Millisecond); time.Now().Before(end); {
		if !isFree(addr) {
			t.Fatalf("%s is taken", addr)
		}
		if c, err := net.Dial("tcp", addr); err == nil {
			c.Close()
			t.Fatalf("a dial to %s got through after the probe had closed it", addr)
		}
	}
}
