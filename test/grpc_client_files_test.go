package test

import (
	"crypto/tls"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/peer"
	"google.golang.org/protobuf/encoding/protowire"
)

// hangingUp is a listener that can end the connections it accepted, as a
// server does that restarts or balances its clients.
type hangingUp struct {
	net.Listener
	mu    sync.Mutex
	conns []net.Conn
}

func (l *hangingUp) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err == nil {
		l.mu.Lock()
		l.conns = append(l.conns, c)
		l.mu.Unlock()
	}
	return c, err
}

func (l *hangingUp) hangUp() {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, c := range l.conns {
		c.Close()
	}
	l.conns = nil
}

// namingItsClient serves gRPC over TLS with the certificate that is in
// shown, asks each client for one, and answers every call with the name on
// the client's.
func namingItsClient(t *testing.T, shown *atomic.Pointer[tls.Certificate]) *hangingUp {
	t.Helper()
	creds := credentials.NewTLS(&tls.Config{
		ClientAuth:     tls.RequireAnyClientCert,
		GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) { return shown.Load(), nil },
	})
	srv := grpc.NewServer(grpc.Creds(creds), grpc.ForceServerCodecV2(bytesCodec{}), grpc.UnknownServiceHandler(func(_ any, stream grpc.ServerStream) error {
		var request []byte
		if err := stream.RecvMsg(&request); err != nil {
			return err
		}
		p, _ := peer.FromContext(stream.Context())
		name := p.AuthInfo.(credentials.TLSInfo).State.PeerCertificates[0].Subject.CommonName
		reply := protowire.AppendString(protowire.AppendTag(nil, 1, protowire.BytesType), name)
		return stream.SendMsg(&reply)
	}))
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	l := &hangingUp{Listener: lis}
	go func() { _ = srv.Serve(l) }()
	t.Cleanup(srv.Stop)
	return l
}

// keyPair is a certificate of the tests as a server shows it.
func keyPair(t *testing.T, certPEM, keyPEM []byte) *tls.Certificate {
	t.Helper()
	pair, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		t.Fatal(err)
	}
	return &pair
}

// A gRPC client keeps its connection for the life of the server, and the
// files its TLS options name are renewed meanwhile: each handshake of the
// connection shows the certificate that the files hold then, and checks the
// server against the authorities that the file holds then.
func TestAGRPCClientReadsItsFilesAtEachHandshake(t *testing.T) {
	dir := t.TempDir()
	firstPEM, firstKey := testCert(t, 1, "localhost")
	secondPEM, secondKey := testCert(t, 2, "localhost")
	var shown atomic.Pointer[tls.Certificate]
	shown.Store(keyPair(t, firstPEM, firstKey))
	upstream := namingItsClient(t, &shown)

	cafile := filepath.Join(dir, "ca.pem")
	trust := func(pem []byte) {
		t.Helper()
		if err := os.WriteFile(cafile+".new", pem, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(cafile+".new", cafile); err != nil {
			t.Fatal(err)
		}
	}
	trust(firstPEM)
	renew := func(serial int64, name string) (cert, key string) {
		certPEM, keyPEM := testCert(t, serial, name)
		return writeCert(t, dir, certPEM, keyPEM)
	}
	cert, key := renew(3, "client-1")

	s := serveOnOneThread(t, "testdata/grpc-client-files/server.php")
	_, port, _ := net.SplitHostPort(upstream.Addr().String())
	path := "/hello?" + url.Values{"target": {"localhost:" + port}, "cafile": {cafile}, "cert": {cert}, "key": {key}}.Encode()
	answers := func(want string) {
		t.Helper()
		var got string
		waitUntil(t, "the call answers "+want, func() bool {
			var err error
			if got, err = s.fetch(path); err != nil {
				t.Fatal(err)
			}
			return got == want
		})
	}
	answers("client-1")

	// The certificate is renewed, and the server ends the connection.
	renew(4, "client-2")
	upstream.hangUp()
	answers("client-2")

	// The server has a certificate of another authority: a client that
	// trusts the old one does not get through, and does once its file
	// names the new one.
	shown.Store(keyPair(t, secondPEM, secondKey))
	upstream.hangUp()
	answers("failed with 14")
	trust(secondPEM)
	answers("client-2")
}
