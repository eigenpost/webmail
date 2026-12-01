// Package publicaddr finds the server's own public addresses, the ones the
// DNS records of a host pointed at this server name.
package publicaddr

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/netip"
	"sync"
	"time"
)

// Addresses are the server's public addresses, a zero one for none.
type Addresses struct {
	IPv4 netip.Addr
	IPv6 netip.Addr
}

// MarshalJSON answers {"ipv4", "ipv6"}, each null when unknown.
func (a Addresses) MarshalJSON() ([]byte, error) {
	str := func(ip netip.Addr) *string {
		if !ip.IsValid() {
			return nil
		}
		s := ip.String()
		return &s
	}
	return json.Marshal(struct {
		IPv4 *string `json:"ipv4"`
		IPv6 *string `json:"ipv6"`
	}{str(a.IPv4), str(a.IPv6)})
}

// Listening is where a mail server's configuration says it takes
// connections: specific addresses, and whether it also listens on every
// address of the machine.
type Listening struct {
	Addresses []netip.Addr
	Anywhere  bool
}

const (
	// findTimeout bounds one finding, which runs on after its caller stops
	// waiting.
	findTimeout = 15 * time.Second
	// keep is how long a finding holds; keepAfterFailure when the mail
	// server didn't answer, so its answer is asked for again soon.
	keep             = 10 * time.Minute
	keepAfterFailure = 30 * time.Second
)

// Finder finds the addresses and keeps them a while. Its zero value is not
// usable; make one with New.
type Finder struct {
	// configured reads the bundled mail server's configuration, nil without
	// one.
	configured func(ctx context.Context) (Listening, error)
	// outgoing is the machine's address that a connection over network
	// ("udp4" or "udp6") to the internet would leave from.
	outgoing func(ctx context.Context, network string) (netip.Addr, error)
	now      func() time.Time
	logger   *slog.Logger
	// wait is the longest a caller waits for a finding in progress; it gets
	// the last one meanwhile.
	wait time.Duration

	mu    sync.Mutex
	found Addresses
	until time.Time
	// finding is closed when the finding in progress ends, nil when none is.
	finding chan struct{}
}

// New returns a Finder that takes the bundled mail server's public addresses
// from configured, nil without a bundled server, and otherwise those of the
// machine's outgoing interface.
func New(configured func(ctx context.Context) (Listening, error), logger *slog.Logger) *Finder {
	if logger == nil {
		logger = slog.Default()
	}
	return &Finder{configured: configured, outgoing: outgoing, now: time.Now, logger: logger, wait: time.Second}
}

// Get returns the addresses, finding them again when the last finding is
// old. It never waits more than a second, nor past ctx: a finding still
// running then goes on in the background and Get answers the previous one.
func (f *Finder) Get(ctx context.Context) Addresses {
	f.mu.Lock()
	if f.now().Before(f.until) {
		found := f.found
		f.mu.Unlock()
		return found
	}
	done := f.finding
	if done == nil {
		done = make(chan struct{})
		f.finding = done
		go f.find(done)
	}
	f.mu.Unlock()

	timer := time.NewTimer(f.wait)
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
	case <-ctx.Done():
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.found
}

// find works out the addresses afresh and keeps them, then closes done.
func (f *Finder) find(done chan struct{}) {
	ctx, cancel := context.WithTimeout(context.Background(), findTimeout)
	defer cancel()
	found, failed := f.lookup(ctx)
	hold := keep
	if failed {
		hold = keepAfterFailure
	}
	f.mu.Lock()
	f.found = found
	f.until = f.now().Add(hold)
	f.finding = nil
	f.mu.Unlock()
	close(done)
}

// lookup prefers the bundled server's configuration: an address it is
// reached at, or none for a family it doesn't listen on. Where it listens on
// every address, or didn't answer, or there's no bundled server, the
// outgoing interface's address stands in. failed reports that the server
// didn't answer.
func (f *Finder) lookup(ctx context.Context) (found Addresses, failed bool) {
	var conf *Listening
	if f.configured != nil {
		l, err := f.configured(ctx)
		if err != nil {
			f.logger.WarnContext(ctx, "the mail server's public addresses are unknown; using the outgoing interface's", "error", err)
			failed = true
		} else {
			conf = &l
		}
	}
	pick := func(network string, inFamily func(netip.Addr) bool) netip.Addr {
		if conf != nil {
			for _, ip := range conf.Addresses {
				if inFamily(ip) && Public(ip) {
					return ip
				}
			}
			if !conf.Anywhere {
				return netip.Addr{}
			}
		}
		ip, err := f.outgoing(ctx, network)
		if err != nil {
			// A machine without a route for the family has no such address.
			f.logger.DebugContext(ctx, "no outgoing address", "network", network, "error", err)
			return netip.Addr{}
		}
		if !Public(ip) {
			return netip.Addr{}
		}
		return ip
	}
	found.IPv4 = pick("udp4", netip.Addr.Is4)
	found.IPv6 = pick("udp6", netip.Addr.Is6)
	return found, failed
}

// sharedSpace is the carrier-grade NAT range: private in all but name.
var sharedSpace = netip.MustParsePrefix("100.64.0.0/10")

// Public reports whether ip can be reached from the internet: not private,
// loopback, link-local, multicast, unspecified or behind carrier NAT.
func Public(ip netip.Addr) bool {
	ip = ip.Unmap()
	return ip.IsValid() && ip.Zone() == "" && ip.IsGlobalUnicast() && !ip.IsPrivate() && !sharedSpace.Contains(ip)
}

// Where the probe dials: documentation addresses, which no one answers at,
// still leave by the default route. Dialing UDP only chooses the route and
// the local address; no packet is sent.
var probeTargets = map[string]string{
	"udp4": "192.0.2.1:9",
	"udp6": "[2001:db8::1]:9",
}

// outgoing is the local address of a UDP socket connected towards the
// internet.
func outgoing(ctx context.Context, network string) (netip.Addr, error) {
	var d net.Dialer
	conn, err := d.DialContext(ctx, network, probeTargets[network])
	if err != nil {
		return netip.Addr{}, err
	}
	local, ok := conn.LocalAddr().(*net.UDPAddr)
	closeErr := conn.Close()
	if !ok {
		return netip.Addr{}, errors.New("publicaddr: not a UDP address")
	}
	if closeErr != nil {
		return netip.Addr{}, closeErr
	}
	return local.AddrPort().Addr().Unmap(), nil
}
