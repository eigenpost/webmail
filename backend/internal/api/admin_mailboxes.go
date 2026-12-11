package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/mailadmin"
)

// mailboxJSON is one mailbox as the contract shows it.
type mailboxJSON struct {
	Address   string   `json:"address"`
	Addresses []string `json:"addresses"`
	Disabled  bool     `json:"disabled"`
	// System is a mailbox used by software, which sends only with send keys.
	System bool `json:"system"`
}

// toMailbox names a mailbox by its own address: the account's name, which the
// dashboard sets to the address it creates it with, else its first address.
// The rest are its extra addresses. A catch-all ("@domain") is the domain's
// setting, shown there, not one of the mailbox's addresses.
func toMailbox(a mailadmin.MoxAccount) mailboxJSON {
	var addresses []string
	for _, address := range a.Addresses {
		if !strings.HasPrefix(address, "@") {
			addresses = append(addresses, address)
		}
	}
	main := ""
	for _, address := range addresses {
		if strings.EqualFold(address, a.Name) {
			main = address
		}
	}
	if main == "" && len(addresses) > 0 {
		main = addresses[0]
	}
	extra := []string{}
	for _, address := range addresses {
		if address != main {
			extra = append(extra, address)
		}
	}
	return mailboxJSON{Address: strings.ToLower(main), Addresses: extra, Disabled: a.LoginDisabled != "", System: a.System}
}

// splitAddress returns an address's local part and domain, lower-cased, or false.
func splitAddress(address string) (string, string, bool) {
	normal, err := config.NormalizeAddress(address)
	if err != nil {
		return "", "", false
	}
	localPart, domain, _ := strings.Cut(normal, "@")
	return localPart, domain, true
}

// accountOf returns the account name of the mailbox address delivers to;
// mailadmin.ErrNotFound when no mailbox has it. A domain's own postmaster
// isn't one of the dashboard's mailboxes.
func (h *mailAdminHandlers) accountOf(ctx context.Context, address string) (string, error) {
	localPart, domain, ok := splitAddress(address)
	if !ok {
		return "", mailadmin.ErrNotFound
	}
	localparts, _, err := h.Server.DomainLocalparts(ctx, domain)
	if err != nil {
		return "", err
	}
	for lp, account := range localparts {
		if strings.EqualFold(lp, localPart) && account != postmaster(domain) {
			return account, nil
		}
	}
	return "", mailadmin.ErrNotFound
}

func (h *mailAdminHandlers) listMailboxes(w http.ResponseWriter, r *http.Request, _ string) {
	ctx := r.Context()
	domain := normalDomain(r.URL.Query().Get("domain"))
	if domain == "" {
		writeInvalid(w, "domain", "domain is required")
		return
	}
	localparts, _, err := h.Server.DomainLocalparts(ctx, domain)
	if err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	names, err := h.mailboxesOf(ctx, domain, localparts)
	if err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	out := make([]mailboxJSON, len(names))
	errs := make([]error, len(names))
	var wg sync.WaitGroup
	limit := make(chan struct{}, parallelChecks)
	for i, name := range names {
		wg.Go(func() {
			limit <- struct{}{}
			defer func() { <-limit }()
			account, err := h.Server.Account(ctx, name)
			out[i], errs[i] = toMailbox(account), err
		})
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, matching(ownMailboxes(domain, out), r.URL.Query().Get("q")))
}

// matching keeps the mailboxes with an address containing q, without case;
// all of them for an empty q.
func matching(mailboxes []mailboxJSON, q string) []mailboxJSON {
	q = strings.ToLower(strings.TrimSpace(q))
	if q == "" {
		return mailboxes
	}
	out := []mailboxJSON{}
	for _, m := range mailboxes {
		if strings.Contains(m.Address, q) || slices.ContainsFunc(m.Addresses, func(a string) bool { return strings.Contains(strings.ToLower(a), q) }) {
			out = append(out, m)
		}
	}
	return out
}

// ownMailboxes keeps the mailboxes whose own address is in domain, sorted: a
// mailbox elsewhere with an extra address here is listed under its own domain.
func ownMailboxes(domain string, all []mailboxJSON) []mailboxJSON {
	out := []mailboxJSON{}
	for _, m := range all {
		if strings.HasSuffix(m.Address, "@"+domain) {
			out = append(out, m)
		}
	}
	slices.SortFunc(out, func(a, b mailboxJSON) int { return strings.Compare(a.Address, b.Address) })
	return out
}

