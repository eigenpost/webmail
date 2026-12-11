package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/mailadmin"
)

// MailAdminAuth is what the dashboard's mail routes need from the auth service.
type MailAdminAuth interface {
	RequireAdministrator(ctx context.Context, userID string) error
	LastAdministratorMailbox(ctx context.Context, adminUserID, address string) (bool, error)
	CreateInvitation(ctx context.Context, by auth.Inviter, address, recoveryAddress string) (auth.Invitation, error)
	ListUsers(ctx context.Context, adminUserID string) ([]auth.UserSummary, error)
	SendSetPasswordLink(ctx context.Context, adminUserID, mailbox, sendTo string) error
	SetPasswordLinksAvailable(mailbox string) bool
	SignOutMailbox(ctx context.Context, adminUserID, mailbox string) error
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
	// RoutedElsewhere reports whether a servers entry, the operator file's or
	// the admin app's, still sends a domain's mail to another server, so a
	// domain just added here isn't reached here yet. Nil says no.
	RoutedElsewhere func(domain string) bool
	// Activity is the activity log every change is written to; nil writes
	// only the server log.
	Activity ActivityLog
	// Background is what checks run under once their request has its answer;
	// they stop when it ends. Nil runs them until they finish.
	Background context.Context
	// Checks keeps each domain's last DNS check past a restart; nil keeps
	// them in memory only.
	Checks DomainCheckStore
	// SignInAt is a domain's own webmail address in force, "" when its
	// people sign in anywhere. Nil answers "" for every domain.
	SignInAt func(domain string) string
	// DKIMKeys keeps when Eigenpost made each DKIM key and when a retired one is
	// removed; nil keeps them in memory only.
	DKIMKeys DKIMKeyStore
	// SenderProblem is why a domain's own noreply couldn't send Eigenpost's
	// last mail about it, "" when it did. Nil answers "".
	SenderProblem func(domain string) string
}

// DomainCheckStore keeps each domain's last DNS check past a restart;
// *mailadmin.PostgresChecks is one.
type DomainCheckStore interface {
	LoadDomainChecks(ctx context.Context) ([]mailadmin.StoredCheck, error)
	SaveDomainChecks(ctx context.Context, domain string, checks []mailadmin.MoxCheck, at time.Time) error
	DeleteDomainChecks(ctx context.Context, domain string) error
}

// checkStore is a DomainCheckStore as the refresher keeps results.
type checkStore struct{ DomainCheckStore }

func (s checkStore) save(ctx context.Context, domain string, f fetched[[]mailadmin.MoxCheck]) error {
	return s.SaveDomainChecks(ctx, domain, f.value, f.at)
}

func (s checkStore) remove(ctx context.Context, domain string) error {
	return s.DeleteDomainChecks(ctx, domain)
}

// loadChecksTimeout bounds reading the kept checks at start.
const loadChecksTimeout = 10 * time.Second

// NewMailAdminHandlers serves the dashboard's domains, mailboxes, addresses and
// aliases on the bundled mail server (docs/api/administration.md). Every route
// needs an access token, which only a session that finished two-factor gets,
// and the administrator role, read again from the store on each call.
func NewMailAdminHandlers(d MailAdmin) http.Handler {
	_, mux := newMailAdminHandlers(d, time.Now)
	return mux
}

