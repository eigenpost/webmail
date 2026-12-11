package api

import (
	"cmp"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/eigenpost/webmail/backend/internal/mailadmin"
)

// mailboxDetail is a mailbox with its storage and limits, and whether a
// set-password link can be sent for it: a system mailbox has no password to
// set, and without system mail nothing can be sent.
func (h *mailAdminHandlers) mailboxDetail(a mailadmin.MoxAccount) map[string]any {
	m := toMailbox(a)
	links := !m.System && m.Address != "" && h.Auth.SetPasswordLinksAvailable(m.Address)
	return map[string]any{
		"address": m.Address, "addresses": m.Addresses, "disabled": m.Disabled, "system": m.System,
		"setPasswordLinks": links, "name": a.FullName,
		"storageUsed": a.StorageUsed, "storageLimit": a.Limits.Storage,
		"sendLimit": a.Limits.Send, "newRecipientLimit": a.Limits.NewRecipients,
	}
}

func (h *mailAdminHandlers) getMailbox(w http.ResponseWriter, r *http.Request, _ string) {
	account, err := h.accountOf(r.Context(), r.PathValue("address"))
	if err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	a, err := h.Server.Account(r.Context(), account)
	if err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, h.mailboxDetail(a))
}

// setMailboxLimits changes the limits the body names; the others stay.
func (h *mailAdminHandlers) setMailboxLimits(w http.ResponseWriter, r *http.Request, adminID string) {
	var body struct {
		StorageLimit      *int64 `json:"storageLimit"`
		SendLimit         *int32 `json:"sendLimit"`
		NewRecipientLimit *int32 `json:"newRecipientLimit"`
	}
	if !decodeJSON(w, r, &body, invalidRequestBody) {
		return
	}
	for field, negative := range map[string]bool{
		"storageLimit":      body.StorageLimit != nil && *body.StorageLimit < 0,
		"sendLimit":         body.SendLimit != nil && *body.SendLimit < 0,
		"newRecipientLimit": body.NewRecipientLimit != nil && *body.NewRecipientLimit < 0,
	} {
		if negative {
			writeInvalid(w, field, "Enter 0 for no limit, or more.")
			return
		}
	}
	ctx := r.Context()
	address := strings.ToLower(r.PathValue("address"))
	account, err := h.accountOf(ctx, address)
	if err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	current, err := h.Server.Account(ctx, account)
	if err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	limits := current.Limits
	if body.StorageLimit != nil {
		limits.Storage = *body.StorageLimit
	}
	if body.SendLimit != nil {
		limits.Send = *body.SendLimit
	}
	if body.NewRecipientLimit != nil {
		limits.NewRecipients = *body.NewRecipientLimit
	}
	if limits != current.Limits {
		if err := h.Server.SetLimits(ctx, account, limits); err != nil {
			writeMailAdminError(w, r, err)
			return
		}
		audit(r, h.Activity, adminID, "mailbox.limits", address,
			"storageLimit", limits.Storage, "sendLimit", limits.Send, "newRecipientLimit", limits.NewRecipients)
	}
	updated, err := h.Server.Account(ctx, account)
	if err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, h.mailboxDetail(updated))
}

const (
	// mailboxSignIns is how many sign-ins a mailbox's detail shows.
	mailboxSignIns = 50
	// serverSignIns is how many the sign-ins page shows.
	serverSignIns = 200
	// signInsRead is how many the sign-ins page reads to pick them from, so
	// failures older than the newest successes still come first.
	signInsRead = 2000
)

// signInJSON is a sign-in group as the contract shows it.
func signInJSON(in mailadmin.MoxSignIn) map[string]any {
	return map[string]any{
		"address": in.Address, "result": in.Result, "at": in.Last.UTC().Format(time.RFC3339),
		"firstAt": in.First.UTC().Format(time.RFC3339), "count": in.Count, "remoteIp": in.RemoteIP,
		"protocol": in.Protocol, "mechanism": in.Mechanism, "userAgent": in.UserAgent,
	}
}

// signIns leaves out what mox records as a sign-in but isn't one: a web
// session carrying on, which it counts on every request.
func signIns(all []mailadmin.MoxSignIn) []mailadmin.MoxSignIn {
	return slices.DeleteFunc(all, func(in mailadmin.MoxSignIn) bool { return in.Mechanism == "websession" })
}

func (h *mailAdminHandlers) mailboxSignIns(w http.ResponseWriter, r *http.Request, _ string) {
	account, err := h.accountOf(r.Context(), r.PathValue("address"))
	if err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	found, err := h.Server.SignIns(r.Context(), account, signInsRead)
	if err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	found = signIns(found)
	out := make([]map[string]any, 0, min(len(found), mailboxSignIns))
	for _, in := range found[:min(len(found), mailboxSignIns)] {
		out = append(out, signInJSON(in))
	}
	writeJSON(w, http.StatusOK, out)
}

// listSignIns answers the mail server's sign-ins, with an address at the
// domain when one is asked for, failed first, then newest.
func (h *mailAdminHandlers) listSignIns(w http.ResponseWriter, r *http.Request, _ string) {
	result := r.URL.Query().Get("result")
	if result != "" && result != "all" && result != "failed" {
		writeInvalid(w, "result", "result is failed or all")
		return
	}
	found, err := h.Server.SignIns(r.Context(), "", signInsRead)
	if err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	found = signIns(found)
	if domain := normalDomain(r.URL.Query().Get("domain")); domain != "" {
		found = slices.DeleteFunc(found, func(in mailadmin.MoxSignIn) bool { return !atDomain(in.Address, domain) })
	}
	if result == "failed" {
		found = slices.DeleteFunc(found, func(in mailadmin.MoxSignIn) bool { return !signInFailed(in) })
	}
	slices.SortStableFunc(found, func(a, b mailadmin.MoxSignIn) int {
		return cmp.Or(cmp.Compare(failedFirst(a), failedFirst(b)), b.Last.Compare(a.Last))
	})
	out := make([]map[string]any, 0, min(len(found), serverSignIns))
	for _, in := range found[:min(len(found), serverSignIns)] {
		out = append(out, signInJSON(in))
	}
	writeJSON(w, http.StatusOK, out)
}

func failedFirst(in mailadmin.MoxSignIn) int {
	if !signInFailed(in) {
		return 1
	}
	return 0
}

// signInFailed reports whether a sign-in failed. The right password with the
// second factor asked next didn't: its own attempt follows.
func signInFailed(in mailadmin.MoxSignIn) bool {
	return in.Result != "ok" && in.Result != "factorasked"
}
