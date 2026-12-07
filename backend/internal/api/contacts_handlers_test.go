package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/contacts"
)

// fakeBook is an address book in memory.
type fakeBook struct{ list []contacts.Contact }

func (b *fakeBook) List(context.Context) ([]contacts.Contact, error) {
	out := append([]contacts.Contact(nil), b.list...)
	contacts.Sort(out)
	return out, nil
}

func (b *fakeBook) Save(_ context.Context, c contacts.Contact) (contacts.Contact, error) {
	saved, _ := contacts.FromCard(c.Card())
	if saved.ID == "" {
		saved.ID = "id-" + saved.Addresses[0]
		saved, _ = contacts.FromCard(saved.Card())
	}
	for i := range b.list {
		if b.list[i].ID == saved.ID {
			b.list[i] = saved
			return saved, nil
		}
	}
	b.list = append(b.list, saved)
	return saved, nil
}

func (b *fakeBook) Delete(_ context.Context, id string) error {
	for i := range b.list {
		if b.list[i].ID == id {
			b.list = append(b.list[:i], b.list[i+1:]...)
			return nil
		}
	}
	return nil
}

func contactsServer(book contacts.Book, err error) http.Handler {
	h := NewContactsHandlers(func(context.Context, auth.User) (contacts.Book, string, error) {
		return book, ContactsInEigenpost, err
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.ServeHTTP(w, r.WithContext(withUserContext(r.Context(), auth.User{ID: "u1"})))
	})
}

func call(h http.Handler, method, target, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, target, strings.NewReader(body))
	if strings.HasPrefix(body, "{") {
		r.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestContactsAddFindEditDelete(t *testing.T) {
	t.Parallel()
	book := &fakeBook{}
	h := contactsServer(book, nil)

	w := call(h, "POST", "/api/v1/contacts", `{"name":"Alice Doe","addresses":["Alice@Example.org"],"note":"fair"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("add: %d %s", w.Code, w.Body)
	}
	var added contacts.Contact
	_ = json.Unmarshal(w.Body.Bytes(), &added)
	if added.Addresses[0] != "alice@example.org" {
		t.Errorf("address not normalised: %v", added.Addresses)
	}

	if w := call(h, "POST", "/api/v1/contacts", `{"name":"Again","addresses":["alice@example.org"]}`); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), added.ID) {
		t.Errorf("duplicate: %d %s", w.Code, w.Body)
	}
	if w := call(h, "POST", "/api/v1/contacts", `{"name":"Nobody","addresses":[]}`); w.Code != http.StatusBadRequest {
		t.Errorf("no address: %d", w.Code)
	}

	call(h, "POST", "/api/v1/contacts", `{"name":"Bob","addresses":["bob@example.net"]}`)
	w = call(h, "GET", "/api/v1/contacts?q=ali", "")
	if !strings.Contains(w.Body.String(), "Alice Doe") || strings.Contains(w.Body.String(), "Bob") {
		t.Errorf("search: %s", w.Body)
	}

	if w := call(h, "PUT", "/api/v1/contacts/"+added.ID, `{"name":"Alice D.","addresses":["alice@example.org"]}`); w.Code != http.StatusOK {
		t.Errorf("edit: %d %s", w.Code, w.Body)
	}
	if w := call(h, "PUT", "/api/v1/contacts/missing", `{"name":"X","addresses":["x@example.org"]}`); w.Code != http.StatusNotFound {
		t.Errorf("edit missing: %d", w.Code)
	}
	if w := call(h, "DELETE", "/api/v1/contacts/"+added.ID, ""); w.Code != http.StatusNoContent {
		t.Errorf("delete: %d", w.Code)
	}
	if len(book.list) != 1 {
		t.Errorf("after delete: %d contacts", len(book.list))
	}
}

func TestContactsImportExport(t *testing.T) {
	t.Parallel()
	book := &fakeBook{}
	h := contactsServer(book, nil)
	call(h, "POST", "/api/v1/contacts", `{"name":"Bob","addresses":["bob@example.net"]}`)

	file := "BEGIN:VCARD\r\nVERSION:3.0\r\nFN:Alice\r\nEMAIL:alice@example.org\r\nTEL:+1 555 0100\r\nEND:VCARD\r\n" +
		"BEGIN:VCARD\r\nVERSION:3.0\r\nFN:Bob again\r\nEMAIL:bob@example.net\r\nEND:VCARD\r\n" +
		"BEGIN:VCARD\r\nVERSION:3.0\r\nFN:No address\r\nEND:VCARD\r\n"
	w := call(h, "POST", "/api/v1/contacts/import", file)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"added":1`) || !strings.Contains(w.Body.String(), `"skipped":2`) {
		t.Fatalf("import: %d %s", w.Code, w.Body)
	}

	w = call(h, "GET", "/api/v1/contacts/export", "")
	if w.Header().Get("Content-Type") != contactsVCardCT || !strings.Contains(w.Body.String(), "TEL:+1 555 0100") {
		t.Errorf("export lost fields or type: %q %s", w.Header().Get("Content-Type"), w.Body)
	}
	if w := call(h, "POST", "/api/v1/contacts/import", "not a card"); w.Code != http.StatusBadRequest {
		t.Errorf("bad file: %d", w.Code)
	}
}

func TestContactsUnavailable(t *testing.T) {
	t.Parallel()
	h := contactsServer(nil, contacts.ErrUnavailable)
	if w := call(h, "GET", "/api/v1/contacts", ""); w.Code != http.StatusBadGateway {
		t.Errorf("list: %d", w.Code)
	}
	w := call(h, "GET", "/api/v1/contacts/source", "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"available":false`) {
		t.Errorf("source: %d %s", w.Code, w.Body)
	}
}