// newMailAdminHandlers is NewMailAdminHandlers with its clock, returning the
// handlers too for tests.
func newMailAdminHandlers(d MailAdmin, now func() time.Time) (*mailAdminHandlers, http.Handler) {
	h := &mailAdminHandlers{MailAdmin: d, now: now, dkim: &dkimKeys{store: d.DKIMKeys}}
	if d.DKIMKeys == nil {
		h.dkim.store = &memoryDKIMKeys{}
	}
	h.checks = newRefresher(d.Background, parallelChecks, checkFresh, now, func(ctx context.Context, domain string) ([]mailadmin.MoxCheck, error) {
		return d.Server.CheckDomain(ctx, domain)
	})
	if d.Checks != nil {
		h.checks.store = checkStore{d.Checks}
		h.loadChecks()
	}
	h.blocklists = newRefresher(d.Background, 1, checkFresh, now, func(ctx context.Context, _ string) ([]mailadmin.MoxBlocklist, error) {
		return d.Server.Blocklists(ctx)
	})
	h.records = newRefresher(d.Background, parallelChecks, recordsFresh, now, func(ctx context.Context, domain string) ([]string, error) {
		records, err := d.Server.DomainRecords(ctx, domain)
		return dnsRecords(records), err
	})
	mux := http.NewServeMux()
	for _, route := range mailAdminRoutes {
		mux.Handle(route.pattern, h.gate(route.handler(h)))
	}
	return h, mux
}

