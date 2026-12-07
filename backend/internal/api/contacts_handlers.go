package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/contacts"
)

// Where a person's contacts are kept, as the source route reports it.
const (
	ContactsOnServer = "server"
	// A stored name kept from before the rename: the API and the address book it names still say imapio.
	ContactsInEigenpost = "imapio"
)

const (
	maxContactName  = 200
	maxContactNote  = 2000
	maxContacts     = 10_000
	maxImportCards  = 5_000
	maxImportBytes  = 5 << 20
	contactsVCardCT = "text/vcard; charset=utf-8"
)

// ContactsSource opens a person's address book and says where it is kept. An address book that
// can't be reached returns contacts.ErrUnavailable with the kind still set.
type ContactsSource func(ctx context.Context, user auth.User) (book contacts.Book, kind string, err error)

// NewContactsHandlers serves the signed-in person's address book. Mount it behind
// RequireAccessToken: the person always comes from the request context.
func NewContactsHandlers(source ContactsSource) http.Handler {
	h := contactsHandlers{source: source}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/contacts/source", h.sourceInfo)
	mux.HandleFunc("GET /api/v1/contacts", h.list)
	mux.HandleFunc("POST /api/v1/contacts", h.add)
	mux.HandleFunc("PUT /api/v1/contacts/{id}", h.edit)
	mux.HandleFunc("DELETE /api/v1/contacts/{id}", h.remove)
	mux.HandleFunc("POST /api/v1/contacts/import", h.importCards)
	mux.HandleFunc("GET /api/v1/contacts/export", h.export)
	return mux
}

type contactsHandlers struct {
	source ContactsSource
}

type contactBody struct {
	Name      string   `json:"name"`
	Addresses []string `json:"addresses"`
	Note      string   `json:"note"`
}

// open returns the person's address book, having answered the request itself when it can't.
func (h contactsHandlers) open(w http.ResponseWriter, r *http.Request) (contacts.Book, bool) {
	user, ok := UserFromContext(r.Context())
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthenticated"})
		return nil, false
	}
	book, _, err := h.source(r.Context(), user)
	if err != nil {
		writeContactsError(w, r, err)
		return nil, false
	}
	return book, true
}

func writeContactsError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, contacts.ErrUnavailable) {
		slog.Default().WarnContext(r.Context(), "api: contacts unavailable", "error", err)
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": "contacts_unavailable", "message": "The address book can't be reached."})
		return
	}
	slog.Default().ErrorContext(r.Context(), "api: contacts", "error", err)
	writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "internal_error"})
}

func (h contactsHandlers) sourceInfo(w http.ResponseWriter, r *http.Request) {
	user, ok := UserFromContext(r.Context())
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthenticated"})
		return
	}
	_, kind, err := h.source(r.Context(), user)
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, map[string]any{"kind": kind, "available": true})
	case errors.Is(err, contacts.ErrUnavailable):
		writeJSON(w, http.StatusOK, map[string]any{"kind": kind, "available": false, "reason": "server_unreachable"})
	default:
		writeContactsError(w, r, err)
	}
}

func (h contactsHandlers) list(w http.ResponseWriter, r *http.Request) {
	book, ok := h.open(w, r)
	if !ok {
		return
	}
	all, err := book.List(r.Context())
	if err != nil {
		writeContactsError(w, r, err)
		return
	}
	q := r.URL.Query().Get("q")
	out := make([]contacts.Contact, 0, len(all))
	for _, c := range all {
		if contacts.Matches(c, q) {
			out = append(out, c)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"contacts": out})
}

// validContact checks and tidies a body: addresses normalised and without repeats.
func validContact(w http.ResponseWriter, body contactBody) (contactBody, bool) {
	body.Name = strings.TrimSpace(body.Name)
	body.Note = strings.TrimSpace(body.Note)
	if utf8.RuneCountInString(body.Name) > maxContactName || utf8.RuneCountInString(body.Note) > maxContactNote {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_request", "message": "The name or note is too long."})
		return body, false
	}
	seen := map[string]bool{}
	var addresses []string
	for _, raw := range body.Addresses {
		address, err := config.NormalizeAddress(raw)
		if err != nil || !strings.Contains(address, "@") {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_request", "message": "Not an email address: " + strings.TrimSpace(raw)})
			return body, false
		}
		if !seen[address] {
			seen[address] = true
			addresses = append(addresses, address)
		}
	}
	if len(addresses) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_request", "message": "Add an email address."})
		return body, false
	}
	body.Addresses = addresses
	return body, true
}