type addMailboxBody struct {
	Address  string `json:"address"`
	Password string `json:"password"` // never logged
	Invite   string `json:"invite"`
	// System makes a system mailbox, with no password and no invitation.
	System bool `json:"system"`
}

func (h *mailAdminHandlers) addMailbox(w http.ResponseWriter, r *http.Request, adminID string) {
	var body addMailboxBody
	if !decodeJSON(w, r, &body, invalidRequestBody) {
		return
	}
	address, err := config.NormalizeAddress(body.Address)
	if err != nil {
		writeInvalid(w, "address", "Enter an address such as alice@example.com.")
		return
	}
	switch {
	case body.System && (body.Password != "" || body.Invite != ""):
		writeInvalid(w, "system", "A system mailbox has no password or invitation.")
		return
	case body.System:
		if err := h.Server.CreateSystemMailbox(r.Context(), address); err != nil {
			writeMailAdminError(w, r, err)
			return
		}
		audit(r, h.Activity, adminID, "mailbox.add", address)
		audit(r, h.Activity, adminID, "mailbox.system.on", address)
		writeJSON(w, http.StatusCreated, mailboxJSON{Address: address, Addresses: []string{}, System: true})
		return
	case body.Password != "" && body.Invite != "":
		writeInvalid(w, "invite", "Give a password or an invitation address, not both.")
		return
	case body.Invite != "":
		invitation, err := h.Auth.CreateInvitation(r.Context(), auth.Inviter{AdminUserID: adminID}, address, body.Invite)
		if errors.Is(err, auth.ErrAddressTaken) {
			writeMailAdminError(w, r, mailadmin.ErrAddressTaken)
			return
		}
		if err != nil {
			writeInvitationError(w, err)
			return
		}
		// The invitation logs itself; this says it came from the dashboard.
		audit(r, h.Activity, adminID, "mailbox.invite", address)
		writeJSON(w, http.StatusCreated, invitationJSON(invitation))
		return
	case body.Password == "":
		writeInvalid(w, "password", "Enter a password or an invitation address.")
		return
	}
	if err := h.Server.CreateMailbox(r.Context(), address, body.Password); err != nil {
		writePasswordFieldError(w, r, err)
		return
	}
	audit(r, h.Activity, adminID, "mailbox.add", address)
	writeJSON(w, http.StatusCreated, mailboxJSON{Address: address, Addresses: []string{}})
}

// writePasswordFieldError answers a password the server refuses as
// password_rejected, with its reason, and anything else as usual.
func writePasswordFieldError(w http.ResponseWriter, r *http.Request, err error) {
	var rejected *mailadmin.ErrRejected
	if errors.As(err, &rejected) {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": "password_rejected", "message": rejected.Reason})
		return
	}
	writeMailAdminError(w, r, err)
}

func (h *mailAdminHandlers) setMailboxPassword(w http.ResponseWriter, r *http.Request, adminID string) {
	var body struct {
		Password string `json:"password"` // never logged
	}
	if !decodeJSON(w, r, &body, invalidRequestBody) {
		return
	}
	if body.Password == "" {
		writeInvalid(w, "password", "Enter a password.")
		return
	}
	address := strings.ToLower(r.PathValue("address"))
	account, err := h.accountOf(r.Context(), address)
	if err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	if err := h.Server.SetPassword(r.Context(), account, body.Password); err != nil {
		writePasswordFieldError(w, r, err)
		return
	}
	audit(r, h.Activity, adminID, "mailbox.password", address)
	w.WriteHeader(http.StatusNoContent)
}

func (h *mailAdminHandlers) setMailboxDisabled(w http.ResponseWriter, r *http.Request, adminID string) {
	var body struct {
		Disabled *bool `json:"disabled"`
	}
	if !decodeJSON(w, r, &body, invalidRequestBody) {
		return
	}
	if body.Disabled == nil {
		writeInvalid(w, "disabled", "disabled is required")
		return
	}
	address := strings.ToLower(r.PathValue("address"))
	account, err := h.accountOf(r.Context(), address)
	if err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	message, action := "", "mailbox.enable"
	if *body.Disabled {
		message, action = disabledMessage, "mailbox.disable"
	}
	if err := h.Server.SetLoginDisabled(r.Context(), account, message); err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	audit(r, h.Activity, adminID, action, address)
	w.WriteHeader(http.StatusNoContent)
}

