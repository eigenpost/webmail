package mailadmin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"slices"
	"strings"
	"time"
)

// checkTimeout is longer than callTimeout: checking a domain makes many DNS
// lookups and connections from the mail server, each with its own wait.
const checkTimeout = time.Minute

// redacted replaces a secret in anything the server says back.
const redacted = "[redacted]"

// Mox talks to mox's administration interface: JSON calls over HTTP with a
// session the client keeps itself, logging in with the administrator password
// whenever the server has none for it.
type Mox struct {
	client *http.Client
	api    string
	// accountAPI is mox's account interface, beside the administration one,
	// where a person acts as themselves.
	accountAPI string
	password   string
	// session holds the CSRF token of the current session; taking it from the
	// channel is the right to log in again, so only one caller does at a time.
	session chan string
	// turn is held for each HTTP call, so the client never has two calls at
	// mox at once: in testing, mox stopped answering for minutes when several
	// clients added and removed accounts at the same time.
	turn chan struct{}
	// checks is the lane domain checks take instead of turn. A check waits
	// seconds on DNS inside mox while changing nothing, and mox answered other
	// calls at once beside four running checks; in turn's lane it held up
	// every other call for as long as it took.
	checks chan struct{}
}

// readsDNS are the calls that take the checks lane: they change nothing and
// wait on DNS inside mox, a domain's records included (a TXT lookup each).
var readsDNS = map[string]bool{"CheckDomain": true, "DomainRecords": true}

// parallelChecks bounds the domain checks at mox at once.
const parallelChecks = 4

// NewMox returns a client for the administration interface at adminURL, such as
// http://mox:1080/admin/, and the account interface beside it (/account/). The
// address is used as it is: mox answers only to its own host name, localhost or
// an IP address, so on a private network its host name is given to the
// container as a network alias. It never follows a redirect, which would carry
// the session to wherever the redirect points.
func NewMox(adminURL, password string) (*Mox, error) {
	client, err := newClient()
	if err != nil {
		return nil, err
	}
	base := strings.TrimSuffix(adminURL, "/")
	m := &Mox{
		api:        base + "/api/",
		accountAPI: strings.TrimSuffix(base, "/admin") + "/account/api/",
		password:   password,
		session:    make(chan string, 1),
		turn:       make(chan struct{}, 1),
		checks:     make(chan struct{}, parallelChecks),
		client:     client,
	}
	m.session <- ""
	return m, nil
}

// newClient is an HTTP client with its own cookies that never follows a redirect.
func newClient() (*http.Client, error) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, fmt.Errorf("mailadmin: cookie jar: %w", err)
	}
	return &http.Client{
		Jar:           jar,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}, nil
}

// MoxDomain is one domain the server serves.
type MoxDomain struct {
	// Name is the domain in ASCII, as the server stores it.
	Name     string
	Disabled bool
}

// MoxAccount is one mailbox: its account name, the domain it belongs to, the
// addresses that deliver to it, and why it may not sign in ("" when it may).
type MoxAccount struct {
	Name          string
	Domain        string
	Addresses     []string
	LoginDisabled string
	// System marks a mailbox used by software: it refuses every sign-in and
	// sends only with a send key. Always false on an upstream mox.
	System bool
	// FullName is the name mail from it is sent with, "" when unset.
	FullName string
	// Limits are the ones only an administrator sets.
	Limits MoxLimits
	// StorageUsed is the size of its mail in bytes.
	StorageUsed int64
	// RejectsMailbox is the mailbox mox files mail it refused in, "" for none.
	RejectsMailbox string
	// KeepRejects keeps that mail; otherwise mox removes it after a while.
	KeepRejects bool
	// JunkThreshold is the spam score above which the junk filter refuses
	// mail, 0 when the filter is off.
	JunkThreshold float64
	// KeepRetiredMessages is how long mox keeps a record of the account's
	// messages once they left the queue, 0 for not at all.
	KeepRetiredMessages time.Duration
}

