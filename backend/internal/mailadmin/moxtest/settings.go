package moxtest

import (
	"encoding/base64"
	"encoding/json"
	"slices"
	"strings"
	"time"
)

// A domain's DKIM keys and report addresses, and the account settings only
// Eigenpost's fork of mox lets the administrator change: the junk filter, refused
// mail, how long sent mail is remembered, and suppressed addresses.

// reportAddress is where a domain's DMARC or TLS reports go, as mox's
// DomainConfig shows it.
type reportAddress struct {
	Localpart string
	Domain    string
	Account   string
	Mailbox   string
}

// selector is a DKIM selector as mox's DomainConfig shows it.
type selector struct {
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

// defaultHeaders stands in for mox's standard set of signed headers.
var defaultHeaders = []string{"From", "To", "Cc", "Subject", "Date", "Message-ID", "In-Reply-To", "References"}

func newSelector(name, domainName, algorithm, hash, expiration string) selector {
	sel := selector{
		Hash: hash, HashEffective: hash, HeadersEffective: defaultHeaders, Expiration: expiration,
		PrivateKeyFile: "dkim/" + name + "._domainkey." + domainName + ".privatekey.pkcs8.pem",
		Algorithm:      "rsa-2048",
	}
	if algorithm == "ed25519" {
		sel.Algorithm = "ed25519"
	}
	sel.Canonicalization.HeaderRelaxed = true
	sel.Canonicalization.BodyRelaxed = true
	return sel
}

// newDomain is a domain as mox's DomainAdd makes it: two keys named for the
// year, signing with the first, and reports delivered to accountName.
func newDomain(name, accountName string) *domain {
	year := time.Now().Format("2006")
	return &domain{
		aliases: map[string]*alias{},
		dmarc:   &reportAddress{Localpart: "dmarcreports", Account: accountName, Mailbox: "DMARC"},
		tlsrpt:  &reportAddress{Localpart: "tlsreports", Account: accountName, Mailbox: "TLSRPT"},
		dkim: map[string]selector{
			year + "a": newSelector(year+"a", name, "rsa", "sha256", "72h"),
			year + "b": newSelector(year+"b", name, "rsa", "sha256", "72h"),
		},
		sign: []string{year + "a"},
	}
}

// dkimRecords are the DNS records of the domain's keys, as mox writes them,
// each with a stand-in for its public key.
func (d *domain) dkimRecords(name string) []string {
	selectors := make([]string, 0, len(d.dkim))
	for s := range d.dkim {
		selectors = append(selectors, s)
	}
	slices.Sort(selectors)
	var out []string
	for _, s := range selectors {
		key := base64.StdEncoding.EncodeToString([]byte("fake public key " + s + "." + name))
		out = append(out, s+"._domainkey."+name+".   TXT \"v=DKIM1;h=sha256;p="+key+"\"")
	}
	return out
}

// DKIMSigning returns the selectors the domain signs with, in mox's order.
func (s *Server) DKIMSigning(domainName string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if d := s.domains[domainName]; d != nil {
		return slices.Clone(d.sign)
	}
	return nil
}

func (s *Server) domainConfig(p params) (any, *refusal) {
	name := strings.ToLower(p.str(0))
	d := s.domains[name]
	if d == nil {
		return nil, userError("looking up domain: no such domain")
	}
	conf := map[string]any{
		"Disabled": d.disabled, "Domain": map[string]string{"ASCII": name, "Unicode": ""},
		"DKIM":  map[string]any{"Selectors": d.dkim, "Sign": d.sign},
		"DMARC": d.dmarc, "TLSRPT": d.tlsrpt,
	}
	// Only Eigenpost's build of mox has the setting.
	if !s.upstream {
		conf["SecondFactor"] = d.secondFactor
	}
	return conf, nil
}

func (s *Server) domainDKIMAdd(p params) (any, *refusal) {
	name, sel, algorithm, hash := strings.ToLower(p.str(0)), strings.ToLower(p.str(1)), p.str(2), p.str(3)
	var lifetime time.Duration
	if err := json.Unmarshal(p[8], &lifetime); err != nil {
		return nil, &refusal{"sherpa:badParams", "bad lifetime"}
	}
	if sel == "" {
		return nil, userError("parsing selector: idna: invalid label")
	}
	if hash != "sha256" && hash != "sha1" {
		return nil, userError("adding dkim key: bad request: unknown hash algorithm %q", hash)
	}
	if algorithm != "rsa" && algorithm != "ed25519" {
		return nil, userError("adding dkim key: bad request: making dkim key: unknown algorithm")
	}
	d := s.domains[name]
	if d == nil {
		return nil, userError("adding dkim key: bad request: domain does not exist")
	}
	if _, ok := d.dkim[sel]; ok {
		return nil, userError("adding dkim key: bad request: selector already exists for domain")
	}
	d.dkim[sel] = newSelector(sel, name, algorithm, hash, lifetime.String())
	return nil, nil
}

// domainDKIMSave takes every selector the domain has, no more, and which of
// them sign, as mox does; the keys themselves stay.
func (s *Server) domainDKIMSave(p params) (any, *refusal) {
	var selectors map[string]selector
	if err := json.Unmarshal(p[1], &selectors); err != nil {
		return nil, &refusal{"sherpa:badParams", "bad selectors"}
	}
	sign := p.strs(2)
	if sign == nil {
		return nil, &refusal{"sherpa:badParams", "bad sign"}
	}
	for _, name := range sign {
		if _, ok := selectors[name]; !ok {
			return nil, userError("checking selectors: cannot sign unknown selector %q", name)
		}
	}
	d := s.domains[strings.ToLower(p.str(0))]
	if d == nil {
		return nil, userError("saving dkim selector for domain: bad request: domain not present")
	}
	if len(selectors) != len(d.dkim) {
		return nil, userError("checking selectors: cannot add/remove dkim selectors with this function")
	}
	for name := range selectors {
		if _, ok := d.dkim[name]; !ok {
			return nil, userError("checking selectors: unknown selector %q", name)
		}
	}
	for name, nsel := range selectors {
		osel := d.dkim[name]
		osel.Hash, osel.HashEffective = nsel.Hash, nsel.Hash
		osel.Canonicalization = nsel.Canonicalization
		osel.DontSealHeaders = nsel.DontSealHeaders
		osel.Expiration = nsel.Expiration
		if !slices.Equal(osel.HeadersEffective, nsel.Headers) {
			osel.Headers, osel.HeadersEffective = nsel.Headers, nsel.Headers
		}
		d.dkim[name] = osel
	}
	d.sign = sign
	return nil, nil
}

func (s *Server) domainDKIMRemove(p params) (any, *refusal) {
	d := s.domains[strings.ToLower(p.str(0))]
	if d == nil {
		return nil, userError("removing dkim key: bad request: domain does not exist")
	}
	sel := strings.ToLower(p.str(1))
	if _, ok := d.dkim[sel]; !ok {
		return nil, userError("removing dkim key: bad request: selector does not exist for domain")
	}
	delete(d.dkim, sel)
	d.sign = slices.DeleteFunc(d.sign, func(name string) bool { return name == sel })
	return nil, nil
}

func (s *Server) domainDMARCAddressSave(p params) (any, *refusal) {
	return s.reportAddressSave(p, "DMARC", func(d *domain) **reportAddress { return &d.dmarc })
}

func (s *Server) domainTLSRPTAddressSave(p params) (any, *refusal) {
	return s.reportAddressSave(p, "TLSRPT", func(d *domain) **reportAddress { return &d.tlsrpt })
}

// reportAddressSave sets one of the domain's report addresses; an empty local
// part asks for none. mox's configuration check refuses an account it
// doesn't have.
func (s *Server) reportAddressSave(p params, kind string, field func(*domain) **reportAddress) (any, *refusal) {
	name := strings.ToLower(p.str(0))
	d := s.domains[name]
	what := "saving " + strings.ToLower(kind) + " reporting address/settings for domain"
	if d == nil {
		return nil, userError("%s: bad request: domain not present", what)
	}
	localpart, account := p.str(1), p.str(3)
	if localpart == "" {
		*field(d) = nil
		return nil, nil
	}
	if s.accounts[account] == nil {
		return nil, userError("%s: config error: domain %s: %s account %q does not exist", what, name, kind, account)
	}
	*field(d) = &reportAddress{Localpart: localpart, Domain: p.str(2), Account: account, Mailbox: p.str(4)}
	return nil, nil
}

// AccountSettings are the settings of an account Eigenpost's fork lets the
// administrator change, as last saved.
type AccountSettings struct {
	RejectsMailbox string
	KeepRejects    bool
	// JunkFilter is the filter's settings by mox's names, nil when it is off.
	JunkFilter          map[string]any
	KeepRetiredMessages time.Duration
	KeepRetiredWebhooks time.Duration
}

// Settings returns the account's settings, or false when there is no such
// account.
func (s *Server) Settings(accountName string) (AccountSettings, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a := s.accounts[accountName]
	if a == nil {
		return AccountSettings{}, false
	}
	return AccountSettings{
		RejectsMailbox: a.rejectsMailbox, KeepRejects: a.keepRejects, JunkFilter: a.junk,
		KeepRetiredMessages: time.Duration(a.keepRetiredMessages), KeepRetiredWebhooks: time.Duration(a.keepRetiredWebhooks),
	}, true
}

// SetKeepRetiredWebhooks sets how long the account keeps finished webhooks,
// which nothing in Eigenpost changes.
func (s *Server) SetKeepRetiredWebhooks(accountName string, period time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if a := s.accounts[accountName]; a != nil {
		a.keepRetiredWebhooks = int64(period)
	}
}

// Suppression is an address an account's mail is no longer sent to.
type Suppression struct {
	Address string
	Reason  string
	Manual  bool
	Created time.Time
}

// Suppress adds address to the account's suppressed addresses.
func (s *Server) Suppress(accountName string, sup Suppression) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if a := s.accounts[accountName]; a != nil {
		if sup.Created.IsZero() {
			sup.Created = time.Now()
		}
		a.suppressions = append(a.suppressions, sup)
	}
}

