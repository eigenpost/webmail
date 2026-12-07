package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/eigenpost/webmail/backend/internal/auth"
)

// AssistantPeople is the part of auth.Service the assistant routes use: the
// stored User, for the address the operator's assistant lists match, and
// their accounts, to name each granted account by its address.
type AssistantPeople interface {
	GetUser(ctx context.Context, userID string) (auth.User, error)
	ListAccounts(ctx context.Context, userID string) ([]auth.AccountSummary, error)
}

// NewAssistantHandlers serves the signed-in User's assistant connections:
// GET and POST /api/v1/assistants, PATCH and DELETE /api/v1/assistants/{id},
// POST /api/v1/assistants/{id}/revoke and GET /api/v1/assistants/{id}/activity.
// Mount it behind RequireAccessToken; the User comes from the request
// context. allowed is the operator's switch for a sign-in address
// ((*config.Config).AssistantsAllowed); site gives the public origin for a
// request, such as https://mail.example.com: one install serves several
// domains, and the assistant endpoint's address is the one at the domain the
// person is using.
func NewAssistantHandlers(assistants *auth.Assistants, people AssistantPeople, allowed func(address string) bool, site func(r *http.Request) string) http.Handler {
	h := &assistantHandlers{
		assistants: assistants,
		people:     people,
		allowed:    allowed,
		site:       site,
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/assistants", h.withPerson(h.list))
	mux.HandleFunc("POST /api/v1/assistants", h.withPerson(h.create))
	mux.HandleFunc("PATCH /api/v1/assistants/{id}", h.withPerson(h.update))
	mux.HandleFunc("POST /api/v1/assistants/{id}/revoke", h.withPerson(h.revoke))
	mux.HandleFunc("DELETE /api/v1/assistants/{id}", h.withPerson(h.delete))
	mux.HandleFunc("GET /api/v1/assistants/{id}/activity", h.withPerson(h.activity))
	return mux
}

type assistantHandlers struct {
	assistants *auth.Assistants
	people     AssistantPeople
	allowed    func(address string) bool
	site       func(r *http.Request) string
}

// assistantPerson is the signed-in User as the assistant routes need them:
// the stored User and their accounts by ID.
type assistantPerson struct {
	user     auth.User
	accounts map[string]assistantAccountJSON
}

// accountsOf names the IDs by address, in the order given, leaving out any
// that is no longer the person's.
func (p assistantPerson) accountsOf(ids []string) []assistantAccountJSON {
	out := make([]assistantAccountJSON, 0, len(ids))
	for _, id := range ids {
		if a, ok := p.accounts[id]; ok {
			out = append(out, a)
		}
	}
	return out
}

// withPerson loads the signed-in User and their accounts, and answers 404
// assistants_off when the operator turned assistants off for them. The User
// in the request context is built from the token alone, without the sign-in
// address the operator's lists match, so the stored User is read.
func (h *assistantHandlers) withPerson(next func(http.ResponseWriter, *http.Request, assistantPerson)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctxUser, ok := UserFromContext(r.Context())
		if !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthenticated"})
			return
		}
		user, err := h.people.GetUser(r.Context(), ctxUser.ID)
		if err != nil {
			writeInternalError(w, r, err)
			return
		}
		if !h.allowed(user.SignInSubject()) {
			writeJSON(w, http.StatusNotFound, map[string]any{
				"error":   "assistants_off",
				"message": "Assistants are turned off",
			})
			return
		}
		accounts, err := h.people.ListAccounts(r.Context(), user.ID)
		if err != nil {
			writeInternalError(w, r, err)
			return
		}
		person := assistantPerson{user: user, accounts: make(map[string]assistantAccountJSON, len(accounts))}
		for _, a := range accounts {
			address := accountAddress(user, a)
			if address == "" {
				// A server that signs in with a bare local part has no
				// address to show; the username is what the person typed.
				address = a.IMAPUsername
			}
			person.accounts[a.ID] = assistantAccountJSON{ID: a.ID, Address: address}
		}
		next(w, r, person)
	}
}

type assistantAccountJSON struct {
	ID      string `json:"id"`
	Address string `json:"address"`
}

type assistantConnectionJSON struct {
	ID         string                 `json:"id"`
	Name       string                 `json:"name"`
	Permission string                 `json:"permission"`
	Accounts   []assistantAccountJSON `json:"accounts"`
	Origin     string                 `json:"origin"`
	CreatedAt  time.Time              `json:"createdAt"`
	LastUsedAt *time.Time             `json:"lastUsedAt"`
	RevokedAt  *time.Time             `json:"revokedAt"`
}

func (p assistantPerson) connectionJSON(c auth.AssistantConnection) assistantConnectionJSON {
	return assistantConnectionJSON{
		ID:         c.ID,
		Name:       c.Name,
		Permission: string(c.Permission),
		Accounts:   p.accountsOf(c.AccountIDs),
		Origin:     string(c.Origin),
		CreatedAt:  c.CreatedAt,
		LastUsedAt: c.LastUsedAt,
		RevokedAt:  c.RevokedAt,
	}
}

