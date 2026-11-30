package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/imapio/webmail/backend/internal/auth"
	"github.com/imapio/webmail/backend/internal/mailadmin"
)

// MailAdminAuth is what the dashboard's mail routes need from the auth service.
type MailAdminAuth interface {
	RequireAdministrator(ctx context.Context, userID string) error
	LastAdministratorMailbox(ctx context.Context, adminUserID, address string) (bool, error)
	CreateInvitation(ctx context.Context, by auth.Inviter, address, recoveryAddress string) (auth.Invitation, error)
}

// MailAdmin is what the dashboard's mail routes act on.
type MailAdmin struct {
	Auth MailAdminAuth
	// Server is the bundled mail server, nil when the operator file names none:
	// the routes then answer 404.
	Server *mailadmin.Mox
	// Refresh reads the bundled server's domains again for routing, after the
	// dashboard adds or removes one. Nil does nothing.
	Refresh func(ctx context.Context) error
}

// NewMailAdminHandlers serves the dashboard's domains, mailboxes, addresses and
// aliases on the bundled mail server (docs/api/administration.md). Every route
// needs an access token, which only a session that finished two-factor gets,
// and the administrator role, read again from the store on each call.
func NewMailAdminHandlers(d MailAdmin) http.Handler {
	h := &mailAdminHandlers{MailAdmin: d, checks: map[string]domainCheck{}, now: time.Now}
	mux := http.NewServeMux()
	for _, route := range mailAdminRoutes {
		mux.Handle(route.pattern, h.gate(route.handler(h)))
	}
	return mux
}

// MailAdminRoutes are the patterns NewMailAdminHandlers serves, for mounting.
func MailAdminRoutes() []string {
	out := make([]string, len(mailAdminRoutes))
	for i, route := range mailAdminRoutes {
		out[i] = route.pattern
	}
	return out
}

var mailAdminRoutes = []struct {
	pattern string
	handler func(*mailAdminHandlers) adminHandlerFunc
}{
	{"GET /api/v1/admin/domains", func(h *mailAdminHandlers) adminHandlerFunc { return h.listDomains }},
	{"POST /api/v1/admin/domains", func(h *mailAdminHandlers) adminHandlerFunc { return h.addDomain }},
	{"DELETE /api/v1/admin/domains/{domain}", func(h *mailAdminHandlers) adminHandlerFunc { return h.removeDomain }},
	{"GET /api/v1/admin/domains/{domain}/records", func(h *mailAdminHandlers) adminHandlerFunc { return h.domainRecords }},
	{"GET /api/v1/admin/mailboxes", func(h *mailAdminHandlers) adminHandlerFunc { return h.listMailboxes }},
	{"POST /api/v1/admin/mailboxes", func(h *mailAdminHandlers) adminHandlerFunc { return h.addMailbox }},
	{"POST /api/v1/admin/mailboxes/{address}/password", func(h *mailAdminHandlers) adminHandlerFunc { return h.setMailboxPassword }},
	{"POST /api/v1/admin/mailboxes/{address}/disabled", func(h *mailAdminHandlers) adminHandlerFunc { return h.setMailboxDisabled }},
	{"DELETE /api/v1/admin/mailboxes/{address}", func(h *mailAdminHandlers) adminHandlerFunc { return h.removeMailbox }},
	{"POST /api/v1/admin/mailboxes/{address}/addresses", func(h *mailAdminHandlers) adminHandlerFunc { return h.addExtraAddress }},
	{"DELETE /api/v1/admin/mailboxes/{address}/addresses/{extra}", func(h *mailAdminHandlers) adminHandlerFunc { return h.removeExtraAddress }},
	{"GET /api/v1/admin/aliases", func(h *mailAdminHandlers) adminHandlerFunc { return h.listAliases }},
	{"POST /api/v1/admin/aliases", func(h *mailAdminHandlers) adminHandlerFunc { return h.addAlias }},
	{"PUT /api/v1/admin/aliases/{address}", func(h *mailAdminHandlers) adminHandlerFunc { return h.updateAlias }},
	{"DELETE /api/v1/admin/aliases/{address}", func(h *mailAdminHandlers) adminHandlerFunc { return h.removeAlias }},
}

