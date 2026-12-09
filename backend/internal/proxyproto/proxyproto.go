// Package proxyproto tells a mail server which client a connection is for, with a PROXY protocol
// v2 header as the connection's first bytes. Without it the
// server sees every user as the backend, so one ban would lock out everyone.
package proxyproto

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"sync"
	"time"
)

var signature = []byte{0x0d, 0x0a, 0x0d, 0x0a, 0x00, 0x0d, 0x0a, 0x51, 0x55, 0x49, 0x54, 0x0a}

const (
	cmdLocal = 0x20
	cmdProxy = 0x21
	tcp4     = 0x11
	tcp6     = 0x21
)

type clientKey struct{}

// WithClient records the request's client for any mail connection opened under ctx.
func WithClient(ctx context.Context, client netip.Addr) context.Context {
	return context.WithValue(ctx, clientKey{}, client)
}

// ClientFrom returns the client WithClient recorded in ctx, invalid when there is none: work the
// backend does on its own, with no person's request behind it.
func ClientFrom(ctx context.Context) netip.Addr {
	client, _ := ctx.Value(clientKey{}).(netip.Addr)
	return client
}

// Header returns the header for client, or LOCAL ("no client, this is the backend itself") when
// client is invalid. The destination is used when it is the client's family; otherwise its address
// is the zero address of that family, keeping its port.
func Header(client netip.Addr, sourcePort uint16, dest netip.AddrPort) []byte {
	if !client.IsValid() {
		return append(append([]byte{}, signature...), cmdLocal, 0, 0, 0)
	}
	client = client.Unmap()
	destAddr := dest.Addr().Unmap()
	family, destination := byte(tcp4), netip.IPv4Unspecified()
	if client.Is6() {
		family, destination = tcp6, netip.IPv6Unspecified()
	}
	if destAddr.IsValid() && destAddr.Is4() == client.Is4() {
		destination = destAddr
	}
	out := append(append([]byte{}, signature...), cmdProxy, family)
	body := append(client.AsSlice(), destination.AsSlice()...)
	body = binary.BigEndian.AppendUint16(body, sourcePort)
	body = binary.BigEndian.AppendUint16(body, dest.Port())
	out = binary.BigEndian.AppendUint16(out, uint16(len(body)))
	return append(out, body...)
}

// DialFunc opens a network connection, like net.Dialer.DialContext.
type DialFunc func(ctx context.Context, network, address string) (net.Conn, error)

// Dial returns a dialer that sends the header first, naming ctx's client. Everything after the
// header, TLS included, is the caller's as usual.
func Dial(base DialFunc) DialFunc {
	if base == nil {
		base = (&net.Dialer{}).DialContext
	}
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		conn, err := base(ctx, network, address)
		if err != nil {
			return nil, err
		}
		if err := writeHeader(ctx, conn); err != nil {
			return nil, errors.Join(fmt.Errorf("proxyproto: send header: %w", err), conn.Close())
		}
		return &watchedConn{Conn: conn, address: address}, nil
	}
}

func writeHeader(ctx context.Context, conn net.Conn) error {
	if deadline, ok := ctx.Deadline(); ok {
		if err := conn.SetWriteDeadline(deadline); err != nil {
			return err
		}
	}
	if _, err := conn.Write(Header(ClientFrom(ctx), port(conn.LocalAddr()), addrPort(conn.RemoteAddr()))); err != nil {
		return err
	}
	return conn.SetWriteDeadline(time.Time{})
}

func addrPort(addr net.Addr) netip.AddrPort {
	if addr == nil {
		return netip.AddrPort{}
	}
	parsed, err := netip.ParseAddrPort(addr.String())
	if err != nil {
		return netip.AddrPort{}
	}
	return parsed
}

func port(addr net.Addr) uint16 {
	return addrPort(addr).Port()
}

// watchedConn logs when the server hangs up before sending anything, which from a marked host means
// a banned client or a server not set up to trust this network.
type watchedConn struct {
	net.Conn
	address string
	once    sync.Once
}

func (c *watchedConn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	c.once.Do(func() {
		if n == 0 && err != nil {
			slog.Warn("proxyproto: mail server closed before answering: client banned, or this network isn't trusted for the PROXY protocol",
				"address", c.address, "error", err)
		}
	})
	return n, err
}