// loadChecks reads the kept checks back, so pages show them at once after a
// restart. Without them every domain is checked again, so a failure is only
// logged.
func (h *mailAdminHandlers) loadChecks() {
	background := h.Background
	if background == nil {
		background = context.Background()
	}
	ctx, cancel := context.WithTimeout(background, loadChecksTimeout)
	defer cancel()
	stored, err := h.Checks.LoadDomainChecks(ctx)
	if err != nil {
		slog.Default().WarnContext(ctx, "admin: reading the kept domain checks failed; each domain is checked again", "error", err)
		return
	}
	for _, c := range stored {
		h.checks.seed(c.Domain, fetched[[]mailadmin.MoxCheck]{value: c.Checks, at: c.At})
	}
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
	{"GET /api/v1/admin/domains/{domain}/second-factor", func(h *mailAdminHandlers) adminHandlerFunc { return h.getDomainSecondFactor }},
	{"PUT /api/v1/admin/domains/{domain}/second-factor", func(h *mailAdminHandlers) adminHandlerFunc { return h.setDomainSecondFactor }},
	{"GET /api/v1/admin/domains/{domain}/records", func(h *mailAdminHandlers) adminHandlerFunc { return h.domainRecords }},
	{"GET /api/v1/admin/domains/{domain}/checks", func(h *mailAdminHandlers) adminHandlerFunc { return h.domainChecks(false) }},
	{"POST /api/v1/admin/domains/{domain}/checks", func(h *mailAdminHandlers) adminHandlerFunc { return h.domainChecks(true) }},
	{"GET /api/v1/admin/domains/{domain}/system-addresses", func(h *mailAdminHandlers) adminHandlerFunc { return h.listSystemAddresses }},
	{"PUT /api/v1/admin/domains/{domain}/system-addresses/{kind}", func(h *mailAdminHandlers) adminHandlerFunc { return h.setSystemAddress }},
	{"POST /api/v1/admin/system-addresses", func(h *mailAdminHandlers) adminHandlerFunc { return h.setUpSystemAddresses }},
	{"PUT /api/v1/admin/domains/{domain}/catch-all", func(h *mailAdminHandlers) adminHandlerFunc { return h.setCatchAll }},
	{"POST /api/v1/admin/domains/{domain}/disabled", func(h *mailAdminHandlers) adminHandlerFunc { return h.setDomainDisabled }},
	{"GET /api/v1/admin/domains/{domain}/client-settings", func(h *mailAdminHandlers) adminHandlerFunc { return h.clientSettings }},
	{"GET /api/v1/admin/domains/{domain}/dkim", func(h *mailAdminHandlers) adminHandlerFunc { return h.getDKIM }},
	{"POST /api/v1/admin/domains/{domain}/dkim/rotate", func(h *mailAdminHandlers) adminHandlerFunc { return h.rotateDKIM }},
	{"DELETE /api/v1/admin/domains/{domain}/dkim/{selector}", func(h *mailAdminHandlers) adminHandlerFunc { return h.removeDKIM }},
	{"GET /api/v1/admin/mailboxes", func(h *mailAdminHandlers) adminHandlerFunc { return h.listMailboxes }},
	{"GET /api/v1/admin/mailboxes/{address}", func(h *mailAdminHandlers) adminHandlerFunc { return h.getMailbox }},
	{"PATCH /api/v1/admin/mailboxes/{address}", func(h *mailAdminHandlers) adminHandlerFunc { return h.setMailboxLimits }},
	{"GET /api/v1/admin/mailboxes/{address}/sign-ins", func(h *mailAdminHandlers) adminHandlerFunc { return h.mailboxSignIns }},
	{"POST /api/v1/admin/mailboxes/{address}/set-password-link", func(h *mailAdminHandlers) adminHandlerFunc { return h.sendSetPasswordLink }},
	{"PUT /api/v1/admin/mailboxes/{address}/system", func(h *mailAdminHandlers) adminHandlerFunc { return h.setMailboxSystem }},
	{"GET /api/v1/admin/mailboxes/{address}/send-keys", func(h *mailAdminHandlers) adminHandlerFunc { return h.listSendKeys }},
	{"POST /api/v1/admin/mailboxes/{address}/send-keys", func(h *mailAdminHandlers) adminHandlerFunc { return h.createSendKey }},
	{"DELETE /api/v1/admin/mailboxes/{address}/send-keys/{id}", func(h *mailAdminHandlers) adminHandlerFunc { return h.removeSendKey }},
	{"GET /api/v1/admin/mailboxes/{address}/app-passwords", func(h *mailAdminHandlers) adminHandlerFunc { return h.listAppPasswords }},
	{"DELETE /api/v1/admin/mailboxes/{address}/app-passwords/{id}", func(h *mailAdminHandlers) adminHandlerFunc { return h.removeAppPassword }},
	{"GET /api/v1/admin/mailboxes/{address}/factors", func(h *mailAdminHandlers) adminHandlerFunc { return h.listFactors }},
	{"POST /api/v1/admin/mailboxes/{address}/factors/reset", func(h *mailAdminHandlers) adminHandlerFunc { return h.resetFactors }},
	{"GET /api/v1/admin/sign-ins", func(h *mailAdminHandlers) adminHandlerFunc { return h.listSignIns }},
	{"GET /api/v1/admin/queue", func(h *mailAdminHandlers) adminHandlerFunc { return h.listQueue }},
	{"POST /api/v1/admin/queue/{id}/retry", func(h *mailAdminHandlers) adminHandlerFunc { return h.retryQueued }},
	{"POST /api/v1/admin/queue/{id}/held", func(h *mailAdminHandlers) adminHandlerFunc { return h.holdQueued }},
	{"DELETE /api/v1/admin/queue/{id}", func(h *mailAdminHandlers) adminHandlerFunc { return h.removeQueued }},
	{"POST /api/v1/admin/queue/actions", func(h *mailAdminHandlers) adminHandlerFunc { return h.queueAction }},
	{"GET /api/v1/admin/queue/history", func(h *mailAdminHandlers) adminHandlerFunc { return h.queueHistory }},
	{"GET /api/v1/admin/queue/hold-rules", func(h *mailAdminHandlers) adminHandlerFunc { return h.listHoldRules }},
	{"POST /api/v1/admin/queue/hold-rules", func(h *mailAdminHandlers) adminHandlerFunc { return h.addHoldRule }},
	{"DELETE /api/v1/admin/queue/hold-rules/{id}", func(h *mailAdminHandlers) adminHandlerFunc { return h.removeHoldRule }},
	{"GET /api/v1/admin/mailboxes/{address}/suppressed", func(h *mailAdminHandlers) adminHandlerFunc { return h.listSuppressed }},
	{"DELETE /api/v1/admin/mailboxes/{address}/suppressed/{suppressed}", func(h *mailAdminHandlers) adminHandlerFunc { return h.removeSuppressed }},
	{"GET /api/v1/admin/deliverability/blocklists", func(h *mailAdminHandlers) adminHandlerFunc { return h.listBlocklists }},
	{"GET /api/v1/admin/deliverability/reports", func(h *mailAdminHandlers) adminHandlerFunc { return h.deliverabilityReports }},
	{"GET /api/v1/admin/deliverability/reports/{kind}", func(h *mailAdminHandlers) adminHandlerFunc { return h.listReports }},
	{"GET /api/v1/admin/deliverability/reports/{kind}/{domain}/{id}", func(h *mailAdminHandlers) adminHandlerFunc { return h.getReport }},
	{"GET /api/v1/admin/domains/{domain}/report-addresses", func(h *mailAdminHandlers) adminHandlerFunc { return h.getReportAddresses }},
	{"PUT /api/v1/admin/domains/{domain}/report-addresses", func(h *mailAdminHandlers) adminHandlerFunc { return h.setReportAddresses }},
	{"GET /api/v1/admin/overview", func(h *mailAdminHandlers) adminHandlerFunc { return h.overview }},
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
	// checks keeps each domain's last DNS check, and blocklists the server's
	// last blocklist status, both looked up off the request path.
	checks     *refresher[[]mailadmin.MoxCheck]
	blocklists *refresher[[]mailadmin.MoxBlocklist]
	// records keeps each domain's records: mox looks up DNS for them, and
	// they change only with the domain, so they are fetched once and ahead.
	records *refresher[[]string]
	dkim    *dkimKeys
}

