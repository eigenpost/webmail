package discovery

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/config"
)

const bundledServers = `
bundled:
  imap: {host: mox, port: 1143, tls: none}
  smtp: {host: mox, port: 1587, tls: none}
  admin: "http://mox:1080/admin/"
  adminPasswordFile: mox-admin
`

// domainList is a bundled server's domain list that tests change.
type domainList struct {
	mu      sync.Mutex
	domains []string
	err     error
	reads   int
}

func (l *domainList) set(err error, domains ...string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.domains, l.err = domains, err
}

func (l *domainList) list(ctx context.Context) ([]string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.reads++
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return l.domains, l.err
}

func (l *domainList) readCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.reads
}

func bundledResolver(t *testing.T, yaml string, list *domainList) *Resolver {
	t.Helper()
	r := New(mustConfig(t, yaml), WithDNS(publicDNS()), WithFetcher(&fakeFetcher{}), WithProber(newFakeProber()),
		WithLogger(discardLog), WithBundledDomains(list.list))
	r.stepTimeout = 100 * time.Millisecond
	r.sieveProbe = func(context.Context, config.Endpoint) error { return errors.New("no sieve") }
	if err := r.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	return r
}

// The contract's vectors: which server serves an address.
func TestBundledRoutingVectors(t *testing.T) {
	mox := ep("mox", 1143, config.NoTLS)
	explicit := ep("mail.example.com", 993, config.TLS)
	for _, tc := range []struct {
		name, servers, address string
		mox                    []string
		want                   Source
		imap                   config.Endpoint
	}{
		{"a servers entry wins", `
servers:
  - domains: [example.com]
    imap: {host: mail.example.com, port: 993, tls: tls}
    smtp: {host: mail.example.com, port: 465, tls: tls}
`, "alice@example.com", []string{"example.com"}, SourceConfigured, explicit},
		{"bundled", "", "bob@example.org", []string{"example.org"}, SourceBundled, mox},
		{"a subdomain is not bundled", "", "bob@sub.example.org", []string{"example.org"}, "", config.Endpoint{}},
		{"case doesn't matter", "", "BOB@Example.ORG", []string{"example.org"}, SourceBundled, mox},
	} {
		t.Run(tc.name, func(t *testing.T) {
			list := &domainList{}
			list.set(nil, tc.mox...)
			r := bundledResolver(t, tc.servers+bundledServers, list)
			res, err := r.Resolve(context.Background(), tc.address)
			if tc.want == "" {
				// Discovery ran and, with nothing to find, found nothing.
				if !errors.Is(err, ErrNotFound) {
					t.Fatalf("Resolve = %+v, %v; want discovery's ErrNotFound", res, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if res.Source != tc.want || res.IMAP != tc.imap {
				t.Errorf("Resolve = %+v, want source %s, IMAP %+v", res, tc.want, tc.imap)
			}
			if tc.want == SourceBundled && (res.Username != "bob@example.org" || !res.Overrides() || res.Discovered()) {
				t.Errorf("bundled result = %+v, overrides %v, discovered %v", res, res.Overrides(), res.Discovered())
			}
			only, err := r.ConfiguredOnly(tc.address)
			if err != nil || only != res {
				t.Errorf("ConfiguredOnly = %+v, %v; want %+v", only, err, res)
			}
		})
	}
}

// The bundled server's domains come before `default`, which is for domains
// nobody named.
func TestBundledBeforeDefault(t *testing.T) {
	list := &domainList{}
	list.set(nil, "example.org")
	r := bundledResolver(t, bundledServers+`
default:
  imap: {host: mail.example.net, port: 993, tls: tls}
  smtp: {host: mail.example.net, port: 465, tls: tls}
`, list)
	if res, err := r.Resolve(context.Background(), "bob@example.org"); err != nil || res.Source != SourceBundled {
		t.Errorf("bundled domain: %+v, %v", res, err)
	}
	if res, err := r.Resolve(context.Background(), "bob@example.net"); err != nil || res.Source != SourceDefault {
		t.Errorf("other domain: %+v, %v", res, err)
	}
}

func TestBundledRefresh(t *testing.T) {
	list := &domainList{}
	list.set(nil, "example.org")
	r := bundledResolver(t, bundledServers, list)
	ctx := context.Background()

	list.set(nil, "Example.org.", "example.net")
	if r.ServesBundled("example.net") {
		t.Error("a domain is served before the list is read again")
	}
	if err := r.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	if !r.ServesBundled("EXAMPLE.net") || !r.ServesBundled("example.org") {
		t.Error("the new list isn't used")
	}
	if got := r.BundledDomainList(); !reflect.DeepEqual(got, []string{"example.net", "example.org"}) {
		t.Errorf("BundledDomainList = %v", got)
	}

	list.set(errors.New("mox down"))
	if err := r.Refresh(ctx); err == nil {
		t.Error("a failed reading reported no error")
	}
	if !r.ServesBundled("example.net") {
		t.Error("a failed reading dropped the last list")
	}

	list.set(nil)
	if err := r.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	if r.ServesBundled("example.net") {
		t.Error("a removed domain is still served")
	}
}

func TestBundledWithoutServer(t *testing.T) {
	list := &domainList{}
	list.set(nil, "example.org")
	// A list without a bundled block in the configuration routes nothing.
	r := bundledResolver(t, "", list)
	if r.ServesBundled("example.org") || len(r.BundledDomainList()) != 0 {
		t.Error("a domain routed to a bundled server the configuration doesn't name")
	}
	// And a resolver without a list neither reads nor routes.
	plain := New(mustConfig(t, bundledServers), WithDNS(publicDNS()), WithFetcher(&fakeFetcher{}), WithProber(newFakeProber()), WithLogger(discardLog))
	if err := plain.Refresh(context.Background()); err != nil || plain.ServesBundled("example.org") {
		t.Errorf("no list: %v", err)
	}
}

func TestBundledHasNoSieve(t *testing.T) {
	list := &domainList{}
	list.set(nil, "example.org")
	r := bundledResolver(t, bundledServers, list)
	probed := false
	r.sieveProbe = func(context.Context, config.Endpoint) error { probed = true; return nil }
	if e, ok := r.Sieve(context.Background(), "example.org", "mox"); ok {
		t.Errorf("Sieve = %+v for a bundled domain", e)
	}
	if probed {
		t.Error("a ManageSieve server was looked for on the bundled server")
	}
}

// A bundled server that names its ManageSieve endpoint gives it to its
// domains as is, without looking further.
func TestBundledSieve(t *testing.T) {
	list := &domainList{}
	list.set(nil, "example.org")
	r := bundledResolver(t, bundledServers+"  sieve: {host: mox, port: 4190, tls: none}\n", list)
	probed := false
	r.sieveProbe = func(context.Context, config.Endpoint) error { probed = true; return nil }
	e, ok := r.Sieve(context.Background(), "example.org", "mox")
	if want := (config.Endpoint{Host: "mox", Port: 4190, TLS: config.NoTLS}); !ok || e != want {
		t.Errorf("Sieve = %+v, %v; want %+v", e, ok, want)
	}
	if probed {
		t.Error("the bundled server's ManageSieve was probed")
	}
}

func TestKeepBundledFreshStops(t *testing.T) {
	list := &domainList{}
	r := bundledResolver(t, bundledServers, list)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		r.KeepBundledFresh(ctx)
		close(done)
	}()
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("KeepBundledFresh didn't return when its context ended")
	}
	if list.readCount() != 1 {
		t.Errorf("read %d times, want only the first Refresh", list.readCount())
	}
}

// Until a reading succeeds the bundled server's domains aren't known: an
// empty list then means "not read", never "serves none".
func TestBundledKnown(t *testing.T) {
	list := &domainList{}
	list.set(errors.New("mox down"))
	r := New(mustConfig(t, bundledServers), WithDNS(publicDNS()), WithFetcher(&fakeFetcher{}), WithProber(newFakeProber()),
		WithLogger(discardLog), WithBundledDomains(list.list))
	if r.BundledKnown() {
		t.Error("known before any reading")
	}
	if err := r.Refresh(context.Background()); err == nil {
		t.Fatal("a failed reading reported no error")
	}
	if r.BundledKnown() {
		t.Error("known after a failed reading")
	}
	list.set(nil, "example.org")
	if err := r.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !r.BundledKnown() {
		t.Error("not known after a reading")
	}
	list.set(errors.New("mox down"))
	if err := r.Refresh(context.Background()); err == nil || !r.BundledKnown() {
		t.Errorf("a later failed reading: %v, known %v", err, r.BundledKnown())
	}

	// Without a bundled server there is nothing to know.
	plain := New(mustConfig(t, ""), WithDNS(publicDNS()), WithFetcher(&fakeFetcher{}), WithProber(newFakeProber()), WithLogger(discardLog))
	if !plain.BundledKnown() {
		t.Error("a resolver without a bundled server isn't known")
	}
}

// While no reading has succeeded the list is read again soon, then at the
// regular interval once one has.
func TestKeepBundledFreshRetriesSoon(t *testing.T) {
	list := &domainList{}
	list.set(errors.New("mox down"))
	r := New(mustConfig(t, bundledServers), WithDNS(publicDNS()), WithFetcher(&fakeFetcher{}), WithProber(newFakeProber()),
		WithLogger(discardLog), WithBundledDomains(list.list))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		r.keepBundledFresh(ctx, time.Millisecond, time.Hour)
		close(done)
	}()
	defer func() {
		cancel()
		<-done
	}()

	waitFor := func(what string, ok func() bool) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for !ok() {
			if time.Now().After(deadline) {
				t.Fatal(what)
			}
			time.Sleep(time.Millisecond)
		}
	}
	waitFor("no retries while the server doesn't answer", func() bool { return list.readCount() >= 3 })
	list.set(nil, "example.org")
	waitFor("the list was never read once the server answered", r.BundledKnown)
	reads := list.readCount()
	time.Sleep(50 * time.Millisecond)
	if got := list.readCount(); got != reads {
		t.Errorf("read %d more times after a reading succeeded, want none before the regular interval", got-reads)
	}
}
