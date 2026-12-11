package mailadmin

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
)

// A domain's own settings on mox: the keys it signs mail with and where other
// servers send their reports about it.

// MoxDomainConfig is what Eigenpost reads of a domain's settings.
type MoxDomainConfig struct {
	// DKIMKeys are the domain's signing keys, sorted by selector.
	DKIMKeys []MoxDKIMKey
	// DMARCReports and TLSReports are where reports about the domain are
	// delivered, nil when the domain asks for none.
	DMARCReports *MoxReportAddress
	TLSReports   *MoxReportAddress
	// SecondFactorRequired means the domain's mailboxes sign in with a second
	// factor, and mail apps with app passwords only. A mox without second
	// factors never requires one.
	SecondFactorRequired bool
	// SecondFactorSupported is whether the server has the setting at all:
	// the Eigenpost build of mox does, an upstream one doesn't.
	SecondFactorSupported bool
}

// MoxDKIMKey is one of a domain's DKIM keys. Its public half is in the
// domain's DNS records, under the selector.
type MoxDKIMKey struct {
	Selector string
	// Signing is whether outgoing mail is signed with it; a key that isn't is
	// a spare, or one on its way out.
	Signing bool
}

// MoxReportAddress is an address reports are sent to, and where mox files
// them: the account and the mailbox in it.
type MoxReportAddress struct {
	Localpart string
	// Domain is the address's domain, "" for the domain itself.
	Domain  string
	Account string
	Mailbox string
}

// moxSelector is a DKIM selector as mox's DomainConfig shows it. It is kept
// whole so that changing which keys sign hands mox every key back as it was.
type moxSelector struct {
	Hash             string
	HashEffective    string
	Canonicalization struct{ HeaderRelaxed, BodyRelaxed bool }
	Headers          []string
	HeadersEffective []string
	DontSealHeaders  bool
	Expiration       string
	PrivateKeyFile   string
	Algorithm        string
}

type moxDomainConfig struct {
	DKIM struct {
		Selectors map[string]moxSelector
		Sign      []string
	}
	DMARC  *MoxReportAddress
	TLSRPT *MoxReportAddress
	// SecondFactor is "required", or "optional" or "" for not; nil from a
	// mox without the setting.
	SecondFactor *string
}

func (m *Mox) domainConfig(ctx context.Context, domain string) (moxDomainConfig, error) {
	var answer moxDomainConfig
	if err := m.call(ctx, "DomainConfig", []any{domain}, &answer); err != nil {
		return moxDomainConfig{}, err
	}
	return answer, nil
}

// DomainConfig returns the domain's signing keys and report addresses, or
// ErrNotFound.
func (m *Mox) DomainConfig(ctx context.Context, domain string) (MoxDomainConfig, error) {
	conf, err := m.domainConfig(ctx, domain)
	if err != nil {
		return MoxDomainConfig{}, err
	}
	keys := make([]MoxDKIMKey, 0, len(conf.DKIM.Selectors))
	for selector := range conf.DKIM.Selectors {
		keys = append(keys, MoxDKIMKey{Selector: selector, Signing: slices.Contains(conf.DKIM.Sign, selector)})
	}
	slices.SortFunc(keys, func(a, b MoxDKIMKey) int { return strings.Compare(a.Selector, b.Selector) })
	return MoxDomainConfig{DKIMKeys: keys, DMARCReports: conf.DMARC, TLSReports: conf.TLSRPT,
		SecondFactorRequired:  conf.SecondFactor != nil && *conf.SecondFactor == "required",
		SecondFactorSupported: conf.SecondFactor != nil,
	}, nil
}

// SetDomainSecondFactor makes the domain's mailboxes need a second factor, or
// not. ErrNotFound for a domain the server doesn't serve, ErrNotSupported on a
// mox without second factors.
func (m *Mox) SetDomainSecondFactor(ctx context.Context, domain string, required bool) error {
	setting := "optional"
	if required {
		setting = "required"
	}
	return m.call(ctx, "DomainSecondFactorSave", []any{domain, setting}, nil)
}

