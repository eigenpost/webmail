package discovery

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/config"
)

const (
	acURL1 = "https://autoconfig.example.com/mail/config-v1.1.xml?emailaddress=alice%40example.com"
	acURL2 = "https://example.com/.well-known/autoconfig/mail/config-v1.1.xml"
)

var discardLog = slog.New(slog.NewTextHandler(io.Discard, nil))

// publicDNS answers a documentation address for every host given.
func publicDNS(hosts ...string) *fakeDNS {
	d := newFakeDNS()
	for _, h := range hosts {
		d.host(h, "192.0.2.10")
	}
	return d
}

var allHosts = []string{
	"imap.example.com", "mail.example.com", "smtp.example.com",
	"ac-imap.example.com", "ac-smtp.example.com", "wk-imap.example.com", "wk-smtp.example.com",
	"srv-imap.example.com", "srv-smtp.example.com",
}

func newTestResolver(cfg *config.Config, dns DNS, f Fetcher, p Prober) (*Resolver, *fakeClock) {
	clock := &fakeClock{t: time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)}
	r := New(cfg, WithDNS(dns), WithFetcher(f), WithProber(p), WithClock(clock.now), WithLogger(discardLog))
	r.stepTimeout = time.Second
	return r, clock
}

func mustConfig(t *testing.T, yaml string) *config.Config {
	t.Helper()
	cfg, err := config.Parse([]byte(yaml))
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func acXML(imapHost string, imapPort int, imapSocket, user, smtpHost string, smtpPort int, smtpSocket string) string {
	s := `<clientConfig version="1.1"><emailProvider id="example.com">`
	if imapHost != "" {
		s += fmt.Sprintf(`<incomingServer type="imap"><hostname>%s</hostname><port>%d</port><socketType>%s</socketType><username>%s</username></incomingServer>`,
			imapHost, imapPort, imapSocket, user)
	}
	if smtpHost != "" {
		s += fmt.Sprintf(`<outgoingServer type="smtp"><hostname>%s</hostname><port>%d</port><socketType>%s</socketType><username>%s</username></outgoingServer>`,
			smtpHost, smtpPort, smtpSocket, user)
	}
	return s + `</emailProvider></clientConfig>`
}

func TestResolveConfigured(t *testing.T) {
	cfg := mustConfig(t, `
servers:
  - domains: ["example.com"]
    imap: {host: "mail.example.com", port: 993, tls: "tls"}
    smtp: {host: "mail.example.com", port: 465, tls: "tls"}
    username: localpart
default:
  imap: {host: "mail.example.net", port: 993, tls: "tls"}
  smtp: {host: "mail.example.net", port: 587, tls: "starttls"}
`)
	cases := []struct {
		addr      string
		want      Result
		overrides bool
	}{
		{"Alice@Example.com ", Result{
			IMAP: ep("mail.example.com", 993, config.TLS), SMTP: ep("mail.example.com", 465, config.TLS),
			Username: "alice", Source: SourceConfigured,
		}, true},
		{"bob@example.org", Result{
			IMAP: ep("mail.example.net", 993, config.TLS), SMTP: ep("mail.example.net", 587, config.StartTLS),
			Username: "bob@example.org", Source: SourceDefault,
		}, false},
	}
	for _, tc := range cases {
		t.Run(tc.addr, func(t *testing.T) {
			dns, f, p := newFakeDNS(), &fakeFetcher{}, newFakeProber()
			r, _ := newTestResolver(cfg, dns, f, p)
			for name, resolve := range map[string]func() (Result, error){
				"Resolve":        func() (Result, error) { return r.Resolve(context.Background(), tc.addr) },
				"ConfiguredOnly": func() (Result, error) { return r.ConfiguredOnly(tc.addr) },
			} {
				got, err := resolve()
				if err != nil {
					t.Fatalf("%s: %v", name, err)
				}
				if got != tc.want {
					t.Fatalf("%s = %+v, want %+v", name, got, tc.want)
				}
				if got.Overrides() != tc.overrides || got.Discovered() {
					t.Fatalf("%s: Overrides %v Discovered %v", name, got.Overrides(), got.Discovered())
				}
			}
			// Configured servers are trusted: no lookup, fetch or probe.
			if f.callCount() != 0 || p.callCount() != 0 || len(dns.lookups) != 0 {
				t.Fatalf("network used: fetches %d probes %d lookups %v", f.callCount(), p.callCount(), dns.lookups)
			}
		})
	}
}

func TestConfiguredOnlyNeverDiscovers(t *testing.T) {
	dns, f, p := publicDNS(allHosts...), &fakeFetcher{}, newFakeProber(ep("imap.example.com", 993, config.TLS), ep("smtp.example.com", 465, config.TLS))
	r, _ := newTestResolver(nil, dns, f, p)
	if _, err := r.ConfiguredOnly("alice@example.com"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
	if f.callCount() != 0 || p.callCount() != 0 {
		t.Fatalf("network used: fetches %d probes %d", f.callCount(), p.callCount())
	}
	if _, err := r.ConfiguredOnly("not-an-address"); !errors.Is(err, config.ErrInvalidAddress) {
		t.Fatalf("err = %v, want ErrInvalidAddress", err)
	}
	if _, err := r.Resolve(context.Background(), "a@b@example.com"); !errors.Is(err, config.ErrInvalidAddress) {
		t.Fatalf("err = %v, want ErrInvalidAddress", err)
	}
}

func TestResolveOrder(t *testing.T) {
	srvRecords := map[string][]*net.SRV{
		"_imaps._tcp.example.com":       {{Target: "srv-imap.example.com.", Port: 993}},
		"_submission._tcp.example.com":  {{Target: "srv-smtp.example.com.", Port: 587}},
		"_submissions._tcp.example.com": {{Target: ".", Port: 0}},
	}
	acIMAP, acSMTP := ep("ac-imap.example.com", 993, config.TLS), ep("ac-smtp.example.com", 465, config.TLS)
	wkIMAP, wkSMTP := ep("wk-imap.example.com", 143, config.StartTLS), ep("wk-smtp.example.com", 587, config.StartTLS)
	srvIMAP, srvSMTP := ep("srv-imap.example.com", 993, config.TLS), ep("srv-smtp.example.com", 587, config.StartTLS)
	gIMAP, gSMTP := ep("imap.example.com", 993, config.TLS), ep("smtp.example.com", 465, config.TLS)
	everyServer := []config.Endpoint{acIMAP, acSMTP, wkIMAP, wkSMTP, srvIMAP, srvSMTP, gIMAP, gSMTP}

	cases := []struct {
		name     string
		docs     map[string]string
		srv      bool
		answer   []config.Endpoint
		want     Result
		notFound bool
	}{
		{
			name: "autoconfig subdomain first",
			docs: map[string]string{
				acURL1: acXML("ac-imap.example.com", 993, "SSL", "%EMAILLOCALPART%", "ac-smtp.example.com", 465, "SSL"),
				acURL2: acXML("wk-imap.example.com", 143, "STARTTLS", "%EMAILADDRESS%", "wk-smtp.example.com", 587, "STARTTLS"),
			},
			srv: true, answer: everyServer,
			want: Result{IMAP: acIMAP, SMTP: acSMTP, Username: "alice", Source: SourceAutoconfig},
		},
		{
			name: "autoconfig well-known second",
			docs: map[string]string{
				acURL2: acXML("wk-imap.example.com", 143, "STARTTLS", "%EMAILADDRESS%", "wk-smtp.example.com", 587, "STARTTLS"),
			},
			srv: true, answer: everyServer,
			want: Result{IMAP: wkIMAP, SMTP: wkSMTP, Username: "alice@example.com", Source: SourceAutoconfig},
		},
		{
			name: "autoconfig without smtp falls through to srv",
			docs: map[string]string{acURL1: acXML("ac-imap.example.com", 993, "SSL", "%EMAILADDRESS%", "", 0, "")},
			srv:  true, answer: everyServer,
			want: Result{IMAP: srvIMAP, SMTP: srvSMTP, Username: "alice@example.com", Source: SourceSRV},
		},
		{
			name: "autoconfig servers silent falls through to srv",
			docs: map[string]string{
				acURL1: acXML("ac-imap.example.com", 993, "SSL", "%EMAILADDRESS%", "ac-smtp.example.com", 465, "SSL"),
			},
			srv: true, answer: []config.Endpoint{acIMAP, srvIMAP, srvSMTP, gIMAP, gSMTP},
			want: Result{IMAP: srvIMAP, SMTP: srvSMTP, Username: "alice@example.com", Source: SourceSRV},
		},
		{
			name: "malformed autoconfig falls through",
			docs: map[string]string{acURL1: "<clientConfig><oops", acURL2: "not xml"},
			srv:  true, answer: everyServer,
			want: Result{IMAP: srvIMAP, SMTP: srvSMTP, Username: "alice@example.com", Source: SourceSRV},
		},
		{
			name: "srv silent falls through to guesses",
			srv:  true, answer: []config.Endpoint{srvIMAP, gIMAP, gSMTP},
			want: Result{IMAP: gIMAP, SMTP: gSMTP, Username: "alice@example.com", Source: SourceGuess},
		},
		{
			name:   "guesses",
			answer: everyServer,
			want:   Result{IMAP: gIMAP, SMTP: gSMTP, Username: "alice@example.com", Source: SourceGuess},
		},
		{
			name:     "imap only is not enough",
			srv:      true,
			answer:   []config.Endpoint{acIMAP, srvIMAP, gIMAP},
			notFound: true,
		},
		{name: "nothing", srv: true, notFound: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dns := publicDNS(allHosts...)
			if tc.srv {
				for k, v := range srvRecords {
					dns.srv[k] = v
				}
			}
			r, _ := newTestResolver(nil, dns, &fakeFetcher{docs: tc.docs}, newFakeProber(tc.answer...))
			got, err := r.Resolve(context.Background(), "alice@example.com")
			if tc.notFound {
				if !errors.Is(err, ErrNotFound) {
					t.Fatalf("err = %v, want ErrNotFound (got %+v)", err, got)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
			if !got.Discovered() || got.Overrides() {
				t.Fatalf("Discovered %v Overrides %v", got.Discovered(), got.Overrides())
			}
		})
	}
}

func TestGuessOrder(t *testing.T) {
	imapA, imapB := ep("imap.example.com", 993, config.TLS), ep("mail.example.com", 993, config.TLS)
	s465, s587 := ep("smtp.example.com", 465, config.TLS), ep("smtp.example.com", 587, config.StartTLS)
	m465, m587 := ep("mail.example.com", 465, config.TLS), ep("mail.example.com", 587, config.StartTLS)
	cases := []struct {
		name     string
		answer   []config.Endpoint
		imap     config.Endpoint
		smtp     config.Endpoint
		notFound bool
	}{
		{"all answer", []config.Endpoint{imapA, imapB, s465, s587, m465, m587}, imapA, s465, false},
		{"mail for imap", []config.Endpoint{imapB, s587, m465}, imapB, s587, false},
		{"smtp 587 before mail 465", []config.Endpoint{imapA, s587, m465}, imapA, s587, false},
		{"mail only", []config.Endpoint{imapB, m465, m587}, imapB, m465, false},
		{"mail 587 last", []config.Endpoint{imapA, m587}, imapA, m587, false},
		{"no smtp", []config.Endpoint{imapA, imapB}, config.Endpoint{}, config.Endpoint{}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r, _ := newTestResolver(nil, publicDNS(allHosts...), &fakeFetcher{}, newFakeProber(tc.answer...))
			got, err := r.Resolve(context.Background(), "alice@example.com")
			if tc.notFound {
				if !errors.Is(err, ErrNotFound) {
					t.Fatalf("err = %v, want ErrNotFound", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got.IMAP != tc.imap || got.SMTP != tc.smtp || got.Source != SourceGuess {
				t.Fatalf("got %+v, want imap %+v smtp %+v", got, tc.imap, tc.smtp)
			}
		})
	}
}

// A slow earlier candidate still wins over a fast later one.
func TestFirstKeepsListOrder(t *testing.T) {
	p := newFakeProber(ep("imap.example.com", 993, config.TLS), ep("mail.example.com", 993, config.TLS),
		ep("smtp.example.com", 465, config.TLS))
	p.delay = 50 * time.Millisecond
	r, _ := newTestResolver(nil, publicDNS(allHosts...), &fakeFetcher{}, p)
	got, err := r.Resolve(context.Background(), "alice@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if got.IMAP.Host != "imap.example.com" {
		t.Fatalf("imap = %+v, want imap.example.com", got.IMAP)
	}
}

func TestStepTimeout(t *testing.T) {
	p := newFakeProber(ep("imap.example.com", 993, config.TLS), ep("smtp.example.com", 465, config.TLS))
	p.delay = time.Hour
	r, _ := newTestResolver(nil, publicDNS(allHosts...), &fakeFetcher{}, p)
	r.stepTimeout = 50 * time.Millisecond
	start := time.Now()
	if _, err := r.Resolve(context.Background(), "alice@example.com"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("Resolve took %v with a 50ms step limit", d)
	}
}

func TestCache(t *testing.T) {
	answer := []config.Endpoint{ep("imap.example.com", 993, config.TLS), ep("smtp.example.com", 465, config.TLS)}
	f, p := &fakeFetcher{}, newFakeProber(answer...)
	r, clock := newTestResolver(nil, publicDNS(allHosts...), f, p)
	ctx := context.Background()

	first, err := r.Resolve(ctx, "alice@example.com")
	if err != nil {
		t.Fatal(err)
	}
	fetches, probes := f.callCount(), p.callCount()

	// Cached per domain: another address on it costs nothing and gets its
	// own username.
	clock.advance(59 * time.Minute)
	second, err := r.Resolve(ctx, "bob@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if f.callCount() != fetches || p.callCount() != probes {
		t.Fatal("cached domain was discovered again")
	}
	if second.Username != "bob@example.com" || second.IMAP != first.IMAP || second.Source != SourceGuess {
		t.Fatalf("cached result = %+v", second)
	}

	// Expired after an hour.
	clock.advance(time.Minute)
	if _, err := r.Resolve(ctx, "alice@example.com"); err != nil {
		t.Fatal(err)
	}
	if f.callCount() == fetches {
		t.Fatal("expired entry was not discovered again")
	}
}

func TestCacheFailureBriefly(t *testing.T) {
	f, p := &fakeFetcher{}, newFakeProber()
	r, clock := newTestResolver(nil, publicDNS(allHosts...), f, p)
	ctx := context.Background()
	if _, err := r.Resolve(ctx, "alice@example.org"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
	fetches := f.callCount()
	clock.advance(DefaultFailureTTL - time.Second)
	if _, err := r.Resolve(ctx, "alice@example.org"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
	if f.callCount() != fetches {
		t.Fatal("cached failure was retried")
	}
	clock.advance(time.Second)
	if _, err := r.Resolve(ctx, "alice@example.org"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
	if f.callCount() == fetches {
		t.Fatal("failure stayed cached past its TTL")
	}
}

func TestCancelledNotCached(t *testing.T) {
	answer := []config.Endpoint{ep("imap.example.com", 993, config.TLS), ep("smtp.example.com", 465, config.TLS)}
	f, p := &fakeFetcher{}, newFakeProber(answer...)
	r, _ := newTestResolver(nil, publicDNS(allHosts...), f, p)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := r.Resolve(ctx, "alice@example.com"); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	got, err := r.Resolve(context.Background(), "alice@example.com")
	if err != nil {
		t.Fatalf("after a cancelled attempt: %v", err)
	}
	if got.Source != SourceGuess {
		t.Fatalf("got %+v", got)
	}
}

func TestCacheConcurrent(t *testing.T) {
	var answer []config.Endpoint
	var hosts []string
	for i := range 4 {
		d := "d" + strconv.Itoa(i) + ".example.com"
		hosts = append(hosts, "imap."+d, "smtp."+d, "mail."+d)
		answer = append(answer, ep("imap."+d, 993, config.TLS), ep("smtp."+d, 465, config.TLS))
	}
	r, clock := newTestResolver(nil, publicDNS(hosts...), &fakeFetcher{}, newFakeProber(answer...))
	var wg sync.WaitGroup
	errs := make(chan error, 64)
	for i := range 64 {
		wg.Go(func() {
			d := "d" + strconv.Itoa(i%4) + ".example.com"
			if i%16 == 0 {
				clock.advance(30 * time.Minute)
			}
			got, err := r.Resolve(context.Background(), "alice@"+d)
			if err != nil {
				errs <- err
				return
			}
			if got.IMAP.Host != "imap."+d {
				errs <- fmt.Errorf("%s: got %+v", d, got)
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}

// The real fetcher, prober and SafeDialer, with fake DNS and connects
// recorded instead of made: every server discovery could find resolves to a
// private address, so no connection is attempted and nothing is found.
func TestResolveGuardEndToEnd(t *testing.T) {
	dns := newFakeDNS().
		host("autoconfig.example.com", "127.0.0.1").
		host("example.com", "10.0.0.5").
		host("srv-imap.example.com", "192.168.1.20").
		host("srv-smtp.example.com", "fd00::25").
		host("imap.example.com", "10.0.0.5").
		host("mail.example.com", "10.0.0.5").
		host("smtp.example.com", "100.64.0.9")
	dns.srv["_imaps._tcp.example.com"] = []*net.SRV{{Target: "srv-imap.example.com.", Port: 993}}
	dns.srv["_submissions._tcp.example.com"] = []*net.SRV{{Target: "srv-smtp.example.com.", Port: 465}}

	d := NewSafeDialer(dns)
	var mu sync.Mutex
	var attempts []string
	d.connect = func(_ context.Context, _, address string) (net.Conn, error) {
		mu.Lock()
		defer mu.Unlock()
		attempts = append(attempts, address)
		return nil, errors.New("test: connect recorded, not made")
	}
	r := New(nil, WithDNS(dns), WithLogger(discardLog),
		WithFetcher(newHTTPFetcher(d.DialContext, nil)), WithProber(mailProber{dial: d.DialContext}))
	r.stepTimeout = 2 * time.Second
	if _, err := r.Resolve(context.Background(), "alice@example.com"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
	if dns.lookupCount("autoconfig.example.com") == 0 || dns.lookupCount("imap.example.com") == 0 {
		t.Fatal("discovery did not reach the autoconfig and guess steps")
	}
	mu.Lock()
	defer mu.Unlock()
	if len(attempts) != 0 {
		t.Fatalf("connections attempted to %v", attempts)
	}
}

// An SRV target that looks public when first checked and resolves to
// loopback when the probe dials (DNS rebinding) is refused at dial time:
// the loopback listener named by the record sees no connection.
func TestResolveRebindingRefusedAtDial(t *testing.T) {
	addr, accepted := countingListener(t)
	_, p, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(p)
	if err != nil {
		t.Fatal(err)
	}
	dns := newFakeDNS().
		host("srv-imap.example.com", "192.0.2.10").host("srv-imap.example.com", "127.0.0.1").
		host("srv-smtp.example.com", "198.51.100.7").host("srv-smtp.example.com", "127.0.0.1")
	dns.srv["_imaps._tcp.example.com"] = []*net.SRV{{Target: "srv-imap.example.com.", Port: uint16(port)}}
	dns.srv["_submissions._tcp.example.com"] = []*net.SRV{{Target: "srv-smtp.example.com.", Port: uint16(port)}}
	r := New(nil, WithDNS(dns), WithLogger(discardLog))
	r.stepTimeout = 2 * time.Second
	if _, err := r.Resolve(context.Background(), "alice@example.com"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
	for _, h := range []string{"srv-imap.example.com", "srv-smtp.example.com"} {
		if n := dns.lookupCount(h); n < 2 {
			t.Fatalf("%s looked up %d times; the dial-time lookup did not happen", h, n)
		}
	}
	if n := accepted.Load(); n != 0 {
		t.Fatalf("listener accepted %d connections", n)
	}
}

// Discover finds a domain's servers even where the configuration names
// others, and never answers from the configuration.
func TestDiscoverDomain(t *testing.T) {
	cfg := mustConfig(t, `
default:
  imap: {host: "mail.example.net", port: 993, tls: "tls"}
  smtp: {host: "mail.example.net", port: 587, tls: "starttls"}
`)
	dns, f := publicDNS(allHosts...), &fakeFetcher{}
	p := newFakeProber(ep("imap.example.com", 993, config.TLS), ep("smtp.example.com", 465, config.TLS))
	r, _ := newTestResolver(cfg, dns, f, p)
	got, err := r.Discover(context.Background(), "Example.COM.")
	if err != nil {
		t.Fatal(err)
	}
	if got.IMAP != ep("imap.example.com", 993, config.TLS) || got.SMTP != ep("smtp.example.com", 465, config.TLS) || !got.Discovered() {
		t.Fatalf("Discover = %+v", got)
	}
	if _, err := r.Discover(context.Background(), "nowhere.example.org"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
	if _, err := r.Discover(context.Background(), "alice@example.com"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("an address: err = %v, want ErrNotFound", err)
	}
}
