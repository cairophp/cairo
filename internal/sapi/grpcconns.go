package sapi

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"os"
	"sync"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/connectivity"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"

	"github.com/cairophp/cairo/internal/grpcserver"
	"github.com/cairophp/cairo/internal/telemetry"
)

// The connections of the gRPC clients PHP opens: one for a target and its
// TLS options, kept for the calls that follow.

type grpcConnKey struct {
	target string
	tls    grpcClientTLS
}

// grpcKept is a connection and when a call last asked for it.
type grpcKept struct {
	conn *grpc.ClientConn
	used time.Time
}

const (
	// grpcConnsMax bounds the table: a target can be a value of the app's
	// (a tenant's server), and a connection is sockets and goroutines.
	grpcConnsMax = 1024
	// grpcConnRests is how long ago a connection must have been asked for
	// before the table lets go of it: a call that has just been given the
	// connection is on its way to use it.
	grpcConnRests = time.Minute
)

var (
	grpcConnsMu sync.Mutex
	grpcConns   = map[grpcConnKey]*grpcKept{}
)

func grpcConn(target string, o grpcClientTLS) (*grpc.ClientConn, error) {
	key := grpcConnKey{target, o}
	grpcConnsMu.Lock()
	defer grpcConnsMu.Unlock()
	now := time.Now()
	if k, ok := grpcConns[key]; ok {
		k.used = now
		return k.conn, nil
	}
	if len(grpcConns) >= grpcConnsMax && grpcDropIdle(now) == 0 {
		return nil, fmt.Errorf("%d gRPC client connections are in use, which is the most a server keeps", grpcConnsMax)
	}
	creds, err := grpcCredentials(o)
	if err != nil {
		return nil, err
	}
	// Requests and replies are frames: the bytes grpcserver.Message made
	// and reads.
	frames := grpc.WithDefaultCallOptions(grpc.ForceCodecV2(grpcserver.NewCodec()))
	opts := append([]grpc.DialOption{grpc.WithTransportCredentials(creds), frames}, telemetry.GRPCClient()...)
	c, err := grpc.NewClient(target, opts...)
	if err != nil {
		return nil, err
	}
	grpcConns[key] = &grpcKept{c, now}
	return c, nil
}

// grpcDropIdle closes the connections that no call uses, and says how
// many: gRPC calls a connection idle once it had no call for half an hour
// (and before its first), so one that is idle and was not asked for just
// now has no call under way and none on its way.
func grpcDropIdle(now time.Time) int {
	n := 0
	for key, k := range grpcConns {
		if k.conn.GetState() == connectivity.Idle && now.Sub(k.used) > grpcConnRests {
			k.conn.Close()
			delete(grpcConns, key)
			n++
		}
	}
	return n
}

func grpcCredentials(o grpcClientTLS) (credentials.TransportCredentials, error) {
	if !o.Enabled {
		return insecure.NewCredentials(), nil
	}
	cfg, err := grpcTLSConfig(o)
	if err != nil {
		return nil, err
	}
	first := credentials.NewTLS(cfg)
	if o.CAFile == "" && o.Cert == "" {
		return first, nil
	}
	return &grpcFreshTLS{first, o}, nil
}

// grpcTLSConfig reads the files that a client's TLS options name: the
// authorities it trusts and the certificate it shows.
func grpcTLSConfig(o grpcClientTLS) (*tls.Config, error) {
	cfg := &tls.Config{ServerName: o.ServerName, InsecureSkipVerify: !o.Verify}
	if o.CAFile != "" {
		pem, err := os.ReadFile(o.CAFile)
		if err != nil {
			return nil, fmt.Errorf("cafile: %w", err)
		}
		cfg.RootCAs = x509.NewCertPool()
		if !cfg.RootCAs.AppendCertsFromPEM(pem) {
			return nil, errors.New("cafile holds no PEM certificates")
		}
	}
	if o.Cert != "" {
		k := o.Key
		if k == "" {
			k = o.Cert
		}
		cert, err := tls.LoadX509KeyPair(o.Cert, k)
		if err != nil {
			return nil, fmt.Errorf("client certificate: %w", err)
		}
		cfg.Certificates = []tls.Certificate{cert}
	}
	return cfg, nil
}

// grpcFreshTLS is the TLS of a client whose options name files. A
// connection lives as long as the process and makes its handshake again
// whenever the server's side ended the one before, so the files are read
// for each handshake: a certificate that was renewed and an authority that
// was replaced are the next handshake's. The checking is Go's own, on a
// config made for that handshake. What the credentials say of themselves
// is the first read's.
type grpcFreshTLS struct {
	credentials.TransportCredentials
	o grpcClientTLS
}

func (c *grpcFreshTLS) ClientHandshake(ctx context.Context, authority string, raw net.Conn) (net.Conn, credentials.AuthInfo, error) {
	cfg, err := grpcTLSConfig(c.o)
	if err != nil {
		return nil, nil, err
	}
	return credentials.NewTLS(cfg).ClientHandshake(ctx, authority, raw)
}

func (c *grpcFreshTLS) Clone() credentials.TransportCredentials {
	return &grpcFreshTLS{c.TransportCredentials.Clone(), c.o}
}
