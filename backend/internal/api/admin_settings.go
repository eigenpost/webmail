package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/eigenpost/webmail/backend/internal/access"
	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/discovery"
	"github.com/eigenpost/webmail/backend/internal/mailadmin"
	"github.com/eigenpost/webmail/backend/internal/publicaddr"
	"github.com/eigenpost/webmail/backend/internal/settings"
)

// ServerTester connects to a mail server's IMAP, SMTP and Sieve without
// signing in, and names the first that didn't answer as it should: "imap",
// "smtp" or "sieve", "" when all did.
type ServerTester func(ctx context.Context, server config.Server) string

// KeyInfo is one key of the secrets keyset.
type KeyInfo struct {
	ID        string
	CreatedAt time.Time
	Active    bool
}

// KeysAdmin lists and rotates the secrets keyset.
type KeysAdmin interface {
	List(ctx context.Context) ([]KeyInfo, error)
	// Resealing reports whether stored secrets are being sealed again.
	Resealing() bool
	ResealFailed() bool
	// Rotate adds a new active key and seals every stored secret with it in
	// the background. It returns the new key's id.
	Rotate(ctx context.Context) (string, error)
}

// SettingsAdmin is what the admin app's settings and keys routes act on.
type SettingsAdmin struct {
	Auth     AdminCheck
	Settings *settings.Store
	Activity ActivityLog
	// Test checks a mail server for the mailServers setting.
	Test ServerTester
	// AdminHosts, when set, gives the admin app's hosts in force to the
	// bundled mail server's web server before they are kept; nil without
	// one.
	AdminHosts func(ctx context.Context, hosts []string) error
	// Changed, when set, hears of each setting kept: setup moves on when its
	// screens are answered. It reports whether the setting finished setup.
	Changed func(ctx context.Context, key string) (setupFinished bool)
	// InSetup, when set, reports whether setup is still to finish: until it
	// does, the sign-in list must name someone, or nobody chosen could sign
	// in to finish it.
	InSetup func() bool
	// Users finds the administrator saving the sign-in lists, so lists that
	// would refuse them are refused; nil skips that check.
	Users UserLookup
	// Bundled reports whether the bundled server serves a domain, whose
	// addresses the sign-in lists allow unless blocked; nil without one.
	Bundled func(domain string) bool
	Keys    KeysAdmin
	// Discover finds a domain's mail servers as setup does; an error that is
	// discovery.ErrNotFound means nothing answered.
	Discover func(ctx context.Context, domain string) (config.Server, error)
	// LookupHost resolves a name to its IPv4 and IPv6 addresses, for the
	// admin host check.
	LookupHost func(ctx context.Context, host string) ([]netip.Addr, error)
	// PublicAddresses are the server's own public addresses; nil for none.
	PublicAddresses func(ctx context.Context) publicaddr.Addresses
	// MailTest and SenderFor send the system mail test: SenderFor makes the
	// sender to try, MailTest sends through it.
	MailTest  SystemMailTester
	SenderFor SystemMailSenderFor
	// SystemMailboxes, when set, is the bundled server, whose system
	// mailboxes Eigenpost's own mail can be sent from; nil without one.
	SystemMailboxes *BundledSystemMail
	// Access decides who may sign in, to refuse access rules that would
	// refuse the administrator saving them; nil skips that check.
	Access *access.Evaluator
	// checkTimeout replaces hostCheckTimeout when set, so a test needn't
	// wait the full time.
	checkTimeout time.Duration
	// mailTests counts each administrator's system mail tests.
	mailTests *auth.Limiter
}

// SettingsAdminRoutes are the patterns NewSettingsAdminHandlers serves.
var SettingsAdminRoutes = []string{
	"GET /api/v1/admin/settings",
	"PUT /api/v1/admin/settings/{key}",
	"DELETE /api/v1/admin/settings/{key}",
	"POST /api/v1/admin/settings/mailServers/test",
	"GET /api/v1/admin/keys",
	"POST /api/v1/admin/keys/rotate",
	"POST /api/v1/admin/settings/adminHosts/check",
	"POST /api/v1/admin/settings/mailServers/find",
	"POST /api/v1/admin/settings/systemMail/test",
	systemMailboxRoute,
}

