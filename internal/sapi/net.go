package sapi

import (
	"bufio"
	"cmp"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cairophp/cairo/internal/core"
)

// Cairo\Net: connections, listeners and DNS from Go's net package. PHP holds
// ids; the sockets live here. Each call is a Go operation (core.RegisterOp), so in a
// request fiber only the fiber waits, and the request's deadline interrupts
// a blocked read, write or accept.

type netConn struct {
	conn    net.Conn
	reading turn
	r       netReader // of whoever has the turn
	writing turn
	gone    atomic.Bool // see cut()
	release func()
}

type netListener struct {
	ln        net.Listener
	raw       deadliner // the TCP or unix listener, for accept deadlines
	accepting turn
	release   func()
}

var (
	netConns     sync.Map // int64 -> *netConn
	netListeners sync.Map // int64 -> *netListener
	netPackets   sync.Map // int64 -> *netPacket
	netNextID    atomic.Int64
)

type netRequest struct {
	ID      int64       `json:"id"`
	Owner   uint64      `json:"owner"` // of what is opened: see owned.go
	Network string      `json:"network"`
	Address string      `json:"address"`
	Timeout float64     `json:"timeout"` // seconds, 0 for none
	TLS     *tlsOptions `json:"tls"`
	Cert    string      `json:"cert"` // listen("tls"): server certificate (and key)
	Key     string      `json:"key"`
	Max     int         `json:"max"`
	Mode    string      `json:"mode"` // read: "some", "exact", "line"
	EOL     string      `json:"eol"`
	Data    []byte      `json:"data"`
	Kind    string      `json:"kind"` // lookup: host, ip4, ip6, addr, mx, txt, srv, cname, ns
	Name    string      `json:"name"`
	Service string      `json:"service"`
	Proto   string      `json:"proto"`
	Server  string      `json:"server"` // lookup: a DNS server ("host:port") instead of the system's
}

func init() {
	registerPHP("net.php")
	for name, fn := range map[string]func(context.Context, netRequest) map[string]any{
		"net.dial":         netDial,
		"net.listen":       netListen,
		"net.listenPacket": netListenPacket,
		"net.accept":       netAccept,
		"net.read":         netRead,
		"net.write":        netWrite,
		"net.readFrom":     netReadFrom,
		"net.writeTo":      netWriteTo,
		"net.close":        netClose,
		"net.lookup":       netLookup,
	} {
		registerAnswering(core.RegisterTakingOp, name, fn)
	}
}

func netFail(kind string, err error) map[string]any {
	return map[string]any{"ok": false, "kind": kind, "error": err.Error()}
}

// netErr classifies an I/O error for PHP: timeout, closed or io.
func netErr(err error) map[string]any {
	var ne net.Error
	switch {
	case errors.As(err, &ne) && ne.Timeout(), errors.Is(err, os.ErrDeadlineExceeded):
		return netFail("timeout", err)
	case errors.Is(err, net.ErrClosed):
		return netFail("closed", err)
	default:
		return netFail("io", err)
	}
}

// netBuffered is what a connection reads ahead for readLine(), bufio's own
// default: a connection is often made for one exchange, and the 64 KiB it
// had were 14 µs of each one to allocate and wipe. A read of that many
// bytes or more goes around the buffer, straight into its own memory.
const netBuffered = 4096

// netOwn keeps v, which PHP opened, under a new id until net.close or the
// end of the PHP request that owns it. False, with c closed, when that
// request is over already.
func netOwn(all *sync.Map, owner uint64, v any, release *func(), c io.Closer) (id int64, ok bool) {
	id = netNextID.Add(1)
	all.Store(id, v)
	*release, ok = own(owner, func() {
		all.Delete(id)
		_ = c.Close()
	})
	return id, ok
}