// owner returns the contact other than skipID that already has one of addresses.
func owner(all []contacts.Contact, addresses []string, skipID string) (contacts.Contact, bool) {
	wanted := map[string]bool{}
	for _, a := range addresses {
		wanted[a] = true
	}
	for _, c := range all {
		if c.ID == skipID {
			continue
		}
		for _, a := range c.Addresses {
			if wanted[a] {
				return c, true
			}
		}
	}
	return contacts.Contact{}, false
}

func (h contactsHandlers) add(w http.ResponseWriter, r *http.Request) {
	var body contactBody
	if !decodeJSON(w, r, &body, invalidRequestBody) {
		return
	}
	body, ok := validContact(w, body)
	if !ok {
		return
	}
	book, ok := h.open(w, r)
	if !ok {
		return
	}
	all, err := book.List(r.Context())
	if err != nil {
		writeContactsError(w, r, err)
		return
	}
	if existing, found := owner(all, body.Addresses, ""); found {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "contact_exists", "id": existing.ID})
		return
	}
	if len(all) >= maxContacts {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "too_many_contacts"})
		return
	}
	saved, err := book.Save(r.Context(), contacts.New(body.Name, body.Addresses, body.Note))
	if err != nil {
		writeContactsError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, saved)
}

func (h contactsHandlers) edit(w http.ResponseWriter, r *http.Request) {
	var body contactBody
	if !decodeJSON(w, r, &body, invalidRequestBody) {
		return
	}
	body, ok := validContact(w, body)
	if !ok {
		return
	}
	book, ok := h.open(w, r)
	if !ok {
		return
	}
	all, err := book.List(r.Context())
	if err != nil {
		writeContactsError(w, r, err)
		return
	}
	id := r.PathValue("id")
	var current *contacts.Contact
	for i := range all {
		if all[i].ID == id {
			current = &all[i]
		}
	}
	if current == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found"})
		return
	}
	if existing, found := owner(all, body.Addresses, id); found {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "contact_exists", "id": existing.ID})
		return
	}
	saved, err := book.Save(r.Context(), current.WithEdits(body.Name, body.Addresses, body.Note))
	if err != nil {
		writeContactsError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

func (h contactsHandlers) remove(w http.ResponseWriter, r *http.Request) {
	book, ok := h.open(w, r)
	if !ok {
		return
	}
	if err := book.Delete(r.Context(), r.PathValue("id")); err != nil {
		writeContactsError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h contactsHandlers) importCards(w http.ResponseWriter, r *http.Request) {
	book, ok := h.open(w, r)
	if !ok {
		return
	}
	cards, err := contacts.ReadCards(http.MaxBytesReader(w, r.Body, maxImportBytes), maxImportCards)
	var tooLarge *http.MaxBytesError
	switch {
	case errors.Is(err, contacts.ErrTooMany) || errors.As(err, &tooLarge):
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"error": "too_large", "message": "Import at most 5,000 contacts or 5 MB at a time."})
		return
	case err != nil || len(cards) == 0:
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_request", "message": "That file isn't a vCard file."})
		return
	}
	all, err := book.List(r.Context())
	if err != nil {
		writeContactsError(w, r, err)
		return
	}
	saved := map[string]bool{}
	ids := map[string]bool{}
	for _, c := range all {
		ids[c.ID] = true
		for _, a := range c.Addresses {
			saved[a] = true
		}
	}
	added, skipped := 0, 0
	for _, card := range cards {
		c, ok := contacts.FromCard(card)
		fresh := false
		for _, a := range c.Addresses {
			fresh = fresh || !saved[a]
		}
		if !ok || !fresh || len(all)+added >= maxContacts {
			skipped++
			continue
		}
		if ids[c.ID] {
			c = contacts.New(c.Name, c.Addresses, c.Note)
		}
		if _, err := book.Save(r.Context(), c); err != nil {
			writeContactsError(w, r, err)
			return
		}
		added++
		ids[c.ID] = true
		for _, a := range c.Addresses {
			saved[a] = true
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"added": added, "skipped": skipped})
}

func (h contactsHandlers) export(w http.ResponseWriter, r *http.Request) {
	book, ok := h.open(w, r)
	if !ok {
		return
	}
	all, err := book.List(r.Context())
	if err != nil {
		writeContactsError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", contactsVCardCT)
	w.Header().Set("Content-Disposition", `attachment; filename="contacts.vcf"`)
	if err := contacts.WriteCards(w, all); err != nil {
		slog.Default().ErrorContext(r.Context(), "api: contacts export", "error", err)
	}
}