type mailAdminHandlers struct {
	MailAdmin
	now func() time.Time

	mu     sync.Mutex
	checks map[string]domainCheck
}

// domainCheck is a domain's last readiness, kept briefly so listing domains
// doesn't run every domain's DNS check each time.
type domainCheck struct {
	ready bool
	at    time.Time
}

const (
	// checkFresh is how long a domain's readiness is reused in the list; the
	// records route always checks again.
	checkFresh = 5 * time.Minute
	// parallelChecks bounds the checks the list runs at once.
	parallelChecks = 4
	// disabledMessage is what mox tells a disabled mailbox that tries to sign in.
	disabledMessage = "Disabled by an administrator."
)

// adminHandlerFunc is a dashboard handler, called only for an administrator.
type adminHandlerFunc func(w http.ResponseWriter, r *http.Request, adminID string)

// gate lets only administrators through, and only when there is a bundled
// server to act on.
func (h *mailAdminHandlers) gate(fn adminHandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		caller, ok := UserFromContext(r.Context())
		if !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthenticated"})
			return
		}
		if err := h.Auth.RequireAdministrator(r.Context(), caller.ID); err != nil {
			writeMailAdminError(w, r, err)
			return
		}
		if h.Server == nil {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found", "message": "no bundled mail server"})
			return
		}
		fn(w, r, caller.ID)
	})
}

// audit logs a change: who made it, what it was and what it was made to. No
// caller passes a password.
func audit(r *http.Request, adminID, event string, attrs ...any) {
	slog.Default().InfoContext(r.Context(), "admin: "+strings.ReplaceAll(event, "_", " "),
		append([]any{"event", "admin_" + event, "adminUserID", adminID}, attrs...)...)
}

// refreshRouting reads the bundled server's domains again after a domain
// change. The change is made either way; a failure only delays routing until
// the next regular reading, so it is logged.
func (h *mailAdminHandlers) refreshRouting(r *http.Request) {
	if h.Refresh == nil {
		return
	}
	if err := h.Refresh(context.WithoutCancel(r.Context())); err != nil {
		slog.Default().WarnContext(r.Context(), "admin: reading the bundled server's domains after a change failed", "error", err)
	}
}

func writeMailAdminError(w http.ResponseWriter, r *http.Request, err error) {
	var unavailable *mailadmin.ErrUnavailable
	var rejected *mailadmin.ErrRejected
	switch {
	case errors.Is(err, auth.ErrNotAdministrator):
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "administrator_required", "message": "administrators only"})
	case errors.As(err, &unavailable), errors.Is(err, mailadmin.ErrForbidden):
		// A refused administrator password is the operator's to fix; the log
		// says which it was. Neither error carries the password.
		slog.Default().ErrorContext(r.Context(), "admin: the bundled mail server didn't answer", "error", err)
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "mail_server_unavailable", "message": "The mail server didn't answer."})
	case errors.Is(err, mailadmin.ErrAddressTaken):
		writeJSON(w, http.StatusConflict, map[string]any{"error": "exists", "message": "That's already there."})
	case errors.Is(err, mailadmin.ErrNotFound):
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found", "message": "not found"})
	case errors.As(err, &rejected):
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_request", "message": rejected.Reason})
	default:
		writeInternalError(w, r, err)
	}
}

func writeInvalid(w http.ResponseWriter, field, message string) {
	writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_request", "field": field, "message": message})
}

// normalDomain is a domain as mox stores it: lower case, without surrounding
// space or a trailing dot.
func normalDomain(d string) string {
	return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(d)), ".")
}

// postmaster is the mailbox the dashboard creates with each domain, which mox
// sends the domain's DMARC and TLS reports to. It belongs to the domain: it
// isn't listed or counted as a mailbox, and goes with the domain.
func postmaster(domain string) string { return "postmaster@" + domain }

// domainMailboxes returns the accounts with an address in domain, its own
// postmaster aside, sorted.
func domainMailboxes(domain string, localparts map[string]string) []string {
	var out []string
	for _, account := range localparts {
		if account != postmaster(domain) && !slices.Contains(out, account) {
			out = append(out, account)
		}
	}
	slices.Sort(out)
	return out
}