func (h *mailAdminHandlers) removeMailbox(w http.ResponseWriter, r *http.Request, adminID string) {
	var body struct {
		Confirm string `json:"confirm"`
	}
	if !decodeJSON(w, r, &body, invalidRequestBody) {
		return
	}
	address := strings.ToLower(r.PathValue("address"))
	if !strings.EqualFold(strings.TrimSpace(body.Confirm), address) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "confirm_mismatch", "field": "confirm", "message": "Type the mailbox's address to delete it."})
		return
	}
	ctx := r.Context()
	last, err := h.Auth.LastAdministratorMailbox(ctx, adminID, address)
	if err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	if last {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "last_administrator", "message": "This is the last administrator's mailbox."})
		return
	}
	account, err := h.accountOf(ctx, address)
	if err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	instead, err := h.ownMailbox(ctx, adminID)
	if err != nil && !errors.Is(err, mailadmin.ErrNotFound) {
		writeMailAdminError(w, r, err)
		return
	}
	if err := h.Server.LeaveSystemAddresses(ctx, account, instead); err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	if err := h.Server.AccountRemove(ctx, account); err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	audit(r, h.Activity, adminID, "mailbox.remove", address)
	w.WriteHeader(http.StatusNoContent)
}

func (h *mailAdminHandlers) addExtraAddress(w http.ResponseWriter, r *http.Request, adminID string) {
	var body struct {
		Address string `json:"address"`
	}
	if !decodeJSON(w, r, &body, invalidRequestBody) {
		return
	}
	extra, err := config.NormalizeAddress(body.Address)
	if err != nil {
		writeInvalid(w, "address", "Enter an address such as hello@example.com.")
		return
	}
	ctx := r.Context()
	mailbox := strings.ToLower(r.PathValue("address"))
	account, err := h.accountOf(ctx, mailbox)
	if err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	if err := h.Server.AddressAdd(ctx, extra, account); err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	audit(r, h.Activity, adminID, "address.add", extra, "mailbox", mailbox)
	updated, err := h.Server.Account(ctx, account)
	if err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, toMailbox(updated))
}

func (h *mailAdminHandlers) removeExtraAddress(w http.ResponseWriter, r *http.Request, adminID string) {
	ctx := r.Context()
	mailbox := strings.ToLower(r.PathValue("address"))
	extra := strings.ToLower(r.PathValue("extra"))
	account, err := h.accountOf(ctx, mailbox)
	if err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	current, err := h.Server.Account(ctx, account)
	if err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	shown := toMailbox(current)
	if extra == shown.Address {
		writeInvalid(w, "extra", "That is the mailbox's own address.")
		return
	}
	stored := ""
	for _, a := range shown.Addresses {
		if strings.EqualFold(a, extra) {
			stored = a
		}
	}
	if stored == "" {
		writeMailAdminError(w, r, mailadmin.ErrNotFound)
		return
	}
	if err := h.Server.AddressRemove(ctx, stored); err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	audit(r, h.Activity, adminID, "address.remove", extra, "mailbox", mailbox)
	w.WriteHeader(http.StatusNoContent)
}

// aliasJSON is one alias as the contract shows it.
type aliasJSON struct {
	Address string   `json:"address"`
	Members []string `json:"members"`
	Public  bool     `json:"public"`
}

type aliasBody struct {
	Address string   `json:"address"`
	Members []string `json:"members"`
	Public  bool     `json:"public"`
}

func (h *mailAdminHandlers) listAliases(w http.ResponseWriter, r *http.Request, _ string) {
	domain := normalDomain(r.URL.Query().Get("domain"))
	if domain == "" {
		writeInvalid(w, "domain", "domain is required")
		return
	}
	_, aliases, err := h.Server.DomainLocalparts(r.Context(), domain)
	if err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	out := make([]aliasJSON, 0, len(aliases))
	for lp, a := range aliases {
		// These two are on the domain's System addresses page.
		if lp == mailadmin.Postmaster || lp == mailadmin.Abuse {
			continue
		}
		out = append(out, aliasJSON{Address: lp + "@" + domain, Members: nonNil(a.Addresses), Public: a.PostPublic})
	}
	slices.SortFunc(out, func(a, b aliasJSON) int { return strings.Compare(a.Address, b.Address) })
	writeJSON(w, http.StatusOK, out)
}