// NewSettingsAdminHandlers serves the settings the operator file holds, and
// the keys that seal stored secrets.
func NewSettingsAdminHandlers(d SettingsAdmin) http.Handler {
	d.mailTests = auth.NewLimiter(systemMailTestLimit)
	mux := http.NewServeMux()
	mux.Handle(SettingsAdminRoutes[0], adminOnly(d.Auth, d.list))
	mux.Handle(SettingsAdminRoutes[1], adminOnly(d.Auth, d.put))
	mux.Handle(SettingsAdminRoutes[2], adminOnly(d.Auth, d.remove))
	mux.Handle(SettingsAdminRoutes[3], adminOnly(d.Auth, d.testServer))
	mux.Handle(SettingsAdminRoutes[4], adminOnly(d.Auth, d.listKeys))
	mux.Handle(SettingsAdminRoutes[5], adminOnly(d.Auth, d.rotateKeys))
	mux.Handle(SettingsAdminRoutes[6], adminOnly(d.Auth, d.checkHosts))
	mux.Handle(SettingsAdminRoutes[7], adminOnly(d.Auth, d.findServer))
	mux.Handle(SettingsAdminRoutes[8], adminOnly(d.Auth, d.testSystemMail))
	mux.Handle(SettingsAdminRoutes[9], adminOnly(d.Auth, d.listSystemMailboxes))
	return mux
}

func (d SettingsAdmin) list(w http.ResponseWriter, r *http.Request, _ string) {
	all := d.Settings.All()
	all[config.KeySystemMail] = d.showSystemMail(r.Context(), all[config.KeySystemMail])
	writeJSON(w, http.StatusOK, all)
}

func writeSettingNotFound(w http.ResponseWriter) {
	writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found", "message": "no such setting"})
}

// writeSettingError answers a value the settings can't take, or a failure.
func writeSettingError(w http.ResponseWriter, r *http.Request, err error) {
	var invalid *config.SettingError
	switch {
	case errors.Is(err, settings.ErrUnknownKey):
		writeSettingNotFound(w)
	case errors.As(err, &invalid):
		field := invalid.Field
		if field == "" {
			field = invalid.Key
		}
		writeInvalid(w, field, invalid.Reason)
	default:
		writeInternalError(w, r, err)
	}
}