// requiredAreas are the checks a domain must pass to be ready: without them
// mail doesn't arrive, or what is sent isn't trusted. The others improve
// security or setup but mail works without them.
var requiredAreas = []string{"IPRev", "MX", "TLS", "SPF", "DKIM", "DMARC"}

// checkAreas names mox's check areas for the contract.
var checkAreas = map[string]string{
	"DNSSEC": "dnssec", "IPRev": "reverse_dns", "MX": "mx", "TLS": "tls", "DANE": "dane", "SPF": "spf",
	"DKIM": "dkim", "DMARC": "dmarc", "HostTLSRPT": "host_tls_rpt", "DomainTLSRPT": "domain_tls_rpt",
	"MTASTS": "mta_sts", "SRVConf": "srv", "Autoconfig": "autoconfig", "Autodiscover": "autodiscover",
}

func ready(checks []mailadmin.MoxCheck) bool {
	for _, c := range checks {
		if slices.Contains(requiredAreas, c.Area) && len(c.Errors) > 0 {
			return false
		}
	}
	return true
}

func (h *mailAdminHandlers) remember(domain string, isReady bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.checks[domain] = domainCheck{ready: isReady, at: h.now()}
}

// readiness returns whether domain is ready, checking it when the last
// check is stale. A check that fails to run counts as not ready and is not kept.
func (h *mailAdminHandlers) readiness(ctx context.Context, domain string) bool {
	h.mu.Lock()
	c, ok := h.checks[domain]
	h.mu.Unlock()
	if ok && h.now().Sub(c.at) < checkFresh {
		return c.ready
	}
	checks, err := h.Server.CheckDomain(ctx, domain)
	if err != nil {
		slog.Default().WarnContext(ctx, "admin: checking a domain failed", "domain", domain, "error", err)
		return false
	}
	isReady := ready(checks)
	h.remember(domain, isReady)
	return isReady
}

func (h *mailAdminHandlers) listDomains(w http.ResponseWriter, r *http.Request, _ string) {
	ctx := r.Context()
	domains, err := h.Server.Domains(ctx)
	if err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	type row struct {
		Domain    string `json:"domain"`
		Ready     bool   `json:"ready"`
		Mailboxes int    `json:"mailboxes"`
	}
	out := make([]row, len(domains))
	for i, d := range domains {
		localparts, _, err := h.Server.DomainLocalparts(ctx, d.Name)
		if err != nil {
			writeMailAdminError(w, r, err)
			return
		}
		out[i] = row{Domain: d.Name, Mailboxes: len(domainMailboxes(d.Name, localparts))}
	}
	var wg sync.WaitGroup
	limit := make(chan struct{}, parallelChecks)
	for i := range out {
		wg.Go(func() {
			limit <- struct{}{}
			defer func() { <-limit }()
			out[i].Ready = h.readiness(ctx, out[i].Domain)
		})
	}
	wg.Wait()
	writeJSON(w, http.StatusOK, out)
}

func (h *mailAdminHandlers) addDomain(w http.ResponseWriter, r *http.Request, adminID string) {
	var body struct {
		Domain string `json:"domain"`
	}
	if !decodeJSON(w, r, &body, invalidRequestBody) {
		return
	}
	domain := normalDomain(body.Domain)
	if domain == "" || strings.ContainsAny(domain, "@/ ") || !strings.Contains(domain, ".") {
		writeInvalid(w, "domain", "Enter a domain such as example.com.")
		return
	}
	if err := h.Server.DomainAdd(r.Context(), domain, postmaster(domain), "postmaster"); err != nil {
		writeDomainFieldError(w, r, err)
		return
	}
	h.refreshRouting(r)
	audit(r, adminID, "domain_added", "domain", domain)
	writeJSON(w, http.StatusCreated, map[string]any{"domain": domain, "ready": false, "mailboxes": 0})
}

