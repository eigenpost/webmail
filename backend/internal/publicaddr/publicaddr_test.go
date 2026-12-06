package publicaddr

import (
	"context"
	"encoding/json"
	"errors"
	"net/netip"
	"sync"
	"testing"
	"time"
)

var (
	v4      = netip.MustParseAddr("192.0.2.10")
	v6      = netip.MustParseAddr("2001:db8::10")
	ifaceV4 = netip.MustParseAddr("198.51.100.7")
	ifaceV6 = netip.MustParseAddr("2001:db8::7")
)

// fixed is an outgoing interface with the given addresses, by network.
func fixed(addrs map[string]netip.Addr) func(context.Context, string) (netip.Addr, error) {
	return func(_ context.Context, network string) (netip.Addr, error) {
		if ip, ok := addrs[network]; ok {
			return ip, nil
		}
		return netip.Addr{}, errors.New("network is unreachable")
	}
}

func newFinder(configured func(context.Context) (Listening, error), iface map[string]netip.Addr) *Finder {
	f := New(configured, nil)
	f.outgoing = fixed(iface)
	return f
}

func listening(l Listening, err error) func(context.Context) (Listening, error) {
	return func(context.Context) (Listening, error) { return l, err }
}

func TestLookup(t *testing.T) {
	both := map[string]netip.Addr{"udp4": ifaceV4, "udp6": ifaceV6}
	for _, tc := range []struct {
		name       string
		configured func(context.Context) (Listening, error)
		iface      map[string]netip.Addr
		want       Addresses
	}{
		{"no bundled server: the interface's", nil, both, Addresses{ifaceV4, ifaceV6}},
		{"the server's, over the interface's", listening(Listening{Addresses: []netip.Addr{netip.MustParseAddr("127.0.0.1"), v4, v6}}, nil), both, Addresses{v4, v6}},
		{"a family the server doesn't listen on has none", listening(Listening{Addresses: []netip.Addr{v4}}, nil), both, Addresses{IPv4: v4}},
		{"private only: none", listening(Listening{Addresses: []netip.Addr{netip.MustParseAddr("10.0.0.5"), netip.MustParseAddr("fd00::5")}}, nil), both, Addresses{}},
		{"listening anywhere: the interface's", listening(Listening{Anywhere: true}, nil), both, Addresses{ifaceV4, ifaceV6}},
		{"anywhere, one family named", listening(Listening{Addresses: []netip.Addr{v6}, Anywhere: true}, nil), both, Addresses{ifaceV4, v6}},
		{"server down: the interface's", listening(Listening{}, errors.New("down")), both, Addresses{ifaceV4, ifaceV6}},
		{"no IPv6 route", nil, map[string]netip.Addr{"udp4": ifaceV4}, Addresses{IPv4: ifaceV4}},
		{"private interface: none", nil, map[string]netip.Addr{"udp4": netip.MustParseAddr("172.18.0.3"), "udp6": netip.MustParseAddr("fe80::1")}, Addresses{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := newFinder(tc.configured, tc.iface).Get(context.Background()); got != tc.want {
				t.Errorf("Get = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestPublic(t *testing.T) {
	for s, want := range map[string]bool{
		"192.0.2.10": true, "203.0.113.4": true, "2001:db8::1": true, "::ffff:198.51.100.7": true,
		"10.1.2.3": false, "172.16.0.1": false, "192.168.1.1": false, "100.64.0.1": false, "127.0.0.1": false,
		"169.254.1.1": false, "0.0.0.0": false, "224.0.0.1": false,
		"::1": false, "::": false, "fe80::1": false, "fd12::1": false, "ff02::1": false,
	} {
		if got := Public(netip.MustParseAddr(s)); got != want {
			t.Errorf("Public(%s) = %v", s, got)
		}
	}
}

func TestJSON(t *testing.T) {
	for a, want := range map[Addresses]string{
		{}:                   `{"ipv4":null,"ipv6":null}`,
		{IPv4: v4, IPv6: v6}: `{"ipv4":"192.0.2.10","ipv6":"2001:db8::10"}`,
	} {
		got, err := json.Marshal(a)
		if err != nil || string(got) != want {
			t.Errorf("Marshal = %s, %v, want %s", got, err, want)
		}
	}
}

// A finding is kept, asked for again once old, and again sooner after the
// server failed.
func TestKept(t *testing.T) {
	var mu sync.Mutex
	calls, fail := 0, false
	f := newFinder(func(context.Context) (Listening, error) {
		mu.Lock()
		defer mu.Unlock()
		calls++
		if fail {
			return Listening{}, errors.New("down")
		}
		return Listening{Addresses: []netip.Addr{v4}}, nil
	}, nil)
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	var clock sync.Mutex
	f.now = func() time.Time { clock.Lock(); defer clock.Unlock(); return now }
	advance := func(d time.Duration) { clock.Lock(); now = now.Add(d); clock.Unlock() }
	count := func() int { mu.Lock(); defer mu.Unlock(); return calls }

	ctx := context.Background()
	f.Get(ctx)
	advance(keep - time.Second)
	if got := f.Get(ctx); got.IPv4 != v4 || count() != 1 {
		t.Fatalf("Get = %v after %d calls, want the kept answer", got, count())
	}
	mu.Lock()
	fail = true
	mu.Unlock()
	advance(2 * time.Second)
	if got := f.Get(ctx); got.IPv4.IsValid() || count() != 2 {
		t.Fatalf("Get = %v after %d calls, want a new finding", got, count())
	}
	advance(keepAfterFailure + time.Second)
	f.Get(ctx)
	if count() != 3 {
		t.Errorf("%d calls, want another soon after a failure", count())
	}
}

// A slow server never holds a caller past the wait; callers meanwhile share
// the one finding, and its answer is there once it ends.
func TestSlowServer(t *testing.T) {
	release := make(chan struct{})
	var mu sync.Mutex
	calls := 0
	f := newFinder(func(ctx context.Context) (Listening, error) {
		mu.Lock()
		calls++
		mu.Unlock()
		select {
		case <-release:
		case <-ctx.Done():
			return Listening{}, ctx.Err()
		}
		return Listening{Addresses: []netip.Addr{v4}}, nil
	}, nil)
	f.wait = 20 * time.Millisecond

	start := time.Now()
	if got := f.Get(context.Background()); got != (Addresses{}) {
		t.Errorf("Get = %v while finding, want none yet", got)
	}
	if took := time.Since(start); took > time.Second {
		t.Errorf("Get waited %v", took)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	f.Get(ctx)
	close(release)
	for deadline := time.Now().Add(5 * time.Second); f.Get(context.Background()).IPv4 != v4; {
		if time.Now().After(deadline) {
			t.Fatal("the finding never landed")
		}
		time.Sleep(5 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	if calls != 1 {
		t.Errorf("%d findings, want one shared", calls)
	}
}

// The real probe answers some address of the right family, or an error on a
// machine without that route.
func TestOutgoing(t *testing.T) {
	for network, is := range map[string]func(netip.Addr) bool{"udp4": netip.Addr.Is4, "udp6": netip.Addr.Is6} {
		ip, err := outgoing(context.Background(), network)
		if err != nil {
			t.Logf("%s: %v", network, err)
			continue
		}
		if !is(ip) {
			t.Errorf("%s: %v", network, ip)
		}
	}
}
