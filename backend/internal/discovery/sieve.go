package discovery

import (
	"context"
	"time"

	"github.com/imapio/imapio/backend/internal/config"
	"github.com/imapio/imapio/backend/internal/imap"
	"github.com/imapio/imapio/backend/internal/sieve"
)

// SieveTimeout bounds Sieve discovery as a whole (specs/023 R1).
const SieveTimeout = 3 * time.Second

// sievePort is ManageSieve's registered port (RFC 5804 §1.8).
const sievePort = 4190

// SieveProbe checks that a ManageSieve server answers, without logging in.
type SieveProbe func(ctx context.Context, e config.Endpoint) error

// WithSieveProbe replaces the ManageSieve greeting probe.
func WithSieveProbe(p SieveProbe) Option { return func(r *Resolver) { r.sieveProbe = p } }

// guardedSieveProbe probes through the guarded dialer.
func guardedSieveProbe(dial imap.DialFunc) SieveProbe {
	return func(ctx context.Context, e config.Endpoint) error {
		return sieve.Probe(ctx, dial, e.Host, e.Port, imap.TLSMode(e.TLS))
	}
}

// Sieve finds the ManageSieve server for an account (specs/023 R1): the
// `sieve` of the operator's server for domain (a `servers` entry, else
// `default`), else the domain's `_sieve._tcp` SRV record, else imapHost on
// port 4190 with STARTTLS. Discovered servers are probed through the
// guarded dialer, all within SieveTimeout. domain may be empty (an account
// whose login is not an address): only imapHost is tried then. false means
// there is no Sieve server.
func (r *Resolver) Sieve(ctx context.Context, domain, imapHost string) (config.Endpoint, bool) {
	if domain != "" && r.cfg != nil {
		if s, ok := r.cfg.ServerFor(domain); ok && s.Sieve != nil {
			return *s.Sieve, true
		}
	}
	ctx, cancel := context.WithTimeout(ctx, SieveTimeout)
	defer cancel()

	var cands []candidate
	if domain != "" {
		cands = srvCandidates(ctx, r.dns, domain, []srvService{{"sieve", config.StartTLS}}, r.intn)
	}
	if host, ok := cleanHost(imapHost); ok {
		cands = append(cands, candidate{endpoint: config.Endpoint{Host: host, Port: sievePort, TLS: config.StartTLS}})
	}
	if len(cands) == 0 {
		return config.Endpoint{}, false
	}
	c, ok := r.first(ctx, cands, r.sieveProbe)
	if !ok {
		r.log.Info("discovery: no sieve server found", "domain", domain)
		return config.Endpoint{}, false
	}
	r.log.Info("discovery: sieve server found", "domain", domain, "host", c.endpoint.Host, "port", c.endpoint.Port)
	return c.endpoint, true
}