// members normalises an alias's members, which must name at least one.
func members(w http.ResponseWriter, in []string) ([]string, bool) {
	out := []string{}
	for _, m := range in {
		address, err := config.NormalizeAddress(m)
		if err != nil {
			writeInvalid(w, "members", "Each member must be an address.")
			return nil, false
		}
		if !slices.Contains(out, address) {
			out = append(out, address)
		}
	}
	if len(out) == 0 {
		writeInvalid(w, "members", "Add at least one member.")
		return nil, false
	}
	return out, true
}

// writeMembersError names the members field when the server refuses them,
// such as a member that isn't one of its addresses.
func writeMembersError(w http.ResponseWriter, r *http.Request, err error) {
	writeMailServerRefusal(w, r, "members", err)
}

func (h *mailAdminHandlers) addAlias(w http.ResponseWriter, r *http.Request, adminID string) {
	var body aliasBody
	if !decodeJSON(w, r, &body, invalidRequestBody) {
		return
	}
	localPart, domain, ok := splitAddress(body.Address)
	if !ok {
		writeInvalid(w, "address", "Enter an address such as team@example.com.")
		return
	}
	list, ok := members(w, body.Members)
	if !ok {
		return
	}
	if err := h.Server.AliasAdd(r.Context(), localPart, domain, mailadmin.MoxAlias{Addresses: list, PostPublic: body.Public}); err != nil {
		writeMembersError(w, r, err)
		return
	}
	address := localPart + "@" + domain
	audit(r, h.Activity, adminID, "alias.add", address, "members", len(list), "public", body.Public)
	writeJSON(w, http.StatusCreated, aliasJSON{Address: address, Members: list, Public: body.Public})
}

// updateAlias makes the alias's members and who may post exactly the body's:
// new members first, so it never has none along the way.
func (h *mailAdminHandlers) updateAlias(w http.ResponseWriter, r *http.Request, adminID string) {
	var body aliasBody
	if !decodeJSON(w, r, &body, invalidRequestBody) {
		return
	}
	localPart, domain, ok := splitAddress(r.PathValue("address"))
	if !ok {
		writeMailAdminError(w, r, mailadmin.ErrNotFound)
		return
	}
	address := localPart + "@" + domain
	if body.Address != "" && !strings.EqualFold(strings.TrimSpace(body.Address), address) {
		writeInvalid(w, "address", "An alias's address can't change; add a new one.")
		return
	}
	list, ok := members(w, body.Members)
	if !ok {
		return
	}
	ctx := r.Context()
	_, aliases, err := h.Server.DomainLocalparts(ctx, domain)
	if err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	current, ok := aliases[localPart]
	if !ok {
		writeMailAdminError(w, r, mailadmin.ErrNotFound)
		return
	}
	var add, remove []string
	for _, m := range list {
		if !slices.Contains(current.Addresses, m) {
			add = append(add, m)
		}
	}
	for _, m := range current.Addresses {
		if !slices.Contains(list, m) {
			remove = append(remove, m)
		}
	}
	if len(add) > 0 {
		if err := h.Server.AliasAddressesAdd(ctx, localPart, domain, add); err != nil {
			writeMembersError(w, r, err)
			return
		}
	}
	if len(remove) > 0 {
		if err := h.Server.AliasAddressesRemove(ctx, localPart, domain, remove); err != nil {
			writeMembersError(w, r, err)
			return
		}
	}
	if current.PostPublic != body.Public {
		if err := h.Server.AliasUpdate(ctx, localPart, domain, body.Public, current.ListMembers, current.AllowMsgFrom); err != nil {
			writeMailAdminError(w, r, err)
			return
		}
	}
	audit(r, h.Activity, adminID, "alias.update", address, "added", len(add), "removed", len(remove), "public", body.Public)
	writeJSON(w, http.StatusOK, aliasJSON{Address: address, Members: list, Public: body.Public})
}

func (h *mailAdminHandlers) removeAlias(w http.ResponseWriter, r *http.Request, adminID string) {
	localPart, domain, ok := splitAddress(r.PathValue("address"))
	if !ok {
		writeMailAdminError(w, r, mailadmin.ErrNotFound)
		return
	}
	if err := h.Server.AliasRemove(r.Context(), localPart, domain); err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	audit(r, h.Activity, adminID, "alias.remove", localPart+"@"+domain)
	w.WriteHeader(http.StatusNoContent)
}