// MoxLimits are an account's limits, 0 for none.
type MoxLimits struct {
	// Storage is the most its mail may take, in bytes.
	Storage int64
	// Send is how many messages it may send a day.
	Send int32
	// NewRecipients is how many people it may write to for the first time a day.
	NewRecipients int32
}

// MoxAlias is an address that delivers to several. PostPublic lets anyone
// send to it, not only its members; ListMembers lets members see each other;
// AllowMsgFrom lets members send as the alias.
type MoxAlias struct {
	Addresses    []string `json:"Addresses"`
	PostPublic   bool     `json:"PostPublic"`
	ListMembers  bool     `json:"ListMembers"`
	AllowMsgFrom bool     `json:"AllowMsgFrom"`
}

// MoxCheck is the server's verdict on one area of a domain's DNS setup, in its
// own words.
type MoxCheck struct {
	// Area is the server's name for it: DNSSEC, IPRev, MX, TLS, DANE, SPF,
	// DKIM, DMARC, HostTLSRPT, DomainTLSRPT, MTASTS, SRVConf, Autoconf or
	// Autodiscover.
	Area         string
	Errors       []string
	Warnings     []string
	Instructions []string
}

// moxCheckAreas is the order areas come back in, the order mox's own page
// shows them.
var moxCheckAreas = []string{"DNSSEC", "IPRev", "MX", "TLS", "DANE", "SPF", "DKIM", "DMARC", "HostTLSRPT", "DomainTLSRPT", "MTASTS", "SRVConf", "Autoconf", "Autodiscover"}

// Domains lists the domains the server serves.
func (m *Mox) Domains(ctx context.Context) ([]MoxDomain, error) {
	var answer []struct {
		Disabled bool
		Domain   struct{ ASCII string }
	}
	if err := m.call(ctx, "Domains", nil, &answer); err != nil {
		return nil, err
	}
	out := make([]MoxDomain, 0, len(answer))
	for _, d := range answer {
		out = append(out, MoxDomain{Name: d.Domain.ASCII, Disabled: d.Disabled})
	}
	return out, nil
}

// Domain returns the domain as the server stores it, or ErrNotFound.
func (m *Mox) Domain(ctx context.Context, domain string) (string, error) {
	var answer struct{ ASCII string }
	if err := m.call(ctx, "Domain", []any{domain}, &answer); err != nil {
		return "", err
	}
	return answer.ASCII, nil
}

// DomainLocalparts returns who each local part of domain delivers to: the
// account of each address, and the aliases.
func (m *Mox) DomainLocalparts(ctx context.Context, domain string) (map[string]string, map[string]MoxAlias, error) {
	var answer [2]json.RawMessage
	if err := m.call(ctx, "DomainLocalparts", []any{domain}, &answer); err != nil {
		return nil, nil, err
	}
	accounts, aliases := map[string]string{}, map[string]MoxAlias{}
	if err := decodeNullable(answer[0], &accounts); err != nil {
		return nil, nil, err
	}
	if err := decodeNullable(answer[1], &aliases); err != nil {
		return nil, nil, err
	}
	return accounts, aliases, nil
}

// DomainAdd adds domain with a new account holding localpart@domain, or,
// with localpart empty, gives an existing account that address-less domain.
// A new account keeps no copies of the mail mox refuses for it, as a mailbox
// made by CreateMailbox doesn't.
func (m *Mox) DomainAdd(ctx context.Context, domain, accountName, localpart string) error {
	if err := m.call(ctx, "DomainAdd", []any{false, domain, accountName, localpart}, nil); err != nil {
		return err
	}
	if localpart == "" {
		return nil
	}
	// The domain is made either way and its mailbox works; failing the call
	// now would leave a retry refused as a domain already present, so a
	// failure here is only logged.
	if err := m.SetKeepRefused(ctx, accountName, false); err != nil {
		slog.Default().WarnContext(ctx, "mailadmin: turning off refused-mail copies for the new domain's mailbox failed", "account", accountName, "error", err)
	}
	return nil
}

// DomainRemove removes domain. The server refuses while any address in it is
// still configured.
func (m *Mox) DomainRemove(ctx context.Context, domain string) error {
	return m.call(ctx, "DomainRemove", []any{domain}, nil)
}