type assistantActivityJSON struct {
	ID       int64                 `json:"id"`
	At       time.Time             `json:"at"`
	Tool     string                `json:"tool"`
	Account  *assistantAccountJSON `json:"account"`
	Folder   *string               `json:"folder"`
	Count    *int                  `json:"count"`
	DraftUID *uint32               `json:"draftUid"`
	Outcome  string                `json:"outcome"`
	Reason   *string               `json:"reason"`
}

func (p assistantPerson) activityJSON(e auth.AssistantActivity) assistantActivityJSON {
	out := assistantActivityJSON{
		ID:       e.ID,
		At:       e.At,
		Tool:     e.Tool,
		Folder:   nonEmpty(e.Folder),
		Count:    e.Count,
		DraftUID: e.DraftUID,
		Outcome:  string(e.Outcome),
		Reason:   nonEmpty(e.Reason),
	}
	// An account removed since the call has no address left to show.
	if a, ok := p.accounts[e.AccountID]; ok {
		out.Account = &a
	}
	return out
}

func nonEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func (h *assistantHandlers) list(w http.ResponseWriter, r *http.Request, p assistantPerson) {
	connections, err := h.assistants.List(r.Context(), p.user.ID)
	if err != nil {
		writeInternalError(w, r, err)
		return
	}
	out := make([]assistantConnectionJSON, 0, len(connections))
	// The store keeps them oldest first; the newest is listed first.
	for _, c := range slices.Backward(connections) {
		out = append(out, p.connectionJSON(c))
	}
	writeJSON(w, http.StatusOK, map[string]any{"address": strings.TrimRight(h.site(r), "/") + "/mcp", "connections": out})
}

func (h *assistantHandlers) create(w http.ResponseWriter, r *http.Request, p assistantPerson) {
	var body struct {
		Name       string   `json:"name"`
		Permission string   `json:"permission"`
		AccountIDs []string `json:"accountIds"`
	}
	if !decodeJSON(w, r, &body, invalidRequestBody) {
		return
	}
	c, secret, err := h.assistants.Create(r.Context(), p.user.ID, auth.NewAssistant{
		Name:       body.Name,
		Permission: auth.AssistantPermission(body.Permission),
		AccountIDs: body.AccountIDs,
	})
	if err != nil {
		writeAssistantError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"connection": p.connectionJSON(c), "secret": secret})
}

func (h *assistantHandlers) update(w http.ResponseWriter, r *http.Request, p assistantPerson) {
	var body struct {
		Name       *string   `json:"name"`
		Permission *string   `json:"permission"`
		AccountIDs *[]string `json:"accountIds"`
	}
	if !decodeJSON(w, r, &body, invalidRequestBody) {
		return
	}
	change := auth.AssistantChange{Name: body.Name, AccountIDs: body.AccountIDs}
	if body.Permission != nil {
		permission := auth.AssistantPermission(*body.Permission)
		change.Permission = &permission
	}
	c, err := h.assistants.Update(r.Context(), p.user.ID, r.PathValue("id"), change)
	if err != nil {
		writeAssistantError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, p.connectionJSON(c))
}

func (h *assistantHandlers) revoke(w http.ResponseWriter, r *http.Request, p assistantPerson) {
	c, err := h.assistants.Revoke(r.Context(), p.user.ID, r.PathValue("id"))
	if err != nil {
		writeAssistantError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, p.connectionJSON(c))
}

func (h *assistantHandlers) delete(w http.ResponseWriter, r *http.Request, p assistantPerson) {
	if err := h.assistants.Delete(r.Context(), p.user.ID, r.PathValue("id")); err != nil {
		writeAssistantError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *assistantHandlers) activity(w http.ResponseWriter, r *http.Request, p assistantPerson) {
	var before int64
	if v := r.URL.Query().Get("before"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 1 {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error":   "bad_request",
				"message": "invalid before query parameter: want a positive integer, got " + strconv.Quote(v),
			})
			return
		}
		before = n
	}
	page, err := h.assistants.Activity(r.Context(), p.user.ID, r.PathValue("id"), before)
	if err != nil {
		writeAssistantError(w, r, err)
		return
	}
	entries := make([]assistantActivityJSON, 0, len(page.Entries))
	for _, e := range page.Entries {
		entries = append(entries, p.activityJSON(e))
	}
	var next *int64
	if page.Next != 0 {
		next = &page.Next
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": entries, "next": next})
}

// writeAssistantError answers the errors of auth.Assistants: validation
// errors are 400 with the field they are about, a revoked connection whose
// accounts or permission would change is a 409, and anything else a 500.
func writeAssistantError(w http.ResponseWriter, r *http.Request, err error) {
	field := func(code, field, message string) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": code, "message": message, "field": field})
	}
	switch {
	case errors.Is(err, auth.ErrAssistantNotFound):
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found", "message": "Not found"})
	case errors.Is(err, auth.ErrInvalidAssistantName):
		field("invalid_name", "name", "name must be 1 to 80 characters")
	case errors.Is(err, auth.ErrInvalidAssistantPermission):
		field("invalid_permission", "permission", "permission must be read or draft")
	case errors.Is(err, auth.ErrInvalidAssistantAccounts):
		field("invalid_accounts", "accountIds", "accountIds must be at least one of your accounts")
	case errors.Is(err, auth.ErrAssistantRevoked):
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":   "revoked",
			"message": "A revoked connection's accounts and permission can't change",
		})
	default:
		writeInternalError(w, r, err)
	}
}
