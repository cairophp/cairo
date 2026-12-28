package test

import (
	"bufio"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc"
)

// netWaits asks one route of the fixture and compares its JSON.
func netWaits(t *testing.T, path, want string) {
	t.Helper()
	got, err := serveOnOneThread(t, "testdata/net-waits/server.php").fetch(path)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Errorf("%s:\n got %s\nwant %s", path, got, want)
	}
}

// A read of no bytes has them at once. A message with an empty body is
// that, and the read took what came after it, up to 64 KiB, for the body.
func TestNetReadsNoBytesAtOnce(t *testing.T) {
	netWaits(t, "/empty", `{"body":"","some":"","line":"","negative":"io","next":"next"}`)
}

// What a read had taken when its time was up is the next read's, whichever
// it is: read() has it at once, and the rest is still on the connection.
func TestNetTimeoutLosesNoBytes(t *testing.T) {
	netWaits(t, "/pieces", `{"line":["timeout","timeout","HELLO\n"],"exact":["timeout","timeout","HELLO\n"],`+
		`"some":["timeout","timeout","HELL"],"left":"O\n"}`)
}

// The tasks that wait on one socket share its deadline, so the last one's
// was every one's.
func TestNetWaitsHaveTheirOwnLimits(t *testing.T) {
	netWaits(t, "/limits", `{"accept":[["0.1","timeout"],"hello","hello"],`+
		`"datagram":[["0.1","timeout"],"hello","hello"],"read":[["0.1","timeout"],"hello","hello"]}`)
}

func TestNetDatagramsToAPathAndAName(t *testing.T) {
	netWaits(t, "/datagrams", `{"unix":[5,true],"name":[5,"hello"],"no port":"io","no such port":"io"}`)
}

// PHP runs no destructor after a fatal error: a connection, a listener and
// a gRPC stream of the thread stayed open for as long as the server ran.
func TestAFatalErrorLeavesNothingOpen(t *testing.T) {
	needsMemoryLimit(t)
	ended := make(chan struct{})
	upstream := grpc.NewServer(grpc.ForceServerCodecV2(bytesCodec{}), grpc.UnknownServiceHandler(func(_ any, stream grpc.ServerStream) error {
		<-stream.Context().Done()
		close(ended)
		return nil
	}))
	listen := func() net.Listener {
		lis, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		return lis
	}
	streams, conns := listen(), listen()
	go func() { _ = upstream.Serve(streams) }()
	t.Cleanup(upstream.Stop)
	defer conns.Close()

	s := serveOnOneThread(t, "testdata/net-waits/server.php")
	go func() { _, _ = s.fetch("/fatal?addr=" + conns.Addr().String() + "&grpc=" + streams.Addr().String()) }()
	conn, err := conns.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	r := bufio.NewReader(conn)
	line, err := r.ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	listener := strings.TrimSpace(line)
	if _, err := io.WriteString(conn, "end\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.ReadByte(); err != io.EOF {
		t.Errorf("the connection: %v, want its end", err)
	}
	waitUntil(t, "the listener is closed", func() bool {
		c, err := net.Dial("tcp", listener)
		if err == nil {
			c.Close()
		}
		return err != nil
	})
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Error("the gRPC stream is still open")
	}
}