// DomainRecords returns the DNS records the domain needs, as zone file lines
// with the server's own comments.
func (m *Mox) DomainRecords(ctx context.Context, domain string) ([]string, error) {
	var answer []string
	if err := m.call(ctx, "DomainRecords", []any{domain}, &answer); err != nil {
		return nil, err
	}
	return answer, nil
}

// CheckDomain checks the domain's DNS setup from the server, one MoxCheck per
// area in the order of moxCheckAreas.
func (m *Mox) CheckDomain(ctx context.Context, domain string) ([]MoxCheck, error) {
	type verdict struct {
		Errors, Warnings, Instructions []string
	}
	var answer map[string]json.RawMessage
	if err := m.callWithin(ctx, checkTimeout, "CheckDomain", []any{domain}, &answer, nil); err != nil {
		return nil, err
	}
	out := make([]MoxCheck, 0, len(moxCheckAreas))
	for _, area := range moxCheckAreas {
		var v verdict
		if err := decodeNullable(answer[area], &v); err != nil {
			return nil, err
		}
		out = append(out, MoxCheck{Area: area, Errors: v.Errors, Warnings: v.Warnings, Instructions: v.Instructions})
	}
	return out, nil
}

// Accounts lists every account and, of those, the ones that may not sign in.
func (m *Mox) Accounts(ctx context.Context) (all, disabled []string, err error) {
	var answer [2][]string
	if err := m.call(ctx, "Accounts", nil, &answer); err != nil {
		return nil, nil, err
	}
	return answer[0], answer[1], nil
}

// Account returns one account, or ErrNotFound.
func (m *Mox) Account(ctx context.Context, name string) (MoxAccount, error) {
	a, _, err := m.account(ctx, name)
	return a, err
}

// account is Account, and whether mox said if the account is a system
// mailbox: an upstream mox has no such field, so its silence tells it apart.
func (m *Mox) account(ctx context.Context, name string) (MoxAccount, bool, error) {
	var answer [2]json.RawMessage
	if err := m.call(ctx, "Account", []any{name}, &answer); err != nil {
		return MoxAccount{}, false, err
	}
	var account struct {
		Domain                       string
		LoginDisabled                string
		System                       *bool
		FullName                     string
		Destinations                 map[string]json.RawMessage
		QuotaMessageSize             int64
		MaxOutgoingMessagesPerDay    int32
		MaxFirstTimeRecipientsPerDay int32
		RejectsMailbox               string
		KeepRejects                  bool
		JunkFilter                   *struct{ Threshold float64 }
		KeepRetiredMessagePeriod     time.Duration
	}
	if err := decodeNullable(answer[0], &account); err != nil {
		return MoxAccount{}, false, err
	}
	var used int64
	if err := decodeNullable(answer[1], &used); err != nil {
		return MoxAccount{}, false, err
	}
	addresses := make([]string, 0, len(account.Destinations))
	for address := range account.Destinations {
		addresses = append(addresses, address)
	}
	slices.Sort(addresses)
	threshold := 0.0
	if account.JunkFilter != nil {
		threshold = account.JunkFilter.Threshold
	}
	return MoxAccount{
		Name: name, Domain: account.Domain, Addresses: addresses, LoginDisabled: account.LoginDisabled, System: account.System != nil && *account.System,
		FullName: account.FullName, StorageUsed: used,
		RejectsMailbox: account.RejectsMailbox, KeepRejects: account.KeepRejects, JunkThreshold: threshold,
		KeepRetiredMessages: max(account.KeepRetiredMessagePeriod, 0),
		Limits: MoxLimits{
			// mox reads a negative quota as unlimited, the same as none here.
			Storage:       max(account.QuotaMessageSize, 0),
			Send:          max(account.MaxOutgoingMessagesPerDay, 0),
			NewRecipients: max(account.MaxFirstTimeRecipientsPerDay, 0),
		},
	}, account.System != nil, nil
}