func addConn(owner uint64, c net.Conn) map[string]any {
	nc := &netConn{conn: c, reading: newTurn(), writing: newTurn()}
	nc.r.buf = bufio.NewReaderSize(c, netBuffered)
	id, ok := netOwn(&netConns, owner, nc, &nc.release, c)
	if !ok {
		return netFail("closed", net.ErrClosed)
	}
	return map[string]any{"ok": true, "id": id, "local": c.LocalAddr().String(), "remote": c.RemoteAddr().String()}
}

func netDial(ctx context.Context, req netRequest) map[string]any {
	if d := netTimeout(req.Timeout); d > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, d)
		defer cancel()
	}
	network := req.Network
	if network == "tls" {
		host, _, err := net.SplitHostPort(req.Address)
		if err != nil {
			return netFail("dial", err)
		}
		o := tlsOptions{VerifyPeer: true, VerifyPeerName: true}
		if req.TLS != nil {
			o = *req.TLS
		}
		cfg, err := o.config(host)
		if err != nil {
			return netFail("tls", err)
		}
		c, err := (&tls.Dialer{Config: cfg}).DialContext(ctx, "tcp", req.Address)
		if err != nil {
			if ctx.Err() != nil {
				return netFail("timeout", err)
			}
			if strings.Contains(err.Error(), "tls:") || strings.Contains(err.Error(), "x509:") {
				return netFail("tls", err)
			}
			return netFail("dial", err)
		}
		return addConn(req.Owner, c)
	}
	var d net.Dialer
	c, err := d.DialContext(ctx, network, req.Address)
	if err != nil {
		if ctx.Err() != nil {
			return netFail("timeout", err)
		}
		return netFail("dial", err)
	}
	return addConn(req.Owner, c)
}

func netListen(_ context.Context, req netRequest) map[string]any {
	network := req.Network
	var config *tls.Config
	if network == "tls" {
		cert, err := tls.LoadX509KeyPair(req.Cert, cmp.Or(req.Key, req.Cert))
		if err != nil {
			return netFail("tls", err)
		}
		network, config = "tcp", &tls.Config{Certificates: []tls.Certificate{cert}}
	}
	ln, err := net.Listen(network, req.Address)
	if err != nil {
		return netFail("listen", err)
	}
	l := &netListener{ln: ln, raw: deadlineNop{}, accepting: newTurn()}
	if d, ok := ln.(deadliner); ok {
		l.raw = d
	}
	if config != nil {
		l.ln = tls.NewListener(ln, config)
	}
	id, ok := netOwn(&netListeners, req.Owner, l, &l.release, ln)
	if !ok {
		return netFail("closed", net.ErrClosed)
	}
	return map[string]any{"ok": true, "id": id, "address": ln.Addr().String()}
}

type deadliner interface{ SetDeadline(time.Time) error }

func netAccept(ctx context.Context, req netRequest) map[string]any {
	v, ok := netListeners.Load(req.ID)
	if !ok {
		return netFail("closed", net.ErrClosed)
	}
	l := v.(*netListener)
	var c net.Conn
	err := l.accepting.wait(ctx, netDeadline(req.Timeout), l.raw.SetDeadline, func() (err error) {
		c, err = l.ln.Accept()
		return err
	})
	if err != nil {
		return netErr(err)
	}
	return addConn(req.Owner, c)
}

type deadlineNop struct{}

func (deadlineNop) SetDeadline(time.Time) error { return nil }

// cut closes a connection whose read or write the request's context ended.
// Its question is still open, or half a message is on its way: whoever uses
// the Conn after would take the late answer for their own. Its next use
// fails as closed, also where bytes of it had been read ahead.
func (nc *netConn) cut() {
	nc.gone.Store(true)
	_ = nc.conn.Close()
}

// wait runs fn, which reads or writes, in turn t of the connection, and
// cuts the connection when ctx ended it.
func (nc *netConn) wait(ctx context.Context, t turn, timeout float64, set func(time.Time) error, fn func() error) error {
	err := t.wait(ctx, netDeadline(timeout), set, func() error {
		if nc.gone.Load() {
			return net.ErrClosed
		}
		return fn()
	})
	if err != nil && ctx.Err() != nil {
		nc.cut()
	}
	return err
}

