package test

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bufbuild/protocompile"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/dynamicpb"
)

// greeterService is the Greeter of examples/greeter/proto/helloworld.proto.
func greeterService(t *testing.T) protoreflect.ServiceDescriptor {
	t.Helper()
	c := protocompile.Compiler{Resolver: protocompile.WithStandardImports(&protocompile.SourceResolver{
		ImportPaths: []string{"../examples/greeter/proto"},
	})}
	files, err := c.Compile(context.Background(), "helloworld.proto")
	if err != nil {
		t.Fatal(err)
	}
	return files[0].Services().ByName("Greeter")
}

// backendSecret is in every status text of the backend below: what a caller
// of the gateway must never read.
const backendSecret = "users@10.9.8.7"

// backend is a Greeter in Go that the gateway calls. It greets "Cairo", has
// nobody called "nobody", and fails every other call with a status code of
// its own making, a new one each time.
type backend struct {
	svc   protoreflect.ServiceDescriptor
	calls atomic.Uint32
}

func (b *backend) serve(_ any, ss grpc.ServerStream) error {
	full, _ := grpc.MethodFromServerStream(ss)
	md := b.svc.Methods().ByName(protoreflect.Name(full[strings.LastIndex(full, "/")+1:]))
	if md == nil {
		return status.Error(codes.Unimplemented, full)
	}
	in := dynamicpb.NewMessage(md.Input())
	if err := ss.RecvMsg(in); err != nil {
		return err
	}
	name := in.Get(md.Input().Fields().ByName("name")).String()
	switch {
	case name == "nobody":
		return status.Error(codes.NotFound, "no row for nobody in "+backendSecret)
	case name != "Cairo":
		return status.Error(codes.Code(1000+b.calls.Add(1)), "cannot ask "+backendSecret)
	}
	if err := ss.SendMsg(msg(md.Output(), map[string]any{"message": "Hello Cairo, from the backend"})); err != nil {
		return err
	}
	if md.IsStreamingServer() {
		return status.Error(codes.Code(1000+b.calls.Add(1)), "the stream of "+backendSecret+" broke")
	}
	return nil
}

// A gRPC handler that calls another server answers its own caller with the
// statuses it throws itself. What its call to the other server ended with
// (the other server's code and text, or the address it could not reach) is
// for the log: uncaught, it ends the call with INTERNAL. And the calls are
// counted under gRPC's own codes, whatever number the other server made up.
func TestGRPCGatewayKeepsTheBackendsStatus(t *testing.T) {
	svc := greeterService(t)
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	behind := grpc.NewServer(grpc.UnknownServiceHandler((&backend{svc: svc}).serve))
	go func() { _ = behind.Serve(lis) }()
	t.Cleanup(behind.Stop)

	grpcAt, ops := freeAddr(), freeAddr()
	var log syncBuffer
	cmd := exec.Command(cairoBin, "serve", "../examples/gateway/server.php", "--threads", "1")
	cmd.Env = append(os.Environ(), "BACKEND="+lis.Addr().String(), "CAIRO_GRPC="+grpcAt, "CAIRO_OPS="+ops)
	cmd.Stdout, cmd.Stderr = &log, &log
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if t.Failed() {
			t.Logf("the server's log:\n%s", log.String())
		}
	}()
	exited := make(chan struct{})
	go func() { _ = cmd.Wait(); close(exited) }()
	t.Cleanup(func() {
		_ = cmd.Process.Signal(os.Interrupt)
		<-exited
	})
	for _, addr := range []string{grpcAt, ops} {
		if err := waitFor(addr, 10*time.Second); err != nil {
			t.Fatalf("%v\n%s", err, log.String())
		}
	}
	conn, err := grpc.NewClient(grpcAt, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	g := &greeter{conn: conn, svc: svc}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// internal is how a call ends that the gateway did not choose a status for.
	internal := func(what string, err error) {
		t.Helper()
		if st := status.Convert(err); st.Code() != codes.Internal || st.Message() != "internal error" {
			t.Errorf("%s: %v, want INTERNAL and nothing of the backend's", what, err)
		}
	}
	if reply, err := g.call(ctx, "SayHello", map[string]any{"name": "Cairo"}); err != nil || replyText(reply) != "Hello Cairo, from the backend" {
		t.Fatalf("SayHello: %v %v\n%s", reply, err, log.String())
	}
	_, err = g.call(ctx, "SayHello", map[string]any{"name": "nobody"})
	if st := status.Convert(err); st.Code() != codes.NotFound || st.Message() != "nobody is called nobody" {
		t.Errorf("the status the handler threw: %v", err)
	}
	for i := 0; i < 3; i++ {
		_, err = g.call(ctx, "SayHello", map[string]any{"name": "anyone"})
		internal("a code of the backend's making", err)
	}

	cs, md := g.stream(ctx, t, "CountUp")
	if err := cs.SendMsg(msg(md.Input(), map[string]any{"name": "Cairo"})); err != nil {
		t.Fatal(err)
	}
	_ = cs.CloseSend()
	reply := dynamicpb.NewMessage(md.Output())
	if err := cs.RecvMsg(reply); err != nil || replyText(reply) != "Hello Cairo, from the backend" {
		t.Errorf("the reply the gateway hands on: %v %v", reply, err)
	}
	internal("a stream of the backend's that broke", cs.RecvMsg(reply))

	// A call that finds the connection to the backend still going down
	// fails with that connection's end, which names no address. Only a
	// call that has to dial fails with the address it could not reach, so
	// the gateway is called until its log has that one.
	behind.Stop()
	down := 0
	waitUntil(t, "the log has "+lis.Addr().String(), func() bool {
		_, err := g.call(ctx, "SayHello", map[string]any{"name": "Cairo"})
		internal("a backend that is down", err)
		down++
		return strings.Contains(log.String(), lis.Addr().String())
	})

	// The log has what the callers did not get. A call is answered before
	// its line is written, so the last one may still be on its way.
	for _, want := range []string{"cannot ask " + backendSecret, "the stream of " + backendSecret + " broke"} {
		waitUntil(t, "the log has "+want, func() bool { return strings.Contains(log.String(), want) })
	}
	resp, err := http.Get("http://" + ops + "/metrics")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	var series []string
	for _, line := range strings.Split(string(body), "\n") {
		if strings.HasPrefix(line, "cairo_grpc_call_duration_seconds_count{") {
			series = append(series, line)
		}
	}
	want := []string{
		`cairo_grpc_call_duration_seconds_count{code="Internal",method="helloworld.Greeter/CountUp"} 1`,
		fmt.Sprintf(`cairo_grpc_call_duration_seconds_count{code="Internal",method="helloworld.Greeter/SayHello"} %d`, 3+down),
		`cairo_grpc_call_duration_seconds_count{code="NotFound",method="helloworld.Greeter/SayHello"} 1`,
		`cairo_grpc_call_duration_seconds_count{code="OK",method="helloworld.Greeter/SayHello"} 1`,
	}
	if strings.Join(series, "\n") != strings.Join(want, "\n") {
		t.Errorf("the gRPC calls are counted as\n%s\nwant\n%s", strings.Join(series, "\n"), strings.Join(want, "\n"))
	}
}