// AccountAdd creates an account whose first address is address, with no
// password yet. It returns ErrAddressTaken for an account name or address
// already in use, and ErrNotFound when the address's domain isn't served.
func (m *Mox) AccountAdd(ctx context.Context, name, address string) error {
	return m.call(ctx, "AccountAdd", []any{name, address}, nil)
}

// AccountRemove removes the account and its mail.
func (m *Mox) AccountRemove(ctx context.Context, name string) error {
	return m.call(ctx, "AccountRemove", []any{name}, nil)
}

// SetPassword replaces the account's password; the old one stops working at
// once. *ErrRejected carries the server's reason for a password it refuses.
func (m *Mox) SetPassword(ctx context.Context, name, password string) error {
	return m.callWithin(ctx, callTimeout, "SetPassword", []any{name, password}, nil, []string{password})
}

// SetLoginDisabled stops the account signing in, with message as the reason
// the server gives; an empty message lets it sign in again. Mail still
// arrives either way.
func (m *Mox) SetLoginDisabled(ctx context.Context, name, message string) error {
	return m.call(ctx, "AccountLoginDisabledSave", []any{name, message}, nil)
}

// AddressAdd gives the account another address.
func (m *Mox) AddressAdd(ctx context.Context, address, accountName string) error {
	return m.call(ctx, "AddressAdd", []any{address, accountName}, nil)
}

// AddressRemove takes an address from its account.
func (m *Mox) AddressRemove(ctx context.Context, address string) error {
	return m.call(ctx, "AddressRemove", []any{address}, nil)
}

// AliasAdd creates localpart@domain delivering to alias.Addresses, each of
// which must be an address the server has.
func (m *Mox) AliasAdd(ctx context.Context, localpart, domain string, alias MoxAlias) error {
	if alias.Addresses == nil {
		alias.Addresses = []string{}
	}
	return m.call(ctx, "AliasAdd", []any{localpart, domain, alias}, nil)
}

// AliasUpdate changes who may send to and as the alias; its members stay.
func (m *Mox) AliasUpdate(ctx context.Context, localpart, domain string, postPublic, listMembers, allowMsgFrom bool) error {
	return m.call(ctx, "AliasUpdate", []any{localpart, domain, postPublic, listMembers, allowMsgFrom}, nil)
}

// AliasRemove removes the alias.
func (m *Mox) AliasRemove(ctx context.Context, localpart, domain string) error {
	return m.call(ctx, "AliasRemove", []any{localpart, domain}, nil)
}

// AliasAddressesAdd adds members to the alias.
func (m *Mox) AliasAddressesAdd(ctx context.Context, localpart, domain string, addresses []string) error {
	return m.call(ctx, "AliasAddressesAdd", []any{localpart, domain, addresses}, nil)
}

// AliasAddressesRemove removes members from the alias. The server refuses to
// leave it with none.
func (m *Mox) AliasAddressesRemove(ctx context.Context, localpart, domain string, addresses []string) error {
	return m.call(ctx, "AliasAddressesRemove", []any{localpart, domain, addresses}, nil)
}

// moxError is a refusal in the server's own words.
type moxError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// call makes one call with the usual timeout and nothing but the
// administrator password to keep out of errors.
func (m *Mox) call(ctx context.Context, function string, params []any, result any) error {
	return m.callWithin(ctx, callTimeout, function, params, result, nil)
}

// callWithin makes one call within timeout, logging in first when there is no
// session and once more if the server has forgotten it. secrets are the
// call's own, kept out of any error with the administrator password.
func (m *Mox) callWithin(ctx context.Context, timeout time.Duration, function string, params []any, result any, secrets []string) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	secrets = append(secrets, m.password)
	lane := m.turn
	if readsDNS[function] {
		lane = m.checks
	}
	for attempt := 0; ; attempt++ {
		csrf, err := m.currentSession(ctx)
		if err != nil {
			return err
		}
		refusal, err := m.post(ctx, lane, m.client, m.api+function, csrf, params, result)
		if err != nil {
			return err
		}
		if refusal == nil {
			return nil
		}
		// No session runs nothing, so trying again can't do anything twice.
		if attempt == 0 && (refusal.Code == "user:noAuth" || refusal.Code == "user:badAuth") {
			m.forget(csrf)
			continue
		}
		return moxRefusal(function, refusal, secrets)
	}
}