// New DKIM keys are made as mox's own page makes them by default: RSA, which
// every receiving server checks (not all know ed25519), SHA-256, relaxed
// canonicalization, sealed headers, mox's standard header set, and signatures
// valid for three days, the same as the keys mox makes with a domain.
const (
	dkimAlgorithm = "rsa"
	dkimHash      = "sha256"
	dkimLifetime  = 72 * time.Hour
)

// DKIMAdd has mox make a new key for the domain under selector. It doesn't
// sign until DKIMSign says so, so its DNS record can be published first. It
// returns ErrAddressTaken when the selector is in use and ErrNotFound for a
// domain the server doesn't serve.
func (m *Mox) DKIMAdd(ctx context.Context, domain, selector string) error {
	// mox reads a time.Duration as nanoseconds.
	return m.call(ctx, "DomainDKIMAdd", []any{domain, selector, dkimAlgorithm, dkimHash, true, true, true, []string{}, int64(dkimLifetime)}, nil)
}

// DKIMSign makes the domain sign with exactly the keys in selectors, each of
// which it must have; its keys are otherwise left as they are.
func (m *Mox) DKIMSign(ctx context.Context, domain string, selectors []string) error {
	conf, err := m.domainConfig(ctx, domain)
	if err != nil {
		return err
	}
	for _, s := range selectors {
		if _, ok := conf.DKIM.Selectors[s]; !ok {
			return fmt.Errorf("%w: no DKIM key %q", ErrNotFound, s)
		}
	}
	keep := make(map[string]moxSelector, len(conf.DKIM.Selectors))
	for name, sel := range conf.DKIM.Selectors {
		// mox's own page sends the effective values back: a selector without
		// its own headers or hash then keeps mox's defaults.
		sel.Hash = sel.HashEffective
		sel.Headers = sel.HeadersEffective
		sel.PrivateKeyFile = ""
		keep[name] = sel
	}
	if selectors == nil {
		selectors = []string{}
	}
	return m.call(ctx, "DomainDKIMSave", []any{domain, keep, selectors}, nil)
}

// DKIMRemove removes the domain's key under selector, and stops signing with
// it if it did; ErrNotFound when there is no such key. Mail already signed
// with it fails its DKIM check once its DNS record goes too.
func (m *Mox) DKIMRemove(ctx context.Context, domain, selector string) error {
	return m.call(ctx, "DomainDKIMRemove", []any{domain, selector}, nil)
}

// SetDMARCReportAddress sets where DMARC reports about the domain go; a zero
// address asks for none. The account must exist on the server, or mox
// refuses with *ErrRejected.
func (m *Mox) SetDMARCReportAddress(ctx context.Context, domain string, to MoxReportAddress) error {
	return m.call(ctx, "DomainDMARCAddressSave", []any{domain, to.Localpart, to.Domain, to.Account, to.Mailbox}, nil)
}

// SetTLSReportAddress sets where TLS reports about the domain go, as
// SetDMARCReportAddress does for DMARC.
func (m *Mox) SetTLSReportAddress(ctx context.Context, domain string, to MoxReportAddress) error {
	return m.call(ctx, "DomainTLSRPTAddressSave", []any{domain, to.Localpart, to.Domain, to.Account, to.Mailbox}, nil)
}

// ReportMailboxes lists, sorted and once each, the mailboxes mox files the
// DMARC and TLS reports about any of its domains in when account receives
// them. The host-wide TLS reports are left out: mox's administration
// interface doesn't show where they go.
func (m *Mox) ReportMailboxes(ctx context.Context, account string) ([]string, error) {
	var answer []struct {
		DMARC  *MoxReportAddress
		TLSRPT *MoxReportAddress
	}
	if err := m.call(ctx, "Domains", nil, &answer); err != nil {
		return nil, err
	}
	out := []string{}
	for _, d := range answer {
		for _, to := range []*MoxReportAddress{d.DMARC, d.TLSRPT} {
			if to != nil && to.Account == account && to.Mailbox != "" && !slices.Contains(out, to.Mailbox) {
				out = append(out, to.Mailbox)
			}
		}
	}
	slices.Sort(out)
	return out, nil
}
