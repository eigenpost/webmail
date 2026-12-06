package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/eigenpost/webmail/backend/internal/mailadmin"
)

// Outgoing mail beyond the queue itself: the rules that hold new mail back,
// which finished messages the history shows, and the addresses a mailbox's
// mail is no longer sent to.

// historyFilter is the history's mailbox and result filters, or false after
// answering 400. The mailbox narrows it to what that mailbox sent.
func (h *mailAdminHandlers) historyFilter(w http.ResponseWriter, r *http.Request) (mailadmin.MoxRetiredFilter, bool) {
	var filter mailadmin.MoxRetiredFilter
	query := r.URL.Query()
	switch query.Get("result") {
	case "", "all":
	case "failed":
		delivered := false
		filter.Delivered = &delivered
	case "delivered":
		delivered := true
		filter.Delivered = &delivered
	default:
		writeInvalid(w, "result", "result is all, failed or delivered")
		return filter, false
	}
	if mailbox := strings.TrimSpace(query.Get("mailbox")); mailbox != "" {
		account, err := h.accountOf(r.Context(), mailbox)
		if errors.Is(err, mailadmin.ErrNotFound) {
			writeInvalid(w, "mailbox", "mailbox is a mailbox on this server")
			return filter, false
		}
		if err != nil {
			writeMailAdminError(w, r, err)
			return filter, false
		}
		filter.Account = account
	}
	return filter, true
}

// mailboxOfAccount is the address the dashboard shows the account by. An
// account gone meanwhile, or one without an address, is shown by its name.
func (h *mailAdminHandlers) mailboxOfAccount(ctx context.Context, account string) (string, error) {
	a, err := h.Server.Account(ctx, account)
	if errors.Is(err, mailadmin.ErrNotFound) {
		return strings.ToLower(account), nil
	}
	if err != nil {
		return "", err
	}
	if address := toMailbox(a).Address; address != "" {
		return address, nil
	}
	return strings.ToLower(account), nil
}

// holdRuleJSON is a hold rule as the contract shows it, its account named by
// mailbox ("" for any).
func holdRuleJSON(rule mailadmin.MoxHoldRule, mailbox string) map[string]any {
	return map[string]any{
		"id": strconv.FormatInt(rule.ID, 10), "mailbox": mailbox,
		"senderDomain": rule.SenderDomain, "recipientDomain": rule.RecipientDomain,
	}
}

// holdRuleTarget is what the activity log names a rule by: its mailbox,
// else its sender domain, else its recipient domain.
func holdRuleTarget(mailbox string, rule mailadmin.MoxHoldRule) string {
	switch {
	case mailbox != "":
		return mailbox
	case rule.SenderDomain != "":
		return rule.SenderDomain
	}
	return rule.RecipientDomain
}

