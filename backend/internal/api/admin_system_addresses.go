package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/eigenpost/webmail/backend/internal/mailadmin"
)

type systemAddressJSON struct {
	Kind      string   `json:"kind"`
	Address   string   `json:"address"`
	State     string   `json:"state"`
	DeliverTo []string `json:"deliverTo"`
	// Problem is why noreply's last mail went out from the System emails
	// sender instead; "" when it didn't.
	Problem string `json:"problem"`
}

// listSystemAddresses answers a domain's postmaster, abuse and noreply.
func (h *mailAdminHandlers) listSystemAddresses(w http.ResponseWriter, r *http.Request, _ string) {
	h.writeSystemAddresses(w, r, normalDomain(r.PathValue("domain")))
}

func (h *mailAdminHandlers) writeSystemAddresses(w http.ResponseWriter, r *http.Request, domain string) {
	found, err := h.Server.SystemAddresses(r.Context(), domain)
	if err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	out := make([]systemAddressJSON, len(found))
	for i, a := range found {
		out[i] = systemAddressJSON{Kind: a.Kind, Address: a.Address, State: string(a.State), DeliverTo: nonNil(a.DeliverTo)}
		if a.Kind == mailadmin.NoReply && h.SenderProblem != nil {
			out[i].Problem = h.SenderProblem(domain)
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// setSystemAddress chooses who a domain's postmaster or abuse reaches.
func (h *mailAdminHandlers) setSystemAddress(w http.ResponseWriter, r *http.Request, adminID string) {
	kind := strings.ToLower(r.PathValue("kind"))
	if kind != mailadmin.Postmaster && kind != mailadmin.Abuse {
		writeMailAdminError(w, r, mailadmin.ErrNotFound)
		return
	}
	var body struct {
		DeliverTo []string `json:"deliverTo"`
	}
	if !decodeJSON(w, r, &body, invalidRequestBody) {
		return
	}
	list, ok := members(w, body.DeliverTo)
	if !ok {
		return
	}
	domain := normalDomain(r.PathValue("domain"))
	if err := h.Server.SetDeliverTo(r.Context(), domain, kind, list); err != nil {
		writeMembersError(w, r, err)
		return
	}
	audit(r, h.Activity, adminID, "domain.system_address", kind+"@"+domain, "members", len(list))
	h.writeSystemAddresses(w, r, domain)
}

// setUpSystemAddresses makes the missing system addresses of every domain,
// postmaster and abuse reaching the administrator who asks.
func (h *mailAdminHandlers) setUpSystemAddresses(w http.ResponseWriter, r *http.Request, adminID string) {
	ctx := r.Context()
	to, err := h.ownMailbox(ctx, adminID)
	if errors.Is(err, mailadmin.ErrNotFound) {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "no_mailbox_here", "message": "Your own mailbox isn't on this server. Choose where each address delivers instead."})
		return
	}
	if err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	domains, err := h.Server.Domains(ctx)
	if err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	failed := []string{}
	for _, d := range domains {
		if err := h.Server.EnsureSystemAddresses(ctx, d.Name, []string{to}); err != nil {
			slog.Default().ErrorContext(ctx, "admin: a domain's system addresses couldn't be set up", "domain", d.Name, "error", err)
			failed = append(failed, d.Name)
		}
	}
	audit(r, h.Activity, adminID, "domain.system_addresses", "", "failed", len(failed))
	writeJSON(w, http.StatusOK, map[string]any{"failed": failed})
}

// ownMailbox is the administrator's own address on the server;
// mailadmin.ErrNotFound when they sign in with one elsewhere.
func (h *mailAdminHandlers) ownMailbox(ctx context.Context, adminID string) (string, error) {
	users, err := h.Auth.ListUsers(ctx, adminID)
	if err != nil {
		return "", err
	}
	for _, u := range users {
		if u.ID == adminID {
			address := strings.ToLower(u.Address)
			if _, err := h.Server.AccountOf(ctx, address); err != nil {
				return "", err
			}
			return address, nil
		}
	}
	return "", mailadmin.ErrNotFound
}

// ensureSystemAddresses gives a domain just added its system addresses. The
// domain works without them and its page shows what is missing, so a failure
// is only logged.
func (h *mailAdminHandlers) ensureSystemAddresses(ctx context.Context, adminID, domain string) {
	to, err := h.ownMailbox(ctx, adminID)
	if err == nil {
		err = h.Server.EnsureSystemAddresses(ctx, domain, []string{to})
	}
	if err != nil {
		slog.Default().WarnContext(ctx, "admin: the new domain's system addresses couldn't be set up", "domain", domain, "error", err)
	}
}

// mailboxesOf is domainMailboxes without the domain's own noreply, when that
// is a system mailbox.
func (h *mailAdminHandlers) mailboxesOf(ctx context.Context, domain string, localparts map[string]string) ([]string, error) {
	all := domainMailboxes(domain, localparts)
	if localparts[mailadmin.NoReply] != noReply(domain) {
		return all, nil
	}
	name, system, err := h.Server.NoReplyAccount(ctx, domain)
	if err != nil || !system {
		return all, err
	}
	out := all[:0]
	for _, account := range all {
		if account != name {
			out = append(out, account)
		}
	}
	return out, nil
}

// noReply is the account of the mailbox a domain's own mail is sent from.
func noReply(domain string) string { return mailadmin.NoReply + "@" + domain }
