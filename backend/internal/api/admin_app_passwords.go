package api

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/eigenpost/webmail/backend/internal/mailadmin"
)

// appPasswordJSON is an app password as the contract shows it; never its
// value, which only the person sees, once.
func appPasswordJSON(id int64, name, scope string, created, lastUsed time.Time, lastAddress string) map[string]any {
	var used any
	if !lastUsed.IsZero() {
		used = lastUsed.UTC().Format(time.RFC3339)
	}
	return map[string]any{
		"id": strconv.FormatInt(id, 10), "name": name, "scope": scope,
		"createdAt": created.UTC().Format(time.RFC3339), "lastUsedAt": used, "lastAddress": lastAddress,
	}
}

// listAppPasswords lists a mailbox's app passwords. An administrator never
// makes one: only the person does, for their own devices.
func (h *mailAdminHandlers) listAppPasswords(w http.ResponseWriter, r *http.Request, _ string) {
	ctx := r.Context()
	account, err := h.accountOf(ctx, r.PathValue("address"))
	if err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	list, err := h.Server.AppPasswords(ctx, account)
	if err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	out := make([]map[string]any, 0, len(list))
	for _, p := range list {
		out = append(out, appPasswordJSON(p.ID, p.Name, p.Scope, p.Created, p.LastUsed, p.LastAddress))
	}
	writeJSON(w, http.StatusOK, out)
}

// removeAppPassword removes one of a mailbox's app passwords; the device
// using it is refused from then on.
func (h *mailAdminHandlers) removeAppPassword(w http.ResponseWriter, r *http.Request, adminID string) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeMailAdminError(w, r, mailadmin.ErrNotFound)
		return
	}
	ctx := r.Context()
	address := strings.ToLower(r.PathValue("address"))
	account, err := h.accountOf(ctx, address)
	if err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	if err := h.Server.RemoveAppPassword(ctx, account, id); err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	audit(r, h.Activity, adminID, "mailbox.appPassword.remove", address, "id", id)
	w.WriteHeader(http.StatusNoContent)
}