const (
	// checkFresh is how long a domain's check, or the blocklist status, is
	// shown before it is looked up again.
	checkFresh = 5 * time.Minute
	// recordsFresh is how long a domain's records are kept; they change only
	// when the domain does, which drops them at once.
	recordsFresh = time.Hour
	// parallelChecks bounds the domain checks at the mail server at once,
	// and the mail server calls a listing makes at once.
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
	case errors.Is(err, mailadmin.ErrNotSupported):
		writeJSON(w, http.StatusConflict, map[string]any{"error": "not_supported", "message": "Needs the Eigenpost build of mox."})
	case errors.As(err, &rejected):
		writeMailServerRefusal(w, r, "", err)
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
// postmaster aside, sorted. The catch-all alone doesn't put a mailbox in the
// domain: it goes with the domain.
func domainMailboxes(domain string, localparts map[string]string) []string {
	var out []string
	for localpart, account := range localparts {
		if localpart != "" && account != postmaster(domain) && !slices.Contains(out, account) {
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
	"MTASTS": "mta_sts", "SRVConf": "srv", "Autoconf": "autoconfig", "Autodiscover": "autodiscover",
}

func ready(checks []mailadmin.MoxCheck) bool { return failingAreas(checks) == 0 }

// dmarcReportsElsewhere is mox's error for a DMARC record whose reports go to
// another address than mox's own, often a DMARC report service. Mail is
// delivered and trusted either way, so it alone doesn't make a domain not ready.
const dmarcReportsElsewhere = "Configured DMARC reporting address is not present in record."

// SendsTrusted reports whether a domain's last DNS check, as kept, found
// nothing that makes other servers refuse or distrust mail sent from it.
func SendsTrusted(checks []mailadmin.MoxCheck) bool {
	return !slices.ContainsFunc(checks, func(c mailadmin.MoxCheck) bool {
		return slices.Contains([]string{"SPF", "DKIM", "DMARC"}, c.Area) && blocking(c)
	})
}

// failingAreas counts the required areas with an error that stops mail.
func failingAreas(checks []mailadmin.MoxCheck) int {
	var failing []string
	for _, c := range checks {
		if slices.Contains(requiredAreas, c.Area) && blocking(c) && !slices.Contains(failing, c.Area) {
			failing = append(failing, c.Area)
		}
	}
	return len(failing)
}

// blocking reports whether a check has an error that stops mail.
func blocking(c mailadmin.MoxCheck) bool {
	return slices.ContainsFunc(c.Errors, func(e string) bool { return c.Area != "DMARC" || e != dmarcReportsElsewhere })
}

// domainJSON is a domain as the contract shows it, with its last check and
// whether one is running.
func (h *mailAdminHandlers) domainJSON(name string, mailboxes int, disabled bool, catchAll string) map[string]any {
	out := map[string]any{
		"domain": name, "ready": nil, "checkedAt": nil, "checking": h.checks.checking(name),
		"mailboxes": mailboxes, "disabled": disabled, "catchAll": nil, "signInAt": "",
	}
	if h.SignInAt != nil {
		out["signInAt"] = h.SignInAt(name)
	}
	if last, ok := h.checks.last(name); ok {
		out["ready"], out["checkedAt"] = ready(last.value), last.at.UTC().Format(time.RFC3339)
	}
	if catchAll != "" {
		out["catchAll"] = catchAll
	}
	return out
}

// catchAll returns the address of the mailbox taking mail for unknown
// addresses at domain, "" for none.
func (h *mailAdminHandlers) catchAll(ctx context.Context, localparts map[string]string) (string, error) {
	account, ok := localparts[""]
	if !ok {
		return "", nil
	}
	a, err := h.Server.Account(ctx, account)
	if err != nil {
		return "", err
	}
	return toMailbox(a).Address, nil
}

// listDomains answers from what the mail server lists and each domain's last
// check; it never waits on DNS. Domains whose check is missing or stale are
// checked in the background for the next listing.
func (h *mailAdminHandlers) listDomains(w http.ResponseWriter, r *http.Request, _ string) {
	ctx := r.Context()
	domains, err := h.Server.Domains(ctx)
	if err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	type listed struct {
		mailboxes int
		catchAll  string
	}
	found := make([]listed, len(domains))
	names := make([]string, len(domains))
	for i, d := range domains {
		localparts, _, err := h.Server.DomainLocalparts(ctx, d.Name)
		if err != nil {
			writeMailAdminError(w, r, err)
			return
		}
		catchAll, err := h.catchAll(ctx, localparts)
		if err != nil {
			writeMailAdminError(w, r, err)
			return
		}
		mailboxes, err := h.mailboxesOf(ctx, d.Name, localparts)
		if err != nil {
			writeMailAdminError(w, r, err)
			return
		}
		found[i] = listed{mailboxes: len(mailboxes), catchAll: catchAll}
		names[i] = d.Name
	}
	// Started before answering, so each domain says whether it is being checked.
	h.checks.refreshStale(names...)
	h.records.refreshStale(names...)
	out := make([]map[string]any, len(domains))
	for i, d := range domains {
		out[i] = h.domainJSON(d.Name, found[i].mailboxes, d.Disabled, found[i].catchAll)
	}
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
	if !validDomain(domain) {
		writeInvalid(w, "domain", "Enter a domain such as example.com.")
		return
	}
	if err := h.Server.DomainAdd(r.Context(), domain, postmaster(domain), "postmaster"); err != nil {
		writeDomainFieldError(w, r, err)
		return
	}
	h.ensureSystemAddresses(r.Context(), adminID, domain)
	h.refreshRouting(r)
	audit(r, h.Activity, adminID, "domain.add", domain)
	h.checks.refreshStale(domain)
	h.records.refreshStale(domain)
	out := h.domainJSON(domain, 0, false, "")
	out["routedElsewhere"] = h.RoutedElsewhere != nil && h.RoutedElsewhere(domain)
	writeJSON(w, http.StatusCreated, out)
}

// writeDomainFieldError is writeMailAdminError, naming the domain field when
// the server refuses the domain itself.
func writeDomainFieldError(w http.ResponseWriter, r *http.Request, err error) {
	writeMailServerRefusal(w, r, "domain", err)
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
	mailboxes, err := h.mailboxesOf(ctx, domain, localparts)
	if err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	if len(mailboxes) > 0 {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "domain_not_empty", "message": "Remove the domain's mailboxes first."})
		return
	}
	own, err := h.Server.Account(ctx, postmaster(domain))
	hasOwn := err == nil
	if err != nil && !errors.Is(err, mailadmin.ErrNotFound) {
		writeMailAdminError(w, r, err)
		return
	}
	// A catch-all held by a mailbox elsewhere goes with the domain.
	if holder, ok := localparts[""]; ok && holder != postmaster(domain) {
		if err := h.Server.AddressRemove(ctx, "@"+domain); err != nil && !errors.Is(err, mailadmin.ErrNotFound) {
			writeMailAdminError(w, r, err)
			return
		}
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
	// Nothing but Eigenpost's own mail goes through the domain's noreply, so
	// its mailbox goes first; mox keeps a domain an account still uses.
	if localparts[mailadmin.NoReply] == noReply(domain) {
		if err := h.Server.AccountRemove(ctx, noReply(domain)); err != nil && !errors.Is(err, mailadmin.ErrNotFound) {
			writeMailAdminError(w, r, err)
			return
		}
	}
	if err := h.Server.DomainRemove(ctx, domain); err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	h.refreshRouting(r)
	if err := h.checks.forget(context.WithoutCancel(ctx), domain); err != nil {
		// The domain is gone either way; a kept check left behind is only
		// shown again if the domain is added back, and is checked afresh then.
		slog.Default().WarnContext(ctx, "admin: removing the removed domain's kept check failed", "domain", domain, "error", err)
	}
	if err := h.records.forget(ctx, domain); err != nil {
		slog.Default().WarnContext(ctx, "admin: forgetting the removed domain's records failed", "domain", domain, "error", err)
	}
	h.forgetDKIM(context.WithoutCancel(ctx), domain)
	audit(r, h.Activity, adminID, "domain.remove", domain)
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

// domainRecords answers the records the domain needs, without checking them.
func (h *mailAdminHandlers) domainRecords(w http.ResponseWriter, r *http.Request, _ string) {
	domain := normalDomain(r.PathValue("domain"))
	if domain == "" {
		writeMailAdminError(w, r, mailadmin.ErrNotFound)
		return
	}
	records, err := h.records.get(r.Context(), domain, false)
	if r.Context().Err() != nil {
		// Nobody is waiting for the answer; the lookup carries on for the next.
		return
	}
	if err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"records": records.value})
}

// domainChecks answers the domain's DNS checks. GET never waits: it answers
// the last result, and starts a check in the background when there is none or
// it is older than checkFresh. afresh (POST) checks again and waits. Requests
// for the same domain share one check.
func (h *mailAdminHandlers) domainChecks(afresh bool) adminHandlerFunc {
	return func(w http.ResponseWriter, r *http.Request, _ string) {
		domain := normalDomain(r.PathValue("domain"))
		if domain == "" {
			writeMailAdminError(w, r, mailadmin.ErrNotFound)
			return
		}
		var result fetched[[]mailadmin.MoxCheck]
		if afresh {
			var err error
			result, err = h.checks.get(r.Context(), domain, true)
			if r.Context().Err() != nil {
				// Nobody is waiting for the answer; the check carries on for the next.
				return
			}
			if err != nil {
				writeMailAdminError(w, r, err)
				return
			}
		} else {
			h.checks.refreshStale(domain)
			last, ok := h.checks.last(domain)
			if !ok {
				writeJSON(w, http.StatusOK, map[string]any{"ready": nil, "checkedAt": nil, "checking": true, "checks": []any{}})
				return
			}
			result = last
		}
		type check struct {
			Area         string   `json:"area"`
			OK           bool     `json:"ok"`
			Errors       []string `json:"errors"`
			Warnings     []string `json:"warnings"`
			Instructions []string `json:"instructions"`
		}
		out := make([]check, 0, len(result.value))
		for _, c := range result.value {
			out = append(out, check{
				Area: checkAreas[c.Area], OK: len(c.Errors) == 0,
				Errors: nonNil(c.Errors), Warnings: nonNil(c.Warnings), Instructions: nonNil(c.Instructions),
			})
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ready": ready(result.value), "checkedAt": result.at.UTC().Format(time.RFC3339),
			"checking": h.checks.checking(domain), "checks": out,
		})
	}
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
