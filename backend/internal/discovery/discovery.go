package discovery

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/eigenpost/webmail/backend/internal/smtp"
)

// ErrNotFound reports that no step found both an IMAP and an SMTP server
// for the address's domain.
var ErrNotFound = errors.New("discovery: no mail servers found")

// Source says where a Result came from.
type Source string

// The sources, in the order Resolve tries them.
const (
	SourceConfigured Source = "configured" // a `servers` entry
	SourceDefault    Source = "default"    // the `default` server
	SourceAutoconfig Source = "autoconfig"
	SourceSRV        Source = "srv"
	SourceGuess      Source = "guess"
)

// Result is the servers and login name for one address.
type Result struct {
	IMAP config.Endpoint
	SMTP config.Endpoint
	// Username is what to log in to both servers with: the full address,
	// or its local part when the config entry or autoconfig says so.
	Username string
	Source   Source
}

// Overrides reports whether the result must replace an account's stored
// settings at sign-in: a `servers` entry or the bundled server does, not
// `default` and not discovery.
func (r Result) Overrides() bool { return r.Source == SourceConfigured || r.Source == SourceBundled }

// Discovered reports whether the result came from discovery rather than the
// operator's configuration. Discovered servers are public by construction
// (every discovery connection went through SafeDialer).
func (r Result) Discovered() bool {
	return r.Source != SourceConfigured && r.Source != SourceDefault && r.Source != SourceBundled
}

// Prober checks that a server answers, without logging in.
type Prober interface {
	ProbeIMAP(ctx context.Context, e config.Endpoint) error
	ProbeSMTP(ctx context.Context, e config.Endpoint) error
}

// mailProber probes through the IMAP engine and go-smtp, dialing with the
// guarded dialer.
type mailProber struct{ dial imap.DialFunc }

func (p mailProber) ProbeIMAP(ctx context.Context, e config.Endpoint) error {
	return imap.Probe(ctx, p.dial, e.Host, e.Port, imap.TLSMode(e.TLS))
}

func (p mailProber) ProbeSMTP(ctx context.Context, e config.Endpoint) error {
	return smtp.Probe(ctx, p.dial, e.Host, e.Port, imap.TLSMode(e.TLS))
}

// Defaults. A failure is cached briefly so a burst of
// sign-ins for an unknown domain costs one round of lookups, not one each.
const (
	DefaultStepTimeout = 5 * time.Second
	DefaultCacheTTL    = time.Hour
	DefaultFailureTTL  = time.Minute
	maxCacheEntries    = 4096
)

// Resolver finds the mail servers for an address: the operator's
// configuration first, then discovery. It is safe for concurrent use.
type Resolver struct {
	cfg         *config.Config
	dns         DNS
	fetch       Fetcher
	probe       Prober
	sieveProbe  SieveProbe
	now         func() time.Time
	log         *slog.Logger
	stepTimeout time.Duration
	cacheTTL    time.Duration
	failureTTL  time.Duration
	intn        func(int) int

	// bundledList reads the bundled server's domains; nil without one.
	bundledList BundledDomains

	mu    sync.Mutex
	cache map[string]cacheEntry
	// bundled is the bundled server's domains as last read.
	bundled map[string]bool
	// bundledRead says the bundled server's domains have been read at least
	// once: until then an empty list means not known, not none.
	bundledRead bool
}

type cacheEntry struct {
	found   found
	err     error // ErrNotFound for a cached failure
	expires time.Time
}

// found is a discovery result before the address is applied.
type found struct {
	imap     config.Endpoint
	smtp     config.Endpoint
	username config.UsernameForm
	source   Source
}

// Option configures a Resolver.
type Option func(*Resolver)

// WithDNS sets the resolver for SRV and host lookups, including the guarded
// dialer's (net.DefaultResolver by default).
func WithDNS(d DNS) Option { return func(r *Resolver) { r.dns = d } }

// WithFetcher replaces the autoconfig HTTPS fetcher.
func WithFetcher(f Fetcher) Option { return func(r *Resolver) { r.fetch = f } }

// WithProber replaces the IMAP/SMTP greeting probe.
func WithProber(p Prober) Option { return func(r *Resolver) { r.probe = p } }

// WithClock sets the clock the cache uses.
func WithClock(now func() time.Time) Option { return func(r *Resolver) { r.now = now } }

// WithLogger sets the logger (slog.Default by default).
func WithLogger(l *slog.Logger) Option { return func(r *Resolver) { r.log = l } }

// New returns a Resolver for cfg (nil means no configured servers). Unless
// replaced by options, discovery uses the system resolver, and both the
// autoconfig fetch and the probes (IMAP, SMTP and ManageSieve) connect
// through a SafeDialer.
func New(cfg *config.Config, opts ...Option) *Resolver {
	r := &Resolver{
		cfg:         cfg,
		now:         time.Now,
		stepTimeout: DefaultStepTimeout,
		cacheTTL:    DefaultCacheTTL,
		failureTTL:  DefaultFailureTTL,
		intn:        rand.IntN,
		cache:       make(map[string]cacheEntry),
	}
	for _, o := range opts {
		o(r)
	}
	if r.dns == nil {
		r.dns = net.DefaultResolver
	}
	if r.fetch == nil || r.probe == nil || r.sieveProbe == nil {
		d := NewSafeDialer(r.dns)
		if r.fetch == nil {
			r.fetch = newHTTPFetcher(d.DialContext, nil)
		}
		if r.probe == nil {
			r.probe = mailProber{dial: d.DialContext}
		}
		if r.sieveProbe == nil {
			r.sieveProbe = guardedSieveProbe(d.DialContext)
		}
	}
	if r.log == nil {
		r.log = slog.Default()
	}
	return r
}