func loadConn(id int64) (*netConn, bool) {
	v, ok := netConns.Load(id)
	if !ok {
		return nil, false
	}
	return v.(*netConn), true
}

func netWrite(ctx context.Context, req netRequest) map[string]any {
	nc, ok := loadConn(req.ID)
	if !ok {
		return netFail("closed", net.ErrClosed)
	}
	var n int
	err := nc.wait(ctx, nc.writing, req.Timeout, nc.conn.SetWriteDeadline, func() (err error) {
		n, err = nc.conn.Write(req.Data)
		return err
	})
	if err != nil {
		return netErr(err)
	}
	return map[string]any{"ok": true, "written": n}
}

// netClose closes a connection, listener or packet connection; mode "write"
// only shuts down the writing side of a connection.
func netClose(_ context.Context, req netRequest) map[string]any {
	if v, ok := netConns.Load(req.ID); ok {
		nc := v.(*netConn)
		if req.Mode == "write" {
			type closeWriter interface{ CloseWrite() error }
			if cw, ok := nc.conn.(closeWriter); ok {
				if err := cw.CloseWrite(); err != nil {
					return netErr(err)
				}
			}
			return map[string]any{"ok": true}
		}
		netConns.Delete(req.ID)
		nc.release()
		_ = nc.conn.Close()
	}
	if v, ok := netListeners.LoadAndDelete(req.ID); ok {
		l := v.(*netListener)
		l.release()
		_ = l.ln.Close()
	}
	if v, ok := netPackets.LoadAndDelete(req.ID); ok {
		p := v.(*netPacket)
		p.release()
		_ = p.Close()
	}
	return map[string]any{"ok": true}
}

func netLookup(ctx context.Context, req netRequest) map[string]any {
	r := net.DefaultResolver
	if req.Server != "" {
		server := req.Server
		r = &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, network, server)
		}}
	}
	if d := netTimeout(req.Timeout); d > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, d)
		defer cancel()
	}
	var out any
	var err error
	switch req.Kind {
	case "host":
		out, err = r.LookupHost(ctx, req.Name)
	case "ip4", "ip6", "ip":
		var ips []net.IP
		ips, err = r.LookupIP(ctx, req.Kind, req.Name)
		list := []string{}
		for _, ip := range ips {
			list = append(list, ip.String())
		}
		out = list
	case "addr":
		out, err = r.LookupAddr(ctx, req.Name)
	case "cname":
		out, err = r.LookupCNAME(ctx, req.Name)
	case "txt":
		out, err = r.LookupTXT(ctx, req.Name)
	case "mx":
		var mx []*net.MX
		mx, err = r.LookupMX(ctx, req.Name)
		list := []map[string]any{}
		for _, m := range mx {
			list = append(list, map[string]any{"host": m.Host, "pref": m.Pref})
		}
		out = list
	case "ns":
		var ns []*net.NS
		ns, err = r.LookupNS(ctx, req.Name)
		list := []string{}
		for _, n := range ns {
			list = append(list, n.Host)
		}
		out = list
	case "srv":
		var srv []*net.SRV
		var cname string
		cname, srv, err = r.LookupSRV(ctx, req.Service, req.Proto, req.Name)
		list := []map[string]any{}
		for _, s := range srv {
			list = append(list, map[string]any{"target": s.Target, "port": s.Port, "priority": s.Priority, "weight": s.Weight})
		}
		out = map[string]any{"cname": cname, "records": list}
	default:
		return netFail("lookup", errors.New("unknown lookup "+req.Kind))
	}
	if err != nil {
		var dnsErr *net.DNSError
		if errors.As(err, &dnsErr) && dnsErr.IsNotFound {
			return netFail("not_found", err)
		}
		if ctx.Err() != nil {
			return netFail("timeout", err)
		}
		return netFail("lookup", err)
	}
	return map[string]any{"ok": true, "result": out}
}