// account is the account named in p[0], or mox's refusal for one it
// doesn't have.
func (s *Server) account(p params) (*account, *refusal) {
	a := s.accounts[p.str(0)]
	if a == nil {
		return nil, userError("looking up account: no such account")
	}
	return a, nil
}

func (s *Server) accountSuppressionList(p params) (any, *refusal) {
	a, failed := s.account(p)
	if failed != nil {
		return nil, failed
	}
	out := []map[string]any{}
	for i, sup := range a.suppressions {
		out = append(out, map[string]any{
			"ID": i + 1, "Created": sup.Created, "Account": p.str(0), "BaseAddress": strings.ToLower(sup.Address),
			"OriginalAddress": sup.Address, "Manual": sup.Manual, "Reason": sup.Reason,
		})
	}
	return out, nil
}

func (s *Server) accountSuppressionRemove(p params) (any, *refusal) {
	a, failed := s.account(p)
	if failed != nil {
		return nil, failed
	}
	address := p.str(1)
	if !strings.Contains(address, "@") {
		return nil, userError("parsing address: invalid email address: expected @")
	}
	before := len(a.suppressions)
	a.suppressions = slices.DeleteFunc(a.suppressions, func(sup Suppression) bool { return strings.EqualFold(sup.Address, address) })
	if len(a.suppressions) == before {
		return nil, userError("remove suppression: absent")
	}
	return nil, nil
}

