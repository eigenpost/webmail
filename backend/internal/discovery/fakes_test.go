package discovery

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"sync"
	"time"

	"github.com/eigenpost/webmail/backend/internal/config"
)

var errNoSuchHost = errors.New("fake dns: no such host")

// fakeDNS answers from maps. A host with several answer lists returns them
// in turn, the last one repeating, so a test can change the answer between
// lookup and dial.
type fakeDNS struct {
	mu      sync.Mutex
	srv     map[string][]*net.SRV // "_imaps._tcp.example.com"
	hosts   map[string][][]netip.Addr
	lookups map[string]int
}

func newFakeDNS() *fakeDNS {
	return &fakeDNS{srv: map[string][]*net.SRV{}, hosts: map[string][][]netip.Addr{}, lookups: map[string]int{}}
}

func (d *fakeDNS) host(name string, answers ...string) *fakeDNS {
	var list []netip.Addr
	for _, a := range answers {
		list = append(list, netip.MustParseAddr(a))
	}
	d.hosts[name] = append(d.hosts[name], list)
	return d
}

func (d *fakeDNS) LookupNetIP(ctx context.Context, _, host string) ([]netip.Addr, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	answers, ok := d.hosts[host]
	if !ok {
		return nil, errNoSuchHost
	}
	n := d.lookups[host]
	d.lookups[host] = n + 1
	if n >= len(answers) {
		n = len(answers) - 1
	}
	return answers[n], nil
}

func (d *fakeDNS) LookupSRV(ctx context.Context, service, proto, name string) (string, []*net.SRV, error) {
	if err := ctx.Err(); err != nil {
		return "", nil, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	key := "_" + service + "._" + proto + "." + name
	recs, ok := d.srv[key]
	if !ok {
		return "", nil, errNoSuchHost
	}
	return key, recs, nil
}

func (d *fakeDNS) lookupCount(host string) int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.lookups[host]
}

// fakeFetcher serves autoconfig documents by URL and records every fetch.
type fakeFetcher struct {
	mu    sync.Mutex
	docs  map[string]string
	calls []string
}

func (f *fakeFetcher) Fetch(ctx context.Context, url string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, url)
	doc, ok := f.docs[url]
	if !ok {
		return nil, errors.New("fake fetch: 404")
	}
	return []byte(doc), nil
}

func (f *fakeFetcher) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

// fakeProber answers for the endpoints in ok and records every probe.
type fakeProber struct {
	mu    sync.Mutex
	ok    map[config.Endpoint]bool
	calls []config.Endpoint
	delay time.Duration
}

func newFakeProber(ok ...config.Endpoint) *fakeProber {
	p := &fakeProber{ok: map[config.Endpoint]bool{}}
	for _, e := range ok {
		p.ok[e] = true
	}
	return p
}

func (p *fakeProber) probe(ctx context.Context, e config.Endpoint) error {
	p.mu.Lock()
	p.calls = append(p.calls, e)
	ok := p.ok[e]
	delay := p.delay
	p.mu.Unlock()
	if delay > 0 {
		select {
		case <-time.After(delay):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if !ok {
		return errors.New("fake probe: no answer")
	}
	return nil
}

func (p *fakeProber) ProbeIMAP(ctx context.Context, e config.Endpoint) error { return p.probe(ctx, e) }
func (p *fakeProber) ProbeSMTP(ctx context.Context, e config.Endpoint) error { return p.probe(ctx, e) }

func (p *fakeProber) callCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.calls)
}

// fakeClock is a settable clock.
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func ep(host string, port int, mode config.TLSMode) config.Endpoint {
	return config.Endpoint{Host: host, Port: port, TLS: mode}
}