func (d SettingsAdmin) put(w http.ResponseWriter, r *http.Request, adminID string) {
	key := r.PathValue("key")
	if _, err := d.Settings.Get(key); err != nil {
		writeSettingError(w, r, err)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxJSONBodyBytes)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		if isBodyTooLarge(err) {
			writePayloadTooLarge(w, maxJSONBodyBytes)
			return
		}
		writeInvalid(w, key, "The value couldn't be read.")
		return
	}
	if key == config.KeySystemMail {
		d.putSystemMail(w, r, adminID, body)
		return
	}
	if key == config.KeySignIn && d.InSetup != nil && d.InSetup() {
		var v settings.Lists
		// A value that doesn't decode is refused by the store below, with
		// its own field.
		if json.Unmarshal(body, &v) == nil && len(v.Allow) == 0 {
			writeInvalid(w, "allow", "Allow at least one domain.")
			return
		}
	}
	if key == config.KeySignIn && d.Users != nil {
		var v settings.Lists
		// A value that doesn't decode or pass is refused by the store
		// below, with its own field.
		if json.Unmarshal(body, &v) == nil {
			if lists, err := config.NewAccessList(key, v.Allow, v.Block); err == nil {
				admin, err := d.Users.GetUser(r.Context(), adminID)
				if err != nil {
					writeInternalError(w, r, err)
					return
				}
				if field := d.locksOut(lists, admin.SignInSubject()); field != "" {
					writeJSON(w, http.StatusUnprocessableEntity, map[string]any{
						"error": "signin_locks_you_out", "field": field, "message": "These lists would stop you signing in.",
					})
					return
				}
			}
		}
	}
	if key == config.KeyAccess && d.Users != nil && d.Access != nil {
		// Rules that don't pass are refused by the store below, with the
		// rule at fault.
		if rules, blocklist, domains, err := d.Settings.ParseAccess(body); err == nil {
			admin, err := d.Users.GetUser(r.Context(), adminID)
			if err != nil {
				writeInternalError(w, r, err)
				return
			}
			decision := d.Access.WithRules(rules).WithBlocklist(blocklist).WithDomains(domains).Decide(r.Context(), admin.SignInSubject(), access.SignIn, "")
			if !decision.Allowed {
				field := "rules"
				i, sent := decision.Rule.Sent()
				switch {
				case decision.Blocked >= 0 && decision.BlockedAt != "":
					field = fmt.Sprintf("domains[%d].blocklist[%d]", slices.IndexFunc(domains, func(d config.AccessDomain) bool { return d.Domain == decision.BlockedAt }), i)
				case decision.Blocked >= 0:
					field = fmt.Sprintf("blocklist[%d]", i)
				case sent:
					field = fmt.Sprintf("rules[%d]", i)
				}
				writeJSON(w, http.StatusUnprocessableEntity, map[string]any{
					"error": "signin_locks_you_out", "field": field, "message": "These rules would stop you signing in.",
				})
				return
			}
		}
	}
	if key == config.KeyAdminHosts && d.AdminHosts != nil {
		var v settings.AdminHosts
		if err := json.Unmarshal(body, &v); err != nil {
			writeInvalid(w, key, "not a valid value")
			return
		}
		hosts, err := config.NewAdminHosts(v.Hosts)
		if err != nil {
			writeSettingError(w, r, err)
			return
		}
		// The mail server serves them first, so a host is never named
		// without a web server behind it.
		if err := d.AdminHosts(r.Context(), hosts); err != nil {
			writeAdminHostsError(w, r, v.Hosts, err)
			return
		}
	}
	entry, err := d.Settings.Put(r.Context(), key, body, adminID)
	if err != nil {
		writeSettingError(w, r, err)
		return
	}
	audit(r, d.Activity, adminID, "settings."+key, "")
	if d.Changed != nil && d.Changed(r.Context(), key) {
		audit(r, d.Activity, adminID, "setup.finish", "")
	}
	writeJSON(w, http.StatusOK, entry)
}

// UserLookup finds a person by id. auth.Service implements it.
type UserLookup interface {
	GetUser(ctx context.Context, userID string) (auth.User, error)
}

// locksOut names the list in lists that would refuse subject, the
// administrator's sign-in address, as sign-in matches it (the bundled
// server's domains allowed unless blocked): "block" when a block entry
// refuses it, whatever the allow list says, else "allow"; "" when they let
// it in.
func (d SettingsAdmin) locksOut(lists config.AccessList, subject string) string {
	if lists.Blocked(subject) {
		return "block"
	}
	if lists.Allowed(subject) {
		return ""
	}
	if d.Bundled != nil {
		if address, err := config.NormalizeAddress(subject); err == nil {
			_, domain, _ := strings.Cut(address, "@")
			if d.Bundled(domain) {
				return ""
			}
		}
	}
	return "allow"
}

// writeAdminHostsError answers a failure to serve the admin hosts on the
// mail server's web server. Every answer has a code and a message of its
// own: what mox says when it refuses a save is about its configuration
// files, so it goes to the log, not to the screen.
func writeAdminHostsError(w http.ResponseWriter, r *http.Request, sent []string, err error) {
	var inUse *mailadmin.ErrHostInUse
	var rejected *mailadmin.ErrRejected
	switch {
	case errors.Is(err, mailadmin.ErrNoWebmailSite):
		writeJSON(w, http.StatusConflict, map[string]any{
			"error": "webmail_site_missing", "field": "hosts",
			"message": "The mail server has no site for the webmail yet, so the admin app can't be added beside it.",
		})
	case errors.As(err, &inUse):
		writeJSON(w, http.StatusConflict, map[string]any{
			"error": "host_in_use", "field": hostField(sent, inUse.Host),
			"message": inUse.Host + " is already another site on the mail server.",
		})
	case errors.As(err, &rejected), errors.Is(err, mailadmin.ErrNotFound), errors.Is(err, mailadmin.ErrAddressTaken):
		slog.Default().ErrorContext(r.Context(), "admin: the mail server refused the admin hosts", "error", err)
		writeJSON(w, http.StatusConflict, map[string]any{
			"error": "web_server_refused", "message": "The mail server refused the change to its web server.",
		})
	default:
		writeMailAdminError(w, r, err)
	}
}

