package sapi

import (
	"context"
	"net"
	"net/netip"
	"strings"
)

// netPacket is a datagram socket, on the network it was made with: what its
// local address says of that is no more than "udp".
type netPacket struct {
	net.PacketConn
	network string
	reading turn
	writing turn
	release func()
}

func netListenPacket(_ context.Context, req netRequest) map[string]any {
	pc, err := net.ListenPacket(req.Network, req.Address)
	if err != nil {
		return netFail("listen", err)
	}
	p := &netPacket{PacketConn: pc, network: req.Network, reading: newTurn(), writing: newTurn()}
	id, ok := netOwn(&netPackets, req.Owner, p, &p.release, pc)
	if !ok {
		return netFail("closed", net.ErrClosed)
	}
	return map[string]any{"ok": true, "id": id, "address": pc.LocalAddr().String()}
}

func loadPacket(id int64) (*netPacket, bool) {
	v, ok := netPackets.Load(id)
	if !ok {
		return nil, false
	}
	return v.(*netPacket), true
}

func netReadFrom(ctx context.Context, req netRequest) map[string]any {
	p, ok := loadPacket(req.ID)
	if !ok {
		return netFail("closed", net.ErrClosed)
	}
	if req.Max <= 0 {
		req.Max = 64 * 1024
	}
	if req.Max > netMaxRead {
		return netFail("io", errReadTooLong)
	}
	buf := make([]byte, req.Max)
	var n int
	var from net.Addr
	err := p.reading.wait(ctx, netDeadline(req.Timeout), p.SetReadDeadline, func() (err error) {
		n, from, err = p.ReadFrom(buf)
		return err
	})
	if err != nil {
		return netErr(err)
	}
	// A unix datagram from a socket with no name has no sender to tell of.
	sender := ""
	if from != nil {
		sender = from.String()
	}
	return map[string]any{"ok": true, "data": buf[:n], "from": sender}
}

func netWriteTo(ctx context.Context, req netRequest) map[string]any {
	p, ok := loadPacket(req.ID)
	if !ok {
		return netFail("closed", net.ErrClosed)
	}
	deadline := netDeadline(req.Timeout)
	if !deadline.IsZero() {
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, deadline)
		defer cancel()
	}
	addr, err := p.resolve(ctx, req.Address)
	if err != nil {
		return netErr(err)
	}
	var n int
	err = p.writing.wait(ctx, deadline, p.SetWriteDeadline, func() (err error) {
		n, err = p.WriteTo(req.Data, addr)
		return err
	})
	if err != nil {
		return netErr(err)
	}
	return map[string]any{"ok": true, "written": n}
}

// resolve is the address that a datagram goes to: a path for a unix socket,
// or a host and a port. A name is looked up under ctx, which
// net.ResolveUDPAddr() does not take, and is its first IPv4 address, or its
// first where it has none, as there.
func (p *netPacket) resolve(ctx context.Context, address string) (net.Addr, error) {
	if p.network == "unixgram" {
		return net.ResolveUnixAddr(p.network, address)
	}
	host, service, err := net.SplitHostPort(address)
	if err != nil || host == "" {
		return net.ResolveUDPAddr(p.network, address)
	}
	port, err := net.DefaultResolver.LookupPort(ctx, p.network, service)
	if err != nil {
		return nil, err
	}
	addrs, err := net.DefaultResolver.LookupNetIP(ctx, "ip"+strings.TrimPrefix(p.network, "udp"), host)
	if err != nil {
		return nil, err
	}
	best := addrs[0]
	for _, a := range addrs {
		if a.Unmap().Is4() {
			best = a
			break
		}
	}
	return net.UDPAddrFromAddrPort(netip.AddrPortFrom(best.Unmap(), uint16(port))), nil
}
