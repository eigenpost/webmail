package discovery

import (
	"context"
	"time"

	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/eigenpost/webmail/backend/internal/sieve"
)

// SieveTimeout bounds Sieve discovery as a whole.
const SieveTimeout = 3 * time.Second

// sievePort is ManageSieve's registered port (RFC 5804 §1.8).
const sievePort = 4190

// SieveProbe checks that a ManageSieve server answers, without logging in.
type SieveProbe func(ctx context.Context, e config.Endpoint) error

// guardedSieveProbe probes through the guarded dialer.
func guardedSieveProbe(dial imap.DialFunc) SieveProbe {
	return func(ctx context.Context, e config.Endpoint) error {
		return sieve.Probe(ctx, dial, e.Host, e.Port, imap.TLSMode(e.TLS))
	}
}

// ConfiguredSieve reports, without the network, whether the operator's
// configuration names a Sieve server for the mail server at imapHost.
func (r *Resolver) ConfiguredSieve(imapHost string) bool {
	return r.cfg.SieveAtIMAPHost(imapHost)
}

// Sieve finds the ManageSieve server for an account: the
// `sieve` of the operator's server for domain (a `servers` entry, else
// `default`), else the domain's `_sieve._tcp` SRV record, else imapHost on
// port 4190 with STARTTLS. Discovered servers are probed through the
// guarded dialer, all within SieveTimeout. domain may be empty (an account
// whose login is not an address): only imapHost is tried then. false means
// there is no Sieve server. A domain on the bundled server gets its `sieve`,
// and none when the bundled block names none.
func (r *Resolver) Sieve(ctx context.Context, domain, imapHost string) (config.Endpoint, bool) {
	if domain != "" && r.cfg != nil {
		s, ok := r.cfg.ServerFor(domain)
		if ok && !s.IsDefault && s.Sieve != nil {
			return *s.Sieve, true
		}
		if _, bundled := r.bundledServer(domain); bundled {
			if b, _ := r.cfg.Bundled(); b.Sieve != nil {
				return *b.Sieve, true
			}
			return config.Endpoint{}, false
		}
		if ok && s.Sieve != nil {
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