// ConfiguredOnly returns the operator's server for the address's domain (a
// `servers` entry, then the bundled server, then `default`) without any
// network access, or
// ErrNotFound. Callers use it when discovery must not run, e.g. a domain
// outside a non-empty sign-in allow list.
func (r *Resolver) ConfiguredOnly(address string) (Result, error) {
	addr, err := config.NormalizeAddress(address)
	if err != nil {
		return Result{}, fmt.Errorf("discovery: %w", err)
	}
	if f, ok := r.configured(domainOf(addr)); ok {
		return f.result(addr), nil
	}
	return Result{}, ErrNotFound
}

// Resolve returns the servers for the address, trying in order and
// stopping at the first that yields both IMAP and SMTP: the configuration
// (ConfiguredOnly), then, for an unconfigured domain, the discovery cache,
// autoconfig (both URLs), RFC 6186 SRV and guesses. Each discovery step
// has its own time limit; ctx bounds the whole. Nothing found is
// ErrNotFound; a ctx that ended is its error, and is never cached.
//
// Resolve does not apply the access lists: the caller decides whether
// discovery may run for this address (use ConfiguredOnly when it may not).
func (r *Resolver) Resolve(ctx context.Context, address string) (Result, error) {
	addr, err := config.NormalizeAddress(address)
	if err != nil {
		return Result{}, fmt.Errorf("discovery: %w", err)
	}
	domain := domainOf(addr)
	if f, ok := r.configured(domain); ok {
		return f.result(addr), nil
	}
	if e, ok := r.cached(domain); ok {
		if e.err != nil {
			return Result{}, e.err
		}
		return e.found.result(addr), nil
	}

	f, ok := r.discover(ctx, addr, domain)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return Result{}, fmt.Errorf("discovery: %w", ctxErr)
	}
	if !ok {
		r.store(domain, cacheEntry{err: ErrNotFound, expires: r.now().Add(r.failureTTL)})
		r.log.Info("discovery: no servers found", "domain", domain)
		return Result{}, ErrNotFound
	}
	r.store(domain, cacheEntry{found: f, expires: r.now().Add(r.cacheTTL)})
	r.log.Info("discovery: servers found", "domain", domain, "source", f.source,
		"imapHost", f.imap.Host, "smtpHost", f.smtp.Host)
	return f.result(addr), nil
}

// Discover finds a domain's servers by discovery alone (autoconfig, SRV
// records, the usual host names), without the configuration or the cache:
// what setup offers for a mail server Eigenpost didn't install. Like every
// discovery connection, it reaches only public addresses.
func (r *Resolver) Discover(ctx context.Context, domain string) (Result, error) {
	domain = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(domain)), ".")
	if domain == "" || strings.ContainsAny(domain, "@/ ") {
		return Result{}, ErrNotFound
	}
	f, ok := r.discover(ctx, "postmaster@"+domain, domain)
	if err := ctx.Err(); err != nil {
		return Result{}, fmt.Errorf("discovery: %w", err)
	}
	if !ok {
		return Result{}, ErrNotFound
	}
	return f.result("postmaster@" + domain), nil
}

func (r *Resolver) configured(domain string) (found, bool) {
	if r.cfg == nil {
		return found{}, false
	}
	s, ok := r.cfg.ServerFor(domain)
	if ok && !s.IsDefault {
		return found{imap: s.IMAP, smtp: s.SMTP, username: s.Username, source: SourceConfigured}, true
	}
	// The operator named the bundled server's domains by creating them on it,
	// so they come before `default`, which is for domains nobody named.
	if f, ok := r.bundledServer(domain); ok {
		return f, true
	}
	if !ok {
		return found{}, false
	}
	return found{imap: s.IMAP, smtp: s.SMTP, username: s.Username, source: SourceDefault}, true
}

func (f found) result(addr string) Result {
	user := addr
	if f.username == config.UsernameLocalPart {
		user, _, _ = strings.Cut(addr, "@")
	}
	return Result{IMAP: f.imap, SMTP: f.smtp, Username: user, Source: f.source}
}

func domainOf(addr string) string {
	_, d, _ := strings.Cut(addr, "@")
	return d
}

// --- cache ---

func (r *Resolver) cached(domain string) (cacheEntry, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.cache[domain]
	if !ok {
		return cacheEntry{}, false
	}
	if !r.now().Before(e.expires) {
		delete(r.cache, domain)
		return cacheEntry{}, false
	}
	return e, true
}

