package grpcserver

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	reflectionv1 "google.golang.org/grpc/reflection/grpc_reflection_v1"
	"google.golang.org/grpc/status"

	"github.com/cairophp/cairo/internal/wire"
)

// services asks a server, with reflection on or off, for its services by
// reflection.
func services(t *testing.T, php Dispatcher, on bool) ([]string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	call, err := reflectionv1.NewServerReflectionClient(dial(t, php, on)).ServerReflectionInfo(ctx)
	if err != nil {
		return nil, err
	}
	ask := &reflectionv1.ServerReflectionRequest{MessageRequest: &reflectionv1.ServerReflectionRequest_ListServices{}}
	// A call that the server has ended by now fails the send with io.EOF,
	// and Recv has the status.
	_ = call.Send(ask)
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

// Reflection describes every service and message of the app to whoever
// reaches the port: a server answers it only when its declaration says so.
func TestReflectionIsTheAppsChoice(t *testing.T) {
	php := &replier{ended: make(chan error, 1)}
	if names, err := services(t, php, false); status.Code(err) != codes.Unimplemented {
		t.Errorf("a server that declared no reflection answered %v, %v; want UNIMPLEMENTED", names, err)
	}
	names, err := services(t, php, true)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, name := range names {
		found = found || name == "helloworld.Greeter"
	}
	if !found {
		t.Errorf("reflection lists %v, without the app's service", names)
	}
}

// holder is a PHP whose handlers all wait until the test lets them go.
type holder struct {
	open, most, all atomic.Int32
	release         chan struct{}
}

func (p *holder) Dispatch(ctx context.Context, _ wire.Event) ([]byte, []byte, error) {
	p.all.Add(1)
	now := p.open.Add(1)
	for most := p.most.Load(); now > most && !p.most.CompareAndSwap(most, now); most = p.most.Load() {
	}
	select {
	case <-p.release:
	case <-ctx.Done():
	}
	p.open.Add(-1)
	return []byte{1, 0, 0, 0, 0}, nil, nil // OK
}

// One connection has maxStreams calls open at most: the calls beyond that
// wait in the client, and PHP has a fiber for none of them.
func TestCallsOfOneConnectionAreLimited(t *testing.T) {
	const calls = maxStreams + 30
	php := &holder{release: make(chan struct{})}
	conn := dial(t, php, false)
	var wg sync.WaitGroup
	for range calls {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = drain(countUp(t, conn)) // opening waits for a place
		}()
	}
	for deadline := time.Now().Add(20 * time.Second); php.open.Load() < maxStreams; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%d calls reached PHP, want %d", php.open.Load(), maxStreams)
		}
	}
	close(php.release)
	wg.Wait()
	if all, most := php.all.Load(), php.most.Load(); all != calls || most != maxStreams {
		t.Errorf("%d calls reached PHP, %d of them at once; want %d and %d", all, most, calls, maxStreams)
	}
}
