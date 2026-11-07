package discovery

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"sync/atomic"
	"testing"
	"time"
)

func TestCheckAddr(t *testing.T) {
	cases := []struct {
		addr    string
		blocked bool
	}{
		{"127.0.0.1", true},
		{"127.255.0.9", true},
		{"::1", true},
		{"10.0.0.5", true},
		{"172.16.3.4", true},
		{"172.31.255.255", true},
		{"192.168.1.1", true},
		{"fc00::1", true},
		{"fd12:3456::1", true},
		{"169.254.169.254", true},
		{"fe80::1", true},
		{"0.0.0.0", true},
		{"::", true},
		{"100.64.0.1", true},
		{"100.127.255.254", true},
		{"224.0.0.1", true},
		{"239.1.2.3", true},
		{"ff02::1", true},
		{"255.255.255.255", true},
		{"::ffff:127.0.0.1", true},
		{"::ffff:10.0.0.5", true},
		{"64:ff9b::a00:5", true}, // NAT64 of 10.0.0.5
		{"2002:a00:5::1", true},  // 6to4 of 10.0.0.5
		{"192.0.2.10", false},
		{"198.51.100.7", false},
		{"203.0.113.250", false},
		{"2001:db8::25", false},
		{"64:ff9b::c000:20a", false}, // NAT64 of 192.0.2.10
		{"172.32.0.1", false},
		{"100.128.0.1", false},
	}
	for _, tc := range cases {
		t.Run(tc.addr, func(t *testing.T) {
			err := CheckAddr(netip.MustParseAddr(tc.addr))
			if got := errors.Is(err, ErrBlockedAddress); got != tc.blocked {
				t.Fatalf("CheckAddr(%s) = %v, blocked want %v", tc.addr, err, tc.blocked)
			}
		})
	}
	if !errors.Is(CheckAddr(netip.Addr{}), ErrBlockedAddress) {
		t.Fatal("the zero Addr was not refused")
	}
}

// countingListener accepts on loopback and counts connections.
func countingListener(t *testing.T) (string, *atomic.Int32) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var n atomic.Int32
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			n.Add(1)
			if err := c.Close(); err != nil {
				t.Errorf("close accepted: %v", err)
			}
		}
	}()
	t.Cleanup(func() {
		if err := ln.Close(); err != nil {
			t.Errorf("close listener: %v", err)
		}
		<-done
	})
	return ln.Addr().String(), &n
}

// The Control hook refuses at connect time, on the address the socket is
// really connecting to, whatever any earlier check said.
func TestGuardControlRefusesAtConnect(t *testing.T) {
	addr, accepted := countingListener(t)
	d := NewSafeDialer(newFakeDNS())
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	// d.dialer is the inner net.Dialer: this skips DialContext's own
	// filter, as if the lookup it trusted had said "public".
	conn, err := d.dialer.DialContext(ctx, "tcp", addr)
	if err == nil {
		t.Fatalf("connected to %s: %v", addr, conn.Close())
	}
	if !errors.Is(err, ErrBlockedAddress) {
		t.Fatalf("err = %v, want ErrBlockedAddress", err)
	}
	if n := accepted.Load(); n != 0 {
		t.Fatalf("listener accepted %d connections", n)
	}
}

func TestSafeDialerRefusesPrivateAnswers(t *testing.T) {
	addr, accepted := countingListener(t)
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	dns := newFakeDNS().
		host("loop.example.com", "127.0.0.1").
		host("lan.example.com", "10.0.0.5", "192.168.0.9").
		host("v6.example.com", "::1", "fd00::5")
	d := NewSafeDialer(dns)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	for _, target := range []string{"loop.example.com", "lan.example.com", "v6.example.com", "127.0.0.1", "[::1]"} {
		t.Run(target, func(t *testing.T) {
			conn, err := d.DialContext(ctx, "tcp", target+":"+port)
			if err == nil {
				t.Fatalf("connected: %v", conn.Close())
			}
			if !errors.Is(err, ErrBlockedAddress) {
				t.Fatalf("err = %v, want ErrBlockedAddress", err)
			}
		})
	}
	if n := accepted.Load(); n != 0 {
		t.Fatalf("listener accepted %d connections", n)
	}
	if conn, err := d.DialContext(ctx, "udp", "192.0.2.10:53"); !errors.Is(err, ErrBlockedAddress) {
		if conn != nil {
			t.Errorf("close: %v", conn.Close())
		}
		t.Fatalf("udp dial err = %v, want ErrBlockedAddress", err)
	}
}