func (r *Resolver) store(domain string, e cacheEntry) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.cache[domain]; !ok && len(r.cache) >= maxCacheEntries {
		now := r.now()
		for d, old := range r.cache {
			if !now.Before(old.expires) {
				delete(r.cache, d)
			}
		}
		if len(r.cache) >= maxCacheEntries {
			return
		}
	}
	r.cache[domain] = e
}

// --- discovery steps ---

func (r *Resolver) discover(ctx context.Context, addr, domain string) (found, bool) {
	for _, u := range autoconfigURLs(addr, domain) {
		if f, ok := r.autoconfigStep(ctx, u); ok {
			return f, true
		}
		if ctx.Err() != nil {
			return found{}, false
		}
	}
	steps := []struct {
		source Source
		cands  func(context.Context) ([]candidate, []candidate)
	}{
		{SourceSRV, func(ctx context.Context) ([]candidate, []candidate) {
			return srvCandidates(ctx, r.dns, domain, imapServices, r.intn),
				srvCandidates(ctx, r.dns, domain, smtpServices, r.intn)
		}},
		{SourceGuess, func(context.Context) ([]candidate, []candidate) { return guesses(domain) }},
	}
	for _, s := range steps {
		stepCtx, cancel := context.WithTimeout(ctx, r.stepTimeout)
		imapC, smtpC := s.cands(stepCtx)
		f, ok := r.pickBoth(stepCtx, imapC, smtpC, s.source)
		cancel()
		if ok {
			return f, true
		}
		if ctx.Err() != nil {
			return found{}, false
		}
	}
	return found{}, false
}

func (r *Resolver) autoconfigStep(ctx context.Context, u string) (found, bool) {
	stepCtx, cancel := context.WithTimeout(ctx, r.stepTimeout)
	defer cancel()
	body, err := r.fetch.Fetch(stepCtx, u)
	if err != nil {
		r.log.Debug("discovery: autoconfig fetch failed", "error", err)
		return found{}, false
	}
	imapC, smtpC, err := parseAutoconfig(body)
	if err != nil {
		r.log.Debug("discovery: autoconfig unreadable", "error", err)
		return found{}, false
	}
	return r.pickBoth(stepCtx, imapC, smtpC, SourceAutoconfig)
}

// guesses are the conventional host names, in order.
func guesses(domain string) (imapC, smtpC []candidate) {
	ep := func(host string, port int, mode config.TLSMode) candidate {
		return candidate{endpoint: config.Endpoint{Host: host + "." + domain, Port: port, TLS: mode}, username: config.UsernameEmail}
	}
	imapC = []candidate{ep("imap", 993, config.TLS), ep("mail", 993, config.TLS)}
	smtpC = []candidate{
		ep("smtp", 465, config.TLS), ep("smtp", 587, config.StartTLS),
		ep("mail", 465, config.TLS), ep("mail", 587, config.StartTLS),
	}
	return imapC, smtpC
}

// pickBoth finds the first answering IMAP and SMTP candidates, both lists
// at once. The username form is the IMAP candidate's.
func (r *Resolver) pickBoth(ctx context.Context, imapC, smtpC []candidate, src Source) (found, bool) {
	if len(imapC) == 0 || len(smtpC) == 0 {
		return found{}, false
	}
	var (
		wg         sync.WaitGroup
		im, sm     candidate
		imOK, smOK bool
	)
	wg.Go(func() { im, imOK = r.first(ctx, imapC, r.probe.ProbeIMAP) })
	wg.Go(func() { sm, smOK = r.first(ctx, smtpC, r.probe.ProbeSMTP) })
	wg.Wait()
	if !imOK || !smOK {
		return found{}, false
	}
	return found{imap: im.endpoint, smtp: sm.endpoint, username: im.username, source: src}, true
}

// first probes every candidate at once and returns the earliest in list
// order that answers. It returns only after every probe has finished: the
// rest are cancelled once the answer is known.
func (r *Resolver) first(ctx context.Context, cands []candidate, probe func(context.Context, config.Endpoint) error) (candidate, bool) {
	ctx, cancel := context.WithCancel(ctx)
	done := make([]chan bool, len(cands))
	var wg sync.WaitGroup
	defer func() {
		cancel()
		wg.Wait()
	}()
	for i, c := range cands {
		done[i] = make(chan bool, 1)
		wg.Go(func() { done[i] <- r.try(ctx, c, probe) })
	}
	for i, c := range cands {
		if <-done[i] {
			return c, true
		}
	}
	return candidate{}, false
}

// try checks one candidate: an early look at its addresses, then the probe
// (whose dialer checks the address again at connect time).
func (r *Resolver) try(ctx context.Context, c candidate, probe func(context.Context, config.Endpoint) error) bool {
	if !publicHost(ctx, r.dns, c.endpoint.Host) {
		r.log.Debug("discovery: server not public", "host", c.endpoint.Host)
		return false
	}
	if err := probe(ctx, c.endpoint); err != nil {
		r.log.Debug("discovery: probe failed", "host", c.endpoint.Host, "port", c.endpoint.Port, "error", err)
		return false
	}
	return true
}