func (s *Server) accountJunkFilterSave(p params) (any, *refusal) {
	a, failed := s.account(p)
	if failed != nil {
		return nil, failed
	}
	var filter map[string]any
	if err := json.Unmarshal(p[1], &filter); err != nil {
		return nil, &refusal{"sherpa:badParams", "bad junkFilter"}
	}
	if filter != nil {
		// Only the administrator's own configuration changes three-word
		// statistics, as in mox.
		threegrams := false
		if a.junk != nil {
			threegrams, _ = a.junk["Threegrams"].(bool)
		}
		filter["Threegrams"] = threegrams
	}
	a.junk = filter
	return nil, nil
}

func (s *Server) accountRejectsSave(p params) (any, *refusal) {
	a, failed := s.account(p)
	if failed != nil {
		return nil, failed
	}
	a.rejectsMailbox, a.keepRejects = p.str(1), p.boolean(2)
	return nil, nil
}

func (s *Server) accountKeepRetiredPeriodsSave(p params) (any, *refusal) {
	a, failed := s.account(p)
	if failed != nil {
		return nil, failed
	}
	var messages, webhooks int64
	if json.Unmarshal(p[1], &messages) != nil || json.Unmarshal(p[2], &webhooks) != nil {
		return nil, &refusal{"sherpa:badParams", "bad period"}
	}
	a.keepRetiredMessages, a.keepRetiredWebhooks = messages, webhooks
	return nil, nil
}
