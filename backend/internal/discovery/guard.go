package discovery

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"syscall"
	"time"
)

// ErrBlockedAddress reports a connection discovery refused because the
// address is not a public unicast one (CheckAddr).
var ErrBlockedAddress = errors.New("discovery: address not allowed")

// blockedPrefixes are the ranges discovery never connects to, besides what
// netip's own predicates cover (loopback, private, link-local, multicast,
// unspecified).
var blockedPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),       // "this network"
	netip.MustParsePrefix("100.64.0.0/10"),   // CGNAT shared space
	netip.MustParsePrefix("192.0.0.0/24"),    // IETF protocol assignments
	netip.MustParsePrefix("198.18.0.0/15"),   // benchmarking
	netip.MustParsePrefix("240.0.0.0/4"),     // reserved, incl. broadcast
	netip.MustParsePrefix("fec0::/10"),       // deprecated site-local
	netip.MustParsePrefix("100::/64"),        // discard-only
	netip.MustParsePrefix("2001::/32"),       // Teredo: hides an IPv4 peer
	netip.MustParsePrefix("2002::/16"),       // 6to4: hides an IPv4 peer
	netip.MustParsePrefix("64:ff9b:1::/48"),  // local-use NAT64
	netip.MustParsePrefix("::/96"),           // IPv4-compatible (deprecated)
	netip.MustParsePrefix("::ffff:0:0:0/96"), // SIIT IPv4-translated
	netip.MustParsePrefix("2001:10::/28"),    // ORCHID
	netip.MustParsePrefix("2001:20::/28"),    // ORCHIDv2
}

// nat64 is the well-known NAT64 prefix (RFC 6052): its last 32 bits are an
// IPv4 address, which is checked in turn.
var nat64 = netip.MustParsePrefix("64:ff9b::/96")

// CheckAddr returns ErrBlockedAddress unless a is a public unicast address:
// loopback, private (RFC 1918, ULA fc00::/7), link-local, unspecified,
// CGNAT 100.64.0.0/10, multicast and the other special ranges above are
// refused. IPv4-mapped IPv6 and NAT64 addresses are judged by the IPv4
// address inside them.
func CheckAddr(a netip.Addr) error {
	if !a.IsValid() {
		return fmt.Errorf("%w: invalid address", ErrBlockedAddress)
	}
	a = a.Unmap().WithZone("")
	if a.Is6() && nat64.Contains(a) {
		b := a.As16()
		a = netip.AddrFrom4([4]byte{b[12], b[13], b[14], b[15]})
	}
	if a.IsLoopback() || a.IsPrivate() || a.IsLinkLocalUnicast() || a.IsLinkLocalMulticast() ||
		a.IsInterfaceLocalMulticast() || a.IsMulticast() || a.IsUnspecified() {
		return fmt.Errorf("%w: %s", ErrBlockedAddress, a)
	}
	for _, p := range blockedPrefixes {
		if p.Contains(a) {
			return fmt.Errorf("%w: %s", ErrBlockedAddress, a)
		}
	}
	return nil
}

// guardControl is the net.Dialer Control hook: it runs after name
// resolution, on the exact address the socket is about to connect to, so
// a DNS answer that changed since any earlier check cannot get through.
func guardControl(network, address string, _ syscall.RawConn) error {
	switch network {
	case "tcp4", "tcp6":
	default:
		return fmt.Errorf("%w: network %q", ErrBlockedAddress, network)
	}
	ap, err := netip.ParseAddrPort(address)
	if err != nil {
		return fmt.Errorf("%w: %q: %w", ErrBlockedAddress, address, err)
	}
	return CheckAddr(ap.Addr())
}

// HostResolver looks up a host's addresses. *net.Resolver implements it.
type HostResolver interface {
	LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error)
}

// SafeDialer opens TCP connections for discovery and only to public
// addresses (CheckAddr). It resolves the host itself and dials each
// address as an IP literal through a net.Dialer whose Control hook checks
// the address again at connect time. Configured servers never use it.
type SafeDialer struct {
	dns    HostResolver
	dialer net.Dialer
	// connect dials one checked IP literal; d.dialer.DialContext unless a
	// test records attempts instead.
	connect func(ctx context.Context, network, address string) (net.Conn, error)
}

// NewSafeDialer returns a SafeDialer resolving names through dns
// (net.DefaultResolver when nil).
func NewSafeDialer(dns HostResolver) *SafeDialer {
	if dns == nil {
		dns = net.DefaultResolver
	}
	d := &SafeDialer{
		dns:    dns,
		dialer: net.Dialer{Control: guardControl, Timeout: 10 * time.Second},
	}
	d.connect = d.dialer.DialContext
	return d
}

// DialContext connects to address ("host:port") over TCP. It fails with
// ErrBlockedAddress when every address the host resolves to is refused.
func (d *SafeDialer) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	switch network {
	case "tcp", "tcp4", "tcp6":
	default:
		return nil, fmt.Errorf("%w: network %q", ErrBlockedAddress, network)
	}
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, fmt.Errorf("discovery: dial %q: %w", address, err)
	}
	addrs, err := d.lookup(ctx, host)
	if err != nil {
		return nil, err
	}
	var errs []error
	for _, a := range addrs {
		if err := CheckAddr(a); err != nil {
			errs = append(errs, err)
			continue
		}
		conn, err := d.connect(ctx, network, net.JoinHostPort(a.String(), port))
		if err == nil {
			return conn, nil
		}
		errs = append(errs, err)
		if ctx.Err() != nil {
			break
		}
	}
	return nil, fmt.Errorf("discovery: dial %s: %w", host, errors.Join(errs...))
}

func (d *SafeDialer) lookup(ctx context.Context, host string) ([]netip.Addr, error) {
	if a, err := netip.ParseAddr(host); err == nil {
		return []netip.Addr{a}, nil
	}
	addrs, err := d.dns.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, fmt.Errorf("discovery: look up %s: %w", host, err)
	}
	if len(addrs) == 0 {
		return nil, fmt.Errorf("discovery: look up %s: no addresses", host)
	}
	return addrs, nil
}

// publicHost reports whether host resolves to at least one public address.
// It is an early filter only (fewer pointless dials, clearer logs); the
// check that counts is the one at connect time.
func publicHost(ctx context.Context, dns HostResolver, host string) bool {
	d := SafeDialer{dns: dns}
	addrs, err := d.lookup(ctx, host)
	if err != nil {
		return false
	}
	for _, a := range addrs {
		if CheckAddr(a) == nil {
			return true
		}
	}
	return false
}
