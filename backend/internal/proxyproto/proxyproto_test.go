package proxyproto

import (
	"context"
	"encoding/hex"
	"io"
	"net"
	"net/netip"
	"strings"
	"testing"
	"time"
)

const sig = "0d0a0d0a000d0a515549540a"

// The vectors in docs/api/server-config.md#test-vectors-proxy-header.
func TestHeaderVectors(t *testing.T) {
	dest4 := netip.MustParseAddrPort("192.0.2.1:993")
	tests := []struct {
		name   string
		client netip.Addr
		dest   netip.AddrPort
		want   string
	}{
		{"IPv4", netip.MustParseAddr("203.0.113.9"), dest4, sig + "2111000c" + "cb007109" + "c0000201" + "9c40" + "03e1"},
		{"IPv6", netip.MustParseAddr("2001:db8::7"), dest4, sig + "21210024" + "20010db8000000000000000000000007" + strings.Repeat("00", 16) + "9c40" + "03e1"},
		{"IPv4-mapped", netip.MustParseAddr("::ffff:203.0.113.9"), dest4, sig + "2111000c" + "cb007109" + "c0000201" + "9c40" + "03e1"},
		{"no client", netip.Addr{}, dest4, sig + "20000000"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := hex.EncodeToString(Header(tt.client, 40000, tt.dest))
			if got != tt.want {
				t.Errorf("got  %s\nwant %s", got, tt.want)
			}
		})
	}
}

func TestDialSendsHeaderFirstThenTraffic(t *testing.T) {
	tests := []struct {
		name   string
		ctx    context.Context
		client string
	}{
		{"request's client", WithClient(context.Background(), netip.MustParseAddr("203.0.113.9")), "cb007109"},
		{"background work is LOCAL", context.Background(), ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = ln.Close() }()
			got := make(chan []byte, 1)
			go func() {
				server, err := ln.Accept()
				if err != nil {
					return
				}
				defer func() { _ = server.Close() }()
				b, _ := io.ReadAll(server)
				got <- b
			}()

			ctx, cancel := context.WithTimeout(tt.ctx, 5*time.Second)
			defer cancel()
			conn, err := Dial(nil)(ctx, "tcp", ln.Addr().String())
			if err != nil {
				t.Fatal(err)
			}
			if _, err := conn.Write([]byte("hello")); err != nil {
				t.Fatal(err)
			}
			_ = conn.Close()

			b := <-got
			text := hex.EncodeToString(b)
			if !strings.HasPrefix(text, sig) || !strings.HasSuffix(string(b), "hello") {
				t.Fatalf("got %s", text)
			}
			if tt.client == "" {
				if string(b) != string(Header(netip.Addr{}, 0, netip.AddrPort{}))+"hello" {
					t.Errorf("want LOCAL, got %s", text)
				}
			} else if text[len(sig)+8:len(sig)+16] != tt.client {
				t.Errorf("client bytes = %s, want %s", text[len(sig)+8:len(sig)+16], tt.client)
			}
		})
	}
}