// currentSession returns the session's CSRF token, logging in when there is
// none. Callers waiting meanwhile get the new session rather than log in too.
func (m *Mox) currentSession(ctx context.Context) (string, error) {
	var csrf string
	select {
	case csrf = <-m.session:
	case <-ctx.Done():
		return "", &ErrUnavailable{Err: ctx.Err()}
	}
	if csrf != "" {
		m.session <- csrf
		return csrf, nil
	}
	csrf, err := m.login(ctx)
	m.session <- csrf
	return csrf, err
}

// forget drops the session csrf belongs to, unless another caller already
// replaced it.
func (m *Mox) forget(csrf string) {
	current := <-m.session
	if current == csrf {
		current = ""
	}
	m.session <- current
}

// login starts a session: LoginPrep sets a cookie and gives a token, and
// Login trades token and password for the CSRF token later calls carry.
// Any refusal but the password's means the server isn't one this client can
// use, not that the caller asked for something wrong.
func (m *Mox) login(ctx context.Context) (string, error) {
	secrets := []string{m.password}
	var token string
	refusal, err := m.post(ctx, m.turn, m.client, m.api+"LoginPrep", "", nil, &token)
	if err != nil {
		return "", err
	}
	if refusal != nil {
		return "", &ErrUnavailable{Err: fmt.Errorf("LoginPrep: %s: %s", refusal.Code, redact(refusal.Message, secrets))}
	}
	var csrf string
	refusal, err = m.post(ctx, m.turn, m.client, m.api+"Login", "", []any{token, m.password}, &csrf)
	if err != nil {
		return "", err
	}
	if refusal != nil {
		if refusal.Code == "user:loginFailed" {
			return "", fmt.Errorf("%w: the administrator password was refused", ErrForbidden)
		}
		return "", &ErrUnavailable{Err: fmt.Errorf("Login: %s: %s", refusal.Code, redact(refusal.Message, secrets))}
	}
	if csrf == "" {
		return "", &ErrUnavailable{Err: errors.New("login gave no session")}
	}
	return csrf, nil
}

// post sends one call to url, whose last part names the function, with client's
// cookies, holding a place in lane while it is at the server, and decodes its
// result into result. A refusal is the server's answer, not an error; err is
// set only when there is no answer.
func (m *Mox) post(ctx context.Context, lane chan struct{}, client *http.Client, url, csrf string, params []any, result any) (*moxError, error) {
	function := url[strings.LastIndex(url, "/")+1:]
	if params == nil {
		params = []any{}
	}
	body, err := json.Marshal(map[string]any{"params": params})
	if err != nil {
		return nil, fmt.Errorf("mailadmin: encode %s: %w", function, err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, &ErrUnavailable{Err: errors.New("bad server address")}
	}
	req.Header.Set("Content-Type", "application/json")
	if csrf != "" {
		req.Header.Set("x-mox-csrf", csrf)
	}
	select {
	case lane <- struct{}{}:
	case <-ctx.Done():
		return nil, &ErrUnavailable{Err: ctx.Err()}
	}
	defer func() { <-lane }()
	res, err := client.Do(req)
	if err != nil {
		return nil, &ErrUnavailable{Err: err}
	}
	defer func() {
		// Nothing more is wanted from a closing answer.
		_ = res.Body.Close()
	}()
	if res.StatusCode != http.StatusOK && res.StatusCode != http.StatusNotFound {
		return nil, &ErrUnavailable{Err: fmt.Errorf("%s answered %d", function, res.StatusCode)}
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, maxAnswer))
	if err != nil {
		return nil, &ErrUnavailable{Err: err}
	}
	if res.StatusCode == http.StatusNotFound {
		// mox answers a function it doesn't have with 404 and its own error,
		// which says the server is an older or upstream build; any other 404
		// is a wrong address.
		if refusal := unknownFunction(data); refusal != nil {
			return refusal, nil
		}
		return nil, &ErrUnavailable{Err: fmt.Errorf("%s answered %d", function, res.StatusCode)}
	}
	var answer struct {
		Result json.RawMessage `json:"result"`
		Error  *moxError       `json:"error"`
	}
	if err := json.Unmarshal(data, &answer); err != nil {
		return nil, &ErrUnavailable{Err: fmt.Errorf("%s: answer isn't JSON", function)}
	}
	if answer.Error != nil {
		return answer.Error, nil
	}
	if result != nil {
		if err := decodeNullable(answer.Result, result); err != nil {
			return nil, err
		}
	}
	return nil, nil
}

