package api

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/eigenpost/webmail/backend/internal/mailadmin"
)

// A mailbox's second factors are the person's own: an administrator sees their
// names and, after checking who asks, removes them all for someone who lost
// them, never adds one.

// listFactors lists a mailbox's second factors, names only.
func (h *mailAdminHandlers) listFactors(w http.ResponseWriter, r *http.Request, _ string) {
	ctx := r.Context()
	account, err := h.accountOf(ctx, r.PathValue("address"))
	if err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	list, err := h.Server.Factors(ctx, account)
	if err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	out := make([]map[string]any, 0, len(list))
	for _, f := range list {
		var used any
		if !f.LastUsed.IsZero() {
			used = f.LastUsed.UTC().Format(time.RFC3339)
		}
		out = append(out, map[string]any{
			"id": strconv.FormatInt(f.ID, 10), "type": f.Type, "name": f.Name,
			"createdAt": f.Created.UTC().Format(time.RFC3339), "lastUsedAt": used,
		})
	}
	writeJSON(w, http.StatusOK, out)
}

// resetFactors removes every second factor and recovery code of a mailbox,
// typed again to confirm. The mail server ends the mailbox's sessions and app
// passwords and tells the person; Eigenpost signs out everyone holding it.
func (h *mailAdminHandlers) resetFactors(w http.ResponseWriter, r *http.Request, adminID string) {
	var body struct {
		Confirm string `json:"confirm"`
	}
	if !decodeJSON(w, r, &body, invalidRequestBody) {
		return
	}
	ctx := r.Context()
	address := strings.ToLower(strings.TrimSpace(r.PathValue("address")))
	if !strings.EqualFold(strings.TrimSpace(body.Confirm), address) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "confirm_mismatch", "field": "confirm", "message": "Type the address to reset its second factor."})
		return
	}
	account, err := h.accountOf(ctx, address)
	if err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	if err := h.Server.ResetFactors(ctx, account); err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	audit(r, h.Activity, adminID, "mailbox.factors.reset", address)
	// The factors are gone already; failing to end Eigenpost's sessions too
	// leaves them without mail, since the mail server ended theirs.
	if err := h.Auth.SignOutMailbox(ctx, adminID, address); err != nil {
		writeInternalError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// getDomainSecondFactor answers whether a domain's mailboxes must use a
// second factor.
func (h *mailAdminHandlers) getDomainSecondFactor(w http.ResponseWriter, r *http.Request, _ string) {
	conf, err := h.Server.DomainConfig(r.Context(), normalDomain(r.PathValue("domain")))
	if err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	if !conf.SecondFactorSupported {
		writeMailAdminError(w, r, mailadmin.ErrNotSupported)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"required": conf.SecondFactorRequired})
}

// setDomainSecondFactor makes a domain's mailboxes sign in with a second
// factor, and mail apps with app passwords only, or not.
func (h *mailAdminHandlers) setDomainSecondFactor(w http.ResponseWriter, r *http.Request, adminID string) {
	var body struct {
		Required *bool `json:"required"`
	}
	if !decodeJSON(w, r, &body, invalidRequestBody) {
		return
	}
	if body.Required == nil {
		writeInvalid(w, "required", "required is true or false.")
		return
	}
	domain := normalDomain(r.PathValue("domain"))
	if err := h.Server.SetDomainSecondFactor(r.Context(), domain, *body.Required); err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	setting := "optional"
	if *body.Required {
		setting = "required"
	}
	audit(r, h.Activity, adminID, "domain.second_factor", domain, "secondFactor", setting)
	w.WriteHeader(http.StatusNoContent)
}
