package test

import (
	"context"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/dynamicpb"

	"github.com/cairophp/cairo/internal/grpcserver"
)

// The services of test/testdata/grpc-service, whose two .proto files have
// one name.
var serviceProtos = []string{"testdata/grpc-service/orders/service.proto", "testdata/grpc-service/stock/service.proto"}

// serviceCode has `cairo gen` write the classes of serviceProtos and of the
// file that both import.
func serviceCode(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if out, err := exec.Command(cairoBin, append([]string{"gen", "--out", dir, "testdata/grpc-service/orders/money.proto"}, serviceProtos...)...).CombinedOutput(); err != nil {
		t.Fatalf("cairo gen: %v\n%s", err, out)
	}
	return dir
}

// serviceClient calls the services as a client that has only the .proto files.
type serviceClient struct {
	t       *testing.T
	conn    *grpc.ClientConn
	methods map[string]protoreflect.MethodDescriptor // by "/service/method"
}

func startServices(t *testing.T, file string, env ...string) serviceClient {
	t.Helper()
	addr := freeAddr()
	serveArgsIn(t, "", addr, []string{file, "--threads", "1", "--offload-threads", "1"}, append(env, "CAIRO_GRPC="+addr)...)
	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	files, err := grpcserver.CompileProtos(serviceProtos)
	if err != nil {
		t.Fatal(err)
	}
	c := serviceClient{t: t, conn: conn, methods: map[string]protoreflect.MethodDescriptor{}}
	for _, name := range []protoreflect.FullName{"orders.v1.Orders", "stock.v1.Stock"} {
		d, err := files.FindDescriptorByName(name)
		if err != nil {
			t.Fatal(err)
		}
		ms := d.(protoreflect.ServiceDescriptor).Methods()
		for i := range ms.Len() {
			c.methods["/"+string(name)+"/"+string(ms.Get(i).Name())] = ms.Get(i)
		}
	}
	return c
}

// call sends the messages in (protojson) and returns the replies, or the
// error in their place.
func (c serviceClient) call(method string, in ...string) string {
	c.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	m := c.methods[method]
	call, err := c.conn.NewStream(ctx, &grpc.StreamDesc{ClientStreams: true, ServerStreams: true}, method)
	if err != nil {
		return err.Error()
	}
	for _, text := range in {
		msg := dynamicpb.NewMessage(m.Input())
		if err := protojson.Unmarshal([]byte(text), msg); err != nil {
			c.t.Fatal(err)
		}
		if err := call.SendMsg(msg); err != nil {
			break // RecvMsg has the status
		}
	}
	_ = call.CloseSend()
	var replies []string
	for {
		msg := dynamicpb.NewMessage(m.Output())
		if err := call.RecvMsg(msg); err != nil {
			if err.Error() != "EOF" {
				return err.Error()
			}
			return strings.Join(replies, " | ")
		}
		var fields []string
		msg.Range(func(f protoreflect.FieldDescriptor, v protoreflect.Value) bool {
			fields = append(fields, string(f.Name())+"="+v.String())
			return true
		})
		slices.Sort(fields)
		replies = append(replies, strings.Join(fields, " "))
	}
}

func (c serviceClient) want(method, want string, in ...string) {
	c.t.Helper()
	if got := c.call(method, in...); got != want {
		c.t.Errorf("%s: %q, want %q", method, got, want)
	}
}

// A class that implements a generated interface is all a server needs of a
// service: its name, its messages and the compiled .proto file are in the
// generated code. Two services whose .proto files have one name, in each
// concurrency mode.
func TestGRPCServicesByClass(t *testing.T) {
	gen := serviceCode(t)
	for _, mode := range []string{"fibers", "isolated", "classic"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			c := startServices(t, "testdata/grpc-service/server.php", "CAIRO_GEN="+gen, "CAIRO_MODE="+mode, "CAIRO_CASE=classes", "CAIRO_REFLECTION=1")
			c.want("/orders.v1.Orders/Get", "id=order 7 price=cents:250", `{"id":"7","price":{"cents":"250"}}`)
			c.want("/orders.v1.Orders/Watch", "id=a/1 | id=a/2", `{"id":"a"}`)
			c.want("/orders.v1.Orders/Import", `id=Orders\V1\Order a, Orders\V1\Order b`, `{"id":"a"}`, `{"id":"b"}`)
			c.want("/stock.v1.Stock/Find", "left=3 sku=x", `{"sku":"x"}`)
			c.want("/stock.v1.Stock/Count", `left=3 sku=Stock\V1\Item x`, `{"sku":"x"}`)
			names, err := reflected(t, c.conn)
			if err != nil || !slices.Contains(names, "orders.v1.Orders") || !slices.Contains(names, "stock.v1.Stock") {
				t.Errorf("reflection lists %v, %v", names, err)
			}
		})
	}
}