// writeDomainFieldError is writeMailAdminError, naming the domain field when
// the server refuses the domain itself.
func writeDomainFieldError(w http.ResponseWriter, r *http.Request, err error) {
	var rejected *mailadmin.ErrRejected
	if errors.As(err, &rejected) {
		writeInvalid(w, "domain", rejected.Reason)
		return
	}
	writeMailAdminError(w, r, err)
}

// removeDomain removes a domain without mailboxes, in the order mox allows:
// its postmaster's addresses in it, the domain, then the postmaster mailbox,
// which takes the domain's reports until the domain goes.
func (h *mailAdminHandlers) removeDomain(w http.ResponseWriter, r *http.Request, adminID string) {
	ctx := r.Context()
	domain := normalDomain(r.PathValue("domain"))
	localparts, _, err := h.Server.DomainLocalparts(ctx, domain)
	if err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	if len(domainMailboxes(domain, localparts)) > 0 {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "domain_not_empty", "message": "Remove the domain's mailboxes first."})
		return
	}
	own, err := h.Server.Account(ctx, postmaster(domain))
	hasOwn := err == nil
	if err != nil && !errors.Is(err, mailadmin.ErrNotFound) {
		writeMailAdminError(w, r, err)
		return
	}
	var elsewhere []string
	for _, address := range own.Addresses {
		if !strings.HasSuffix(strings.ToLower(address), "@"+domain) {
			elsewhere = append(elsewhere, address)
			continue
		}
		if err := h.Server.AddressRemove(ctx, address); err != nil && !errors.Is(err, mailadmin.ErrNotFound) {
			writeMailAdminError(w, r, err)
			return
		}
	}
	if err := h.Server.DomainRemove(ctx, domain); err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	h.refreshRouting(r)
	h.mu.Lock()
	delete(h.checks, domain)
	h.mu.Unlock()
	audit(r, adminID, "domain_removed", "domain", domain)
	if hasOwn && len(elsewhere) == 0 {
		// The domain is gone already, so a postmaster left behind is only
		// tidied later by hand; that's logged, and the removal stands.
		if err := h.Server.AccountRemove(context.WithoutCancel(ctx), postmaster(domain)); err != nil {
			slog.Default().WarnContext(ctx, "admin: the removed domain's postmaster mailbox is still there", "domain", domain, "error", err)
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

// recordStrings is the quoted strings of a record mox splits over lines for
// zone files.
var recordStrings = regexp.MustCompile(`"((?:[^"\\]|\\.)*)"`)

// recordSpace is the run of spaces mox pads record names with.
var recordSpace = regexp.MustCompile(`^(\S+)\s+`)

// dnsRecords keeps only mox's records, one line each, as a DNS provider's
// form takes them: no comments, no zone file directives, and a record split
// over lines in parentheses joined into one string.
func dnsRecords(lines []string) []string {
	out := []string{}
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, ";") || strings.HasPrefix(line, "$") {
			continue
		}
		if head, rest, ok := strings.Cut(line, "("); ok {
			var joined strings.Builder
			for _, m := range recordStrings.FindAllStringSubmatch(rest, -1) {
				joined.WriteString(m[1])
			}
			line = strings.TrimSpace(head) + ` "` + joined.String() + `"`
		}
		out = append(out, recordSpace.ReplaceAllString(line, "$1 "))
	}
	return out
}

func (h *mailAdminHandlers) domainRecords(w http.ResponseWriter, r *http.Request, _ string) {
	ctx := r.Context()
	domain := normalDomain(r.PathValue("domain"))
	records, err := h.Server.DomainRecords(ctx, domain)
	if err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	checks, err := h.Server.CheckDomain(ctx, domain)
	if err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	h.remember(domain, ready(checks))
	type check struct {
		Area         string   `json:"area"`
		OK           bool     `json:"ok"`
		Errors       []string `json:"errors"`
		Warnings     []string `json:"warnings"`
		Instructions []string `json:"instructions"`
	}
	out := make([]check, 0, len(checks))
	for _, c := range checks {
		out = append(out, check{
			Area: checkAreas[c.Area], OK: len(c.Errors) == 0,
			Errors: nonNil(c.Errors), Warnings: nonNil(c.Warnings), Instructions: nonNil(c.Instructions),
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"records": dnsRecords(records), "checks": out})
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
