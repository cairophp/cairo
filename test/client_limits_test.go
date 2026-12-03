package test

import (
	"context"
	"encoding/json"
	"net/http"
	"os/exec"
	"slices"
	"testing"
	"time"

	"github.com/coder/websocket"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	reflectionv1 "google.golang.org/grpc/reflection/grpc_reflection_v1"
	"google.golang.org/grpc/status"
)

// What a server takes from one client, and tells it, without the app
// having said so: the tests of the limits that are there by default.

// reflected asks the gRPC server at conn for its services by reflection.
func reflected(t *testing.T, conn *grpc.ClientConn) ([]string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	call, err := reflectionv1.NewServerReflectionClient(conn).ServerReflectionInfo(ctx)
	if err != nil {
		return nil, err
	}
	// A call that the server has ended by now fails the send with io.EOF,
	// and Recv has the status.
	_ = call.Send(&reflectionv1.ServerReflectionRequest{MessageRequest: &reflectionv1.ServerReflectionRequest_ListServices{}})
	answer, err := call.Recv()
	if err != nil {
		return nil, err
	}
	var names []string
	for _, s := range answer.GetListServicesResponse().GetService() {
		names = append(names, s.GetName())
	}
	return names, nil
}

// A gRPC server describes its services to a client that asks only when
// its declaration has reflection().
func TestGRPCReflectionIsDeclared(t *testing.T) {
	if names, err := reflected(t, dial(t)); status.Code(err) != codes.Unimplemented {
		t.Errorf("a server without reflection() answered %v, %v; want UNIMPLEMENTED", names, err)
	}
	conn, _ := startKinds(t)
	names, err := reflected(t, conn)
	if err != nil || !slices.Contains(names, "kinds.Kinds") {
		t.Errorf("a server with reflection() lists %v (%v), want kinds.Kinds among them", names, err)
	}
}

// A WebSocket's text message that is not UTF-8 ends the socket with the
// protocol's status for it, and PHP's receive() never returns it.
func TestWebSocketTextIsUTF8(t *testing.T) {
	addr, _ := runWebSocket(t)
	conn := openSocket(t, addr, "/echo", nil)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := conn.Write(ctx, websocket.MessageText, []byte("text \xff\xfe")); err != nil {
		t.Fatal(err)
	}
	if got, err := next(conn); websocket.CloseStatus(err) != websocket.StatusInvalidFramePayloadData {
		t.Errorf("after a text that is not UTF-8: %q, %v; want the status %d", got, err, websocket.StatusInvalidFramePayloadData)
	}
	if note := noted(t, addr, "echo"); note != "the client closed" {
		t.Errorf("the handler noted %q", note)
	}

	// A message is one string of a PHP thread: a handler cannot ask for
	// more than 1 GiB of one.
	ws, resp, err := websocket.Dial(ctx, "ws://"+addr+"/echo?max=2147483648", nil)
	if err == nil {
		_ = ws.CloseNow()
		t.Fatal("a socket opened whose messages may have 2 GiB")
	}
	if resp == nil || resp.StatusCode != http.StatusInternalServerError {
		t.Errorf("the handshake of a handler that asks for 2 GiB: %v", err)
	}
}

// A hub takes a number of subscribers and no more, and one that the app
// gave no limit takes 10,000.
func TestMercureSubscriberLimit(t *testing.T) {
	base, _ := runMercure(t, "MERCURE_LIMIT=2")
	subscribe(t, base, match(newsTopic), "")
	subscribe(t, base, match(newsTopic), "")
	resp, err := http.Get(base + "/.well-known/mercure?" + match(newsTopic))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Errorf("the third subscriber of a hub that takes two: status %d, want 429", resp.StatusCode)
	}

	out, err := exec.Command(cairoBin, "php", "-r",
		`echo json_encode((new Cairo\App())->http('127.0.0.1:0')->mercure()->anonymous()->spec());`).Output()
	var spec struct {
		Total int `json:"max_subscriptions"`
	}
	if err != nil || json.Unmarshal(out, &spec) != nil || spec.Total != 10000 {
		t.Errorf("a hub without limits() declares %s (%v), want max_subscriptions 10000", out, err)
	}
}
