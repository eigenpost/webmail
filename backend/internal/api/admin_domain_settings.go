package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/eigenpost/webmail/backend/internal/mailadmin"
)

// setCatchAll makes a mailbox take the domain's mail for addresses it doesn't
// have, or, with mailbox null, stops that. mox keeps a catch-all as the
// address "@domain" on the mailbox, so it goes when the mailbox does.
func (h *mailAdminHandlers) setCatchAll(w http.ResponseWriter, r *http.Request, adminID string) {
	var body struct {
		Mailbox *string `json:"mailbox"`
	}
	if !decodeJSON(w, r, &body, invalidRequestBody) {
		return
	}
	ctx := r.Context()
	domain := normalDomain(r.PathValue("domain"))
	localparts, _, err := h.Server.DomainLocalparts(ctx, domain)
	if err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	catchAll := "@" + domain
	current, has := localparts[""]
	target := ""
	if body.Mailbox != nil && strings.TrimSpace(*body.Mailbox) != "" {
		target, err = h.accountOf(ctx, strings.TrimSpace(*body.Mailbox))
		if errors.Is(err, mailadmin.ErrNotFound) {
			writeInvalid(w, "mailbox", "No mailbox has that address.")
			return
		}
		if err != nil {
			writeMailAdminError(w, r, err)
			return
		}
	}
	if has && current == target {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if has {
		if err := h.Server.AddressRemove(ctx, catchAll); err != nil && !errors.Is(err, mailadmin.ErrNotFound) {
			writeMailAdminError(w, r, err)
			return
		}
	}
	if target != "" {
		if err := h.Server.AddressAdd(ctx, catchAll, target); err != nil {
			writeMailAdminError(w, r, err)
			return
		}
	}
	mailbox := ""
	if target != "" {
		mailbox = strings.ToLower(strings.TrimSpace(*body.Mailbox))
	}
	audit(r, h.Activity, adminID, "domain.catch_all", domain, "mailbox", mailbox)
	w.WriteHeader(http.StatusNoContent)
}

// setDomainDisabled turns a domain off, so the mail server refuses its mail
// in and out, or on again. Turning it off needs the domain typed again.
func (h *mailAdminHandlers) setDomainDisabled(w http.ResponseWriter, r *http.Request, adminID string) {
	var body struct {
		Disabled *bool  `json:"disabled"`
		Confirm  string `json:"confirm"`
	}
	if !decodeJSON(w, r, &body, invalidRequestBody) {
		return
	}
	if body.Disabled == nil {
		writeInvalid(w, "disabled", "disabled is required")
		return
	}
	domain := normalDomain(r.PathValue("domain"))
	if *body.Disabled && normalDomain(body.Confirm) != domain {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "confirm_mismatch", "field": "confirm", "message": "Type the domain to turn it off."})
		return
	}
	if err := h.Server.SetDomainDisabled(r.Context(), domain, *body.Disabled); err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	action := "domain.enable"
	if *body.Disabled {
		action = "domain.disable"
	}
	audit(r, h.Activity, adminID, action, domain)
	w.WriteHeader(http.StatusNoContent)
}

// clientSettings answers the IMAP and SMTP settings a mail app needs for the
// domain: of the ways the mail server offers each, TLS from the start before
// STARTTLS.
func (h *mailAdminHandlers) clientSettings(w http.ResponseWriter, r *http.Request, _ string) {
	configs, err := h.Server.ClientConfigs(r.Context(), normalDomain(r.PathValue("domain")))
	if err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	imap, okIMAP := pickClientConfig(configs, "IMAP")
	smtp, okSMTP := pickClientConfig(configs, "SMTP")
	if !okIMAP || !okSMTP {
		writeMailAdminError(w, r, &mailadmin.ErrUnavailable{Err: errors.New("the mail server offers no secure IMAP or SMTP")})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"imap": imap, "smtp": smtp})
}

// pickClientConfig returns the setting for protocol ("IMAP", or "SMTP" for
// mox's "Submission (SMTP)") with TLS from the start, else with STARTTLS.
// One without either isn't offered to a mail app.
func pickClientConfig(configs []mailadmin.MoxClientConfig, protocol string) (map[string]any, bool) {
	for _, security := range []string{"tls", "starttls"} {
		for _, c := range configs {
			if !strings.Contains(c.Protocol, protocol) || clientSecurity(c.Note) != security {
				continue
			}
			return map[string]any{"host": c.Host, "port": c.Port, "security": security}, true
		}
	}
	return nil, false
}

// clientSecurity reads mox's note on a setting: "with TLS", "STARTTLS
// optional", "STARTTLS required", ...; "" for one without either.
func clientSecurity(note string) string {
	note = strings.ToLower(note)
	switch {
	case strings.Contains(note, "no starttls"):
		return ""
	case strings.Contains(note, "starttls"):
		return "starttls"
	case strings.Contains(note, "tls"):
		return "tls"
	}
	return ""
}