func (h *mailAdminHandlers) listHoldRules(w http.ResponseWriter, r *http.Request, _ string) {
	ctx := r.Context()
	rules, err := h.Server.HoldRules(ctx)
	if err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	// Rules are few, and several may name one account.
	mailboxes := map[string]string{"": ""}
	out := make([]map[string]any, 0, len(rules))
	for _, rule := range rules {
		mailbox, ok := mailboxes[rule.Account]
		if !ok {
			if mailbox, err = h.mailboxOfAccount(ctx, rule.Account); err != nil {
				writeMailAdminError(w, r, err)
				return
			}
			mailboxes[rule.Account] = mailbox
		}
		out = append(out, holdRuleJSON(rule, mailbox))
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *mailAdminHandlers) addHoldRule(w http.ResponseWriter, r *http.Request, adminID string) {
	var body struct {
		Mailbox         string `json:"mailbox"`
		SenderDomain    string `json:"senderDomain"`
		RecipientDomain string `json:"recipientDomain"`
	}
	if !decodeJSON(w, r, &body, invalidRequestBody) {
		return
	}
	ctx := r.Context()
	rule := mailadmin.MoxHoldRule{SenderDomain: normalDomain(body.SenderDomain), RecipientDomain: normalDomain(body.RecipientDomain)}
	mailbox := strings.TrimSpace(body.Mailbox)
	if mailbox == "" && rule.SenderDomain == "" && rule.RecipientDomain == "" {
		// A rule naming nothing would hold every message sent. No one field
		// is wrong, so none is named.
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_request", "message": "Name a mailbox, a sender domain or a recipient domain."})
		return
	}
	if rule.SenderDomain != "" && !validDomain(rule.SenderDomain) {
		writeInvalid(w, "senderDomain", "Enter a domain such as example.com.")
		return
	}
	if rule.RecipientDomain != "" && !validDomain(rule.RecipientDomain) {
		writeInvalid(w, "recipientDomain", "Enter a domain such as example.com.")
		return
	}
	if mailbox != "" {
		account, err := h.accountOf(ctx, mailbox)
		if errors.Is(err, mailadmin.ErrNotFound) {
			writeInvalid(w, "mailbox", "No mailbox on this server has that address.")
			return
		}
		if err != nil {
			writeMailAdminError(w, r, err)
			return
		}
		rule.Account = account
		if mailbox, err = h.mailboxOfAccount(ctx, account); err != nil {
			writeMailAdminError(w, r, err)
			return
		}
	}
	saved, err := h.Server.HoldRuleAdd(ctx, rule)
	if err != nil {
		writeMailServerRefusal(w, r, "", err)
		return
	}
	audit(r, h.Activity, adminID, "hold_rule.add", holdRuleTarget(mailbox, saved),
		"id", saved.ID, "senderDomain", saved.SenderDomain, "recipientDomain", saved.RecipientDomain)
	writeJSON(w, http.StatusCreated, holdRuleJSON(saved, mailbox))
}

func (h *mailAdminHandlers) removeHoldRule(w http.ResponseWriter, r *http.Request, adminID string) {
	id, ok := queueID(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	// Read first, so the activity log can say which rule went.
	rules, err := h.Server.HoldRules(ctx)
	if err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	var rule mailadmin.MoxHoldRule
	for _, candidate := range rules {
		if candidate.ID == id {
			rule = candidate
		}
	}
	if rule.ID == 0 {
		writeMailAdminError(w, r, mailadmin.ErrNotFound)
		return
	}
	mailbox := ""
	if rule.Account != "" {
		if mailbox, err = h.mailboxOfAccount(ctx, rule.Account); err != nil {
			writeMailAdminError(w, r, err)
			return
		}
	}
	if err := h.Server.HoldRuleRemove(ctx, id); err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	audit(r, h.Activity, adminID, "hold_rule.remove", holdRuleTarget(mailbox, rule),
		"id", rule.ID, "senderDomain", rule.SenderDomain, "recipientDomain", rule.RecipientDomain)
	w.WriteHeader(http.StatusNoContent)
}

func (h *mailAdminHandlers) listSuppressed(w http.ResponseWriter, r *http.Request, _ string) {
	ctx := r.Context()
	account, err := h.accountOf(ctx, r.PathValue("address"))
	if err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	suppressed, err := h.Server.Suppressions(ctx, account)
	if err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	out := make([]map[string]any, 0, len(suppressed))
	for _, s := range suppressed {
		out = append(out, map[string]any{"address": s.Address, "reason": s.Reason, "at": rfc3339(s.At), "manual": s.Manual})
	}
	writeJSON(w, http.StatusOK, out)
}

// removeSuppressed lets the mailbox's mail go to the address again. An
// address that wasn't suppressed is answered the same.
func (h *mailAdminHandlers) removeSuppressed(w http.ResponseWriter, r *http.Request, adminID string) {
	ctx := r.Context()
	address := strings.ToLower(r.PathValue("address"))
	suppressed := strings.TrimSpace(r.PathValue("suppressed"))
	if !validAddress(suppressed) {
		writeInvalid(w, "suppressed", "Not an address.")
		return
	}
	account, err := h.accountOf(ctx, address)
	if err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	if err := h.Server.SuppressionRemove(ctx, account, suppressed); err != nil {
		writeMailServerRefusal(w, r, "", err)
		return
	}
	audit(r, h.Activity, adminID, "suppressed.remove", address, "suppressed", suppressed)
	w.WriteHeader(http.StatusNoContent)
}