// One class may serve two services, each registered by its interface, and a
// service of a .proto file that is named stands beside one of a class.
func TestGRPCServicesOfOneClassAndByName(t *testing.T) {
	gen := serviceCode(t)
	c := startServices(t, "testdata/grpc-service/server.php", "CAIRO_GEN="+gen, "CAIRO_CASE=one class")
	c.want("/orders.v1.Orders/Get", "id=order 7", `{"id":"7"}`)
	c.want("/orders.v1.Orders/Import", `id=Orders\V1\Order a`, `{"id":"a"}`)
	c.want("/stock.v1.Stock/Find", "left=7 sku=shop x", `{"sku":"x"}`)
	c.want("/stock.v1.Stock/Count", `left=7 sku=Stock\V1\Item x`, `{"sku":"x"}`)

	c = startServices(t, "testdata/grpc-service/server.php", "CAIRO_GEN="+gen, "CAIRO_CASE=by name")
	c.want("/orders.v1.Orders/Get", "id=plain 7", `{"id":"7"}`)
	c.want("/stock.v1.Stock/Find", "left=3 sku=x", `{"sku":"x"}`)
}

// 50 calls that each wait a second overlap on one PHP thread.
func TestGRPCServiceByClassWaitsInItsFiber(t *testing.T) {
	c := startServices(t, "testdata/grpc-service/server.php", "CAIRO_GEN="+serviceCode(t), "CAIRO_CASE=classes")
	start := time.Now()
	var wg sync.WaitGroup
	for range 50 {
		wg.Go(func() { c.want("/stock.v1.Stock/Find", "left=3 sku=x", `{"sku":"x","left":1}`) })
	}
	wg.Wait()
	if took := time.Since(start); took > 3*time.Second {
		t.Errorf("50 calls of 1 s took %v on one thread", took)
	}
}

// The code of an older `cairo gen`, which has the streamed messages on the
// interface and no attribute, goes on working with the service's name, and
// its class alone is refused with what to do.
func TestGRPCServiceOfOlderGeneratedCode(t *testing.T) {
	c := startServices(t, "testdata/grpc-service/old/server.php")
	c.want("/orders.v1.Orders/Get", "id=old 7", `{"id":"7"}`)
	c.want("/orders.v1.Orders/Import", "id=Order a", `{"id":"a"}`)
	if log := refusedStart(t, "testdata/grpc-service/old/server.php", "CAIRO_CASE=alone"); !strings.Contains(log, "Run `cairo gen` again") {
		t.Errorf("the class alone: %s", log)
	}
}

// refusedStart serves file, which must not start, and returns its log as
// PHP wrote it, without the escapes of the log's own quotes.
func refusedStart(t *testing.T, file string, env ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, cairoBin, "serve", file, "--threads", "1")
	cmd.Env = append(append(os.Environ(), "CAIRO_GRPC="+freeAddr()), env...)
	out, err := cmd.CombinedOutput()
	if err == nil || ctx.Err() != nil {
		t.Errorf("%v: the server started (%v)", env, err)
	}
	return strings.ReplaceAll(string(out), `\\`, `\`)
}

// What would fail each call, or serve another class than the one that was
// meant, stops the start and says what to write.
func TestGRPCServiceThatCannotBeServed(t *testing.T) {
	gen := serviceCode(t)
	for name, want := range map[string]string{
		"no class":        "there is no class Ordres",
		"plain":           "Plain implements no interface that `cairo gen` wrote",
		"abstract":        "no object can be made of NotYet",
		"arguments":       "->service(new Stock(...))",
		"two services":    `->service(Orders\V1\OrdersInterface::class, Shop::class)`,
		"other interface": `Orders does not implement Stock\V1\StockInterface`,
		"not generated":   `Cairo\Resettable is not an interface that`,
		"object first":    "give the handler alone",
		"twice":           "The gRPC service orders.v1.Orders is registered twice",
		"twice by name":   "The gRPC service orders.v1.Orders is registered twice",
		"no proto":        "->service(MyService::class)",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if log := refusedStart(t, "testdata/grpc-service/server.php", "CAIRO_GEN="+gen, "CAIRO_CASE="+name); !strings.Contains(log, want) {
				t.Errorf("no %q in: %s", want, log)
			}
		})
	}
}