// unknownFunction is mox's refusal of a function it doesn't have, read from
// a 404's body, or nil when the body is something else.
func unknownFunction(data []byte) *moxError {
	var answer struct {
		Error *moxError `json:"error"`
	}
	if json.Unmarshal(data, &answer) != nil || answer.Error == nil || answer.Error.Code != "sherpa:badFunction" {
		return nil
	}
	return answer.Error
}

// redact takes every secret out of message.
func redact(message string, secrets []string) string {
	for _, s := range secrets {
		if s != "" {
			message = strings.ReplaceAll(message, s, redacted)
		}
	}
	return message
}

// decodeNullable decodes data into v, leaving v as it is for an absent or
// null value.
func decodeNullable(data json.RawMessage, v any) error {
	if len(data) == 0 || string(data) == "null" {
		return nil
	}
	if err := json.Unmarshal(data, v); err != nil {
		return &ErrUnavailable{Err: errors.New("unreadable answer")}
	}
	return nil
}

// Phrases in mox's refusals, as captured from v0.0.15. Its codes say only
// whether the caller or the server is at fault, so the message tells which.
var (
	moxTaken = []string{
		"already present",    // domain, account, alias, alias that is an address
		"already exists",     // account named in DomainAdd
		"already configured", // address
		"in use as alias",    // address that is an alias
		"duplicate address",  // alias member
	}
	moxMissing = []string{
		"no such account", "no such domain", "no such alias",
		"does not exist", "does not exists", // mox spells it both ways
		"address not found", "unknown domain", "domain not present",
		// what mox's database says of a report, hold rule or suppression
		// that isn't there
		": absent",
		"unknown send key", "unknown app password",
	}
	// moxServerRefusals are the server:error messages that are really the
	// caller's: the server only noticed them late.
	moxServerRefusals = []string{"last member of alias", "password length exceeds"}
)

// moxRefusal turns a refusal into this package's errors, with every secret
// taken out of the server's words first.
func moxRefusal(function string, refusal *moxError, secrets []string) error {
	message := redact(refusal.Message, secrets)
	has := func(phrases []string) bool {
		return slices.ContainsFunc(phrases, func(p string) bool { return strings.Contains(message, p) })
	}
	switch {
	case refusal.Code == "sherpa:badFunction":
		return fmt.Errorf("%w: %s", ErrNotSupported, function)
	case refusal.Code == "user:notFound":
		return fmt.Errorf("%w: %s", ErrNotFound, message)
	case refusal.Code == "user:noAuth" || refusal.Code == "user:badAuth":
		return fmt.Errorf("%w: the server refused the session", ErrForbidden)
	case refusal.Code == "user:error" && has(moxTaken):
		return fmt.Errorf("%w: %s", ErrAddressTaken, message)
	// A change the server's own configuration check refused can mention an
	// unknown domain or address while what it names exists: removing a domain
	// whose addresses remain says "unknown domain for address".
	case refusal.Code == "user:error" && strings.Contains(message, "config error:"):
		return &ErrRejected{Reason: message}
	case (refusal.Code == "user:error" || refusal.Code == "server:error") && has(moxMissing):
		return fmt.Errorf("%w: %s", ErrNotFound, message)
	case refusal.Code == "user:error" || (refusal.Code == "server:error" && has(moxServerRefusals)):
		return &ErrRejected{Reason: message}
	default:
		return &ErrUnavailable{Err: fmt.Errorf("%s: %s: %s", function, refusal.Code, message)}
	}
}