// hostField names the entry of the hosts as sent that stands for host once
// checked, so the refusal points at what the admin typed; "hosts" when none
// does.
func hostField(sent []string, host string) string {
	for i, h := range sent {
		if checked, err := config.NewAdminHosts([]string{h}); err == nil && slices.Contains(checked, host) {
			return fmt.Sprintf("hosts[%d]", i)
		}
	}
	return "hosts"
}

// remove puts the file's value, or the default, back in force; it answers
// the setting as it then is.
func (d SettingsAdmin) remove(w http.ResponseWriter, r *http.Request, adminID string) {
	key := r.PathValue("key")
	var before []systemSender
	if key == config.KeySystemMail {
		before = d.systemMailSenders(r.Context())
	}
	entry, err := d.Settings.Delete(r.Context(), key)
	if err != nil {
		writeSettingError(w, r, err)
		return
	}
	if key == config.KeySystemMail {
		// Back to the file's sender, or none: a system mailbox the admin
		// app's sender used no longer needs Eigenpost's key.
		if after := d.systemMailSenders(r.Context()); before != nil && after != nil {
			d.leave(r.Context(), before, after)
		}
		entry = d.showSystemMail(r.Context(), entry)
	}
	if key == config.KeyAdminHosts && d.AdminHosts != nil {
		var hosts []string
		if v, ok := entry.Value.(settings.AdminHosts); ok {
			hosts = v.Hosts
		}
		if err := d.AdminHosts(r.Context(), hosts); err != nil {
			// The setting is back to the file's; the mail server catches up
			// when the hosts next change.
			slog.Default().ErrorContext(r.Context(), "admin: the mail server's web server keeps the old admin hosts", "error", err)
		}
	}
	audit(r, d.Activity, adminID, "settings."+key, "")
	writeJSON(w, http.StatusOK, entry)
}

func (d SettingsAdmin) testServer(w http.ResponseWriter, r *http.Request, _ string) {
	r.Body = http.MaxBytesReader(w, r.Body, maxJSONBodyBytes)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		if isBodyTooLarge(err) {
			writePayloadTooLarge(w, maxJSONBodyBytes)
			return
		}
		writeInvalid(w, "server", "The server couldn't be read.")
		return
	}
	var v settings.Server
	if err := json.Unmarshal(body, &v); err != nil {
		writeInvalid(w, "server", "not a valid server")
		return
	}
	server, err := v.Check(config.KeyMailServers, "")
	if err != nil {
		writeSettingError(w, r, err)
		return
	}
	which := d.Test(r.Context(), server)
	writeJSON(w, http.StatusOK, map[string]any{"ok": which == "", "which": orNull(which)})
}

func (d SettingsAdmin) listKeys(w http.ResponseWriter, r *http.Request, _ string) {
	keys, err := d.Keys.List(r.Context())
	if err != nil {
		writeInternalError(w, r, err)
		return
	}
	out := make([]map[string]any, 0, len(keys))
	for _, k := range keys {
		out = append(out, map[string]any{"id": k.ID, "createdAt": rfc3339(k.CreatedAt), "active": k.Active})
	}
	writeJSON(w, http.StatusOK, map[string]any{"keys": out, "resealing": d.Keys.Resealing(), "resealFailed": d.Keys.ResealFailed()})
}

func (d SettingsAdmin) rotateKeys(w http.ResponseWriter, r *http.Request, adminID string) {
	id, err := d.Keys.Rotate(r.Context())
	if err != nil {
		writeInternalError(w, r, err)
		return
	}
	audit(r, d.Activity, adminID, "keys.rotate", id)
	w.WriteHeader(http.StatusAccepted)
}

const (
	// maxHostChecks is the most names one admin host check takes.
	maxHostChecks = 20
	// hostCheckTimeout bounds the whole check: the names are looked up side
	// by side, and one that hasn't answered by then counts as unresolved.
	hostCheckTimeout = 3 * time.Second
)

// checkHosts tells, for each name, what it resolves to and whether that is
// this server, so the admin app can show which records are still missing.
func (d SettingsAdmin) checkHosts(w http.ResponseWriter, r *http.Request, _ string) {
	var body struct {
		Hosts []string `json:"hosts"`
	}
	if !decodeStrictJSON(w, r, &body, invalidRequestBody) {
		return
	}
	if len(body.Hosts) > maxHostChecks {
		writeInvalid(w, "hosts", "Check at most 20 names at once.")
		return
	}
	hosts, err := config.NewAdminHosts(body.Hosts)
	if err != nil {
		writeSettingError(w, r, err)
		return
	}
	timeout := hostCheckTimeout
	if d.checkTimeout > 0 {
		timeout = d.checkTimeout
	}
	ctx, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()
	ours := publicAddresses(ctx, d.PublicAddresses)

	type result struct {
		Host      string   `json:"host"`
		OK        bool     `json:"ok"`
		Addresses []string `json:"addresses"`
	}
	out := make([]result, len(hosts))
	var wg sync.WaitGroup
	for i, host := range hosts {
		wg.Go(func() {
			addrs := d.resolveHost(ctx, host)
			res := result{Host: host, Addresses: make([]string, 0, len(addrs))}
			for _, ip := range addrs {
				res.Addresses = append(res.Addresses, ip.String())
				if ip == ours.IPv4 || ip == ours.IPv6 {
					res.OK = true
				}
			}
			out[i] = res
		})
	}
	wg.Wait()
	writeJSON(w, http.StatusOK, out)
}

// resolveHost is the addresses host stands for, in order and without
// repeats: an address given outright stands for itself. A name that doesn't
// resolve has none.
func (d SettingsAdmin) resolveHost(ctx context.Context, host string) []netip.Addr {
	if ip, err := netip.ParseAddr(host); err == nil {
		return []netip.Addr{ip.Unmap()}
	}
	if d.LookupHost == nil {
		return nil
	}
	found, err := d.LookupHost(ctx, host)
	if err != nil {
		slog.Default().InfoContext(ctx, "admin: an admin host didn't resolve", "host", host, "error", err)
		return nil
	}
	out := make([]netip.Addr, 0, len(found))
	for _, ip := range found {
		ip = ip.Unmap().WithZone("")
		if ip.IsValid() && !slices.Contains(out, ip) {
			out = append(out, ip)
		}
	}
	return out
}

// discoveredNothing tells a discovery that found nothing from one that
// failed: discovery giving up in its own time, while the request still waits,
// found nothing either.
func discoveredNothing(ctx context.Context, err error) bool {
	return errors.Is(err, discovery.ErrNotFound) || errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil
}

// findServer finds a domain's mail servers the way setup does, and tests
// them before offering them.
func (d SettingsAdmin) findServer(w http.ResponseWriter, r *http.Request, _ string) {
	var body struct {
		Domain string `json:"domain"`
	}
	if !decodeStrictJSON(w, r, &body, invalidRequestBody) {
		return
	}
	name, err := config.NewMailDomain(body.Domain)
	if err != nil || strings.HasPrefix(name, "*") || strings.TrimSpace(body.Domain) == "" {
		writeInvalid(w, "domain", "That isn't a domain.")
		return
	}
	notFound := func() {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found", "message": "No mail server was found for that domain."})
	}
	if d.Discover == nil {
		notFound()
		return
	}
	server, err := d.Discover(r.Context(), name)
	switch {
	case discoveredNothing(r.Context(), err):
		slog.Default().InfoContext(r.Context(), "settings: no mail server found", "domain", name, "error", err)
		notFound()
		return
	case err != nil:
		writeInternalError(w, r, err)
		return
	}
	if which := d.Test(r.Context(), server); which != "" {
		writeUnreachable(w, which)
		return
	}
	writeJSON(w, http.StatusOK, serverJSON(server))
}
