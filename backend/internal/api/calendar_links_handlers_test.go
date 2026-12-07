package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/calendar"
	"github.com/eigenpost/webmail/backend/internal/calendar/caldavtest"
)

// fakeLinks keeps links in memory, as the Postgres store does: per user, unique by server
// and user name, at most calendar.MaxLinks each.
type fakeLinks struct {
	mu        sync.Mutex
	next      int
	links     map[string]calendar.Link
	owners    map[string]string
	passwords map[string]string
}

func newFakeLinks() *fakeLinks {
	return &fakeLinks{links: map[string]calendar.Link{}, owners: map[string]string{}, passwords: map[string]string{}}
}

func (f *fakeLinks) Links(_ context.Context, userID string) ([]calendar.Link, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []calendar.Link
	for i := 1; i <= f.next; i++ {
		id := fmt.Sprintf("00000000-0000-4000-8000-%012d", i)
		if l, ok := f.links[id]; ok && f.owners[id] == userID {
			out = append(out, l)
		}
	}
	return out, nil
}

func (f *fakeLinks) Link(_ context.Context, userID, id string) (calendar.Link, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	l, ok := f.links[id]
	if !ok || f.owners[id] != userID {
		return calendar.Link{}, "", calendar.ErrNotFound
	}
	return l, f.passwords[id], nil
}

func (f *fakeLinks) AddLink(_ context.Context, userID string, l calendar.Link, password string) (calendar.Link, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for id, other := range f.links {
		if f.owners[id] != userID {
			continue
		}
		n++
		if other.URL == l.URL && other.Username == l.Username {
			return calendar.Link{}, calendar.ErrLinkExists
		}
	}
	if n >= calendar.MaxLinks {
		return calendar.Link{}, calendar.ErrTooManyLinks
	}
	f.next++
	l.ID = fmt.Sprintf("00000000-0000-4000-8000-%012d", f.next)
	l.Status = calendar.LinkOK
	f.links[l.ID], f.owners[l.ID], f.passwords[l.ID] = l, userID, password
	return l, nil
}

func (f *fakeLinks) SetLinkPassword(_ context.Context, userID, id, password string) (calendar.Link, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	l, ok := f.links[id]
	if !ok || f.owners[id] != userID {
		return calendar.Link{}, calendar.ErrNotFound
	}
	l.Status = calendar.LinkOK
	f.links[id], f.passwords[id] = l, password
	return l, nil
}

func (f *fakeLinks) SetLinkStatus(_ context.Context, userID, id, status string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	l, ok := f.links[id]
	if !ok || f.owners[id] != userID {
		return calendar.ErrNotFound
	}
	l.Status = status
	f.links[id] = l
	return nil
}

func (f *fakeLinks) DeleteLink(_ context.Context, userID, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.links[id]; !ok || f.owners[id] != userID {
		return calendar.ErrNotFound
	}
	delete(f.links, id)
	return nil
}

// linkServer serves the link routes over a fake CalDAV server, the http test host allowed.
func linkServer(t *testing.T) (*caldavtest.Server, *fakeLinks, http.Handler) {
	t.Helper()
	srv := caldavtest.New(t)
	store := newFakeLinks()
	h := NewCalendarLinkHandlers(CalendarLinks{Store: store, Service: calendar.NewService(nil), AllowHTTP: func(host string) bool { return host == "127.0.0.1" }})
	return srv, store, h
}

// linkCall makes a request as userID.
func linkCall(t *testing.T, h http.Handler, userID, method, target string, body any) (int, map[string]any) {
	t.Helper()
	var b []byte
	if body != nil {
		var err error
		if b, err = json.Marshal(body); err != nil {
			t.Fatal(err)
		}
	}
	req := httptest.NewRequest(method, target, bytes.NewReader(b))
	req = req.WithContext(withUserContext(req.Context(), auth.User{ID: userID}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	out := map[string]any{}
	if rec.Body.Len() > 0 {
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("%s %s: body %q: %v", method, target, rec.Body.String(), err)
		}
	}
	return rec.Code, out
}

func TestCalendarLinkLifecycle(t *testing.T) {
	t.Parallel()
	srv, store, h := linkServer(t)
	body := map[string]any{"address": caldavtest.User, "password": caldavtest.Password, "url": srv.Endpoint()}

	code, link := linkCall(t, h, "u1", http.MethodPost, "/api/v1/calendar-links", body)
	if code != http.StatusCreated || link["status"] != "ok" || link["username"] != caldavtest.User || link["url"] != srv.Endpoint() {
		t.Fatalf("POST: %d %v", code, link)
	}
	id := link["id"].(string)
	if code, out := linkCall(t, h, "u1", http.MethodPost, "/api/v1/calendar-links", body); code != http.StatusConflict || out["error"] != "link_exists" {
		t.Errorf("second POST: %d %v", code, out)
	}

	code, out := linkCall(t, h, "u1", http.MethodGet, "/api/v1/calendar-links", nil)
	if code != http.StatusOK || len(out["links"].([]any)) != 1 {
		t.Fatalf("GET: %d %v", code, out)
	}

	// The link's calendars answer like an account's, without phone setup.
	code, out = linkCall(t, h, "u1", http.MethodGet, "/api/v1/calendar-links/"+id+"/calendars", nil)
	if code != http.StatusOK || out["available"] != true || out["phoneSetup"] != false {
		t.Fatalf("calendars: %d %v", code, out)
	}
	cal := out["calendars"].([]any)[0].(map[string]any)
	// A link has no mail to invite from: guests in the body are left out, and no one is mailed.
	event := map[string]any{"calendarId": cal["id"], "title": "Team sync", "start": "2026-05-11T09:00:00Z", "end": "2026-05-11T09:30:00Z",
		"attendees": []any{map[string]any{"address": "bob@example.org", "name": "Bob"}}}
	if code, out := linkCall(t, h, "u1", http.MethodPost, "/api/v1/calendar-links/"+id+"/calendar/events", event); code != http.StatusCreated || out["title"] != "Team sync" || len(out["attendees"].([]any)) != 0 {
		t.Fatalf("create event: %d %v", code, out)
	}

	// Another user sees none of it.
	if code, out := linkCall(t, h, "u2", http.MethodGet, "/api/v1/calendar-links/"+id+"/calendars", nil); code != http.StatusNotFound {
		t.Errorf("another user's calendars: %d %v", code, out)
	}
	if code, _ := linkCall(t, h, "u2", http.MethodDelete, "/api/v1/calendar-links/"+id, nil); code != http.StatusNotFound {
		t.Errorf("another user's delete: %d", code)
	}

	// A password the server stops taking marks the link, and it isn't sent again.
	store.passwords[id] = "changed"
	if code, out := linkCall(t, h, "u1", http.MethodGet, "/api/v1/calendar-links/"+id+"/calendars", nil); code != http.StatusConflict || out["error"] != "link_needs_password" {
		t.Fatalf("refused: %d %v", code, out)
	}
	if store.links[id].Status != calendar.LinkNeedsPassword {
		t.Errorf("status = %q", store.links[id].Status)
	}
	before := srv.Requests()
	if code, out := linkCall(t, h, "u1", http.MethodGet, "/api/v1/calendar-links/"+id+"/calendar/events?from=2026-05-01T00:00:00Z&to=2026-05-31T00:00:00Z", nil); code != http.StatusConflict || out["error"] != "link_needs_password" {
		t.Errorf("after refusal: %d %v", code, out)
	}
	if srv.Requests() != before {
		t.Error("the refused password was sent again")
	}
	if code, out := linkCall(t, h, "u1", http.MethodPatch, "/api/v1/calendar-links/"+id, map[string]any{"password": "still-wrong"}); code != http.StatusUnprocessableEntity || out["error"] != "sign_in_failed" {
		t.Errorf("PATCH wrong: %d %v", code, out)
	}
	if code, out := linkCall(t, h, "u1", http.MethodPatch, "/api/v1/calendar-links/"+id, map[string]any{"password": caldavtest.Password}); code != http.StatusOK || out["status"] != "ok" {
		t.Fatalf("PATCH: %d %v", code, out)
	}
	if code, out := linkCall(t, h, "u1", http.MethodGet, "/api/v1/calendar-links/"+id+"/calendars", nil); code != http.StatusOK {
		t.Errorf("calendars after the new password: %d %v", code, out)
	}

	if code, _ := linkCall(t, h, "u1", http.MethodDelete, "/api/v1/calendar-links/"+id, nil); code != http.StatusNoContent {
		t.Errorf("DELETE: %d", code)
	}
	if code, _ := linkCall(t, h, "u1", http.MethodGet, "/api/v1/calendar-links/"+id+"/calendars", nil); code != http.StatusNotFound {
		t.Errorf("calendars after DELETE: %d", code)
	}
}

func TestCalendarLinkRefused(t *testing.T) {
	t.Parallel()
	srv, store, h := linkServer(t)
	for _, tc := range []struct {
		body  map[string]any
		code  int
		error string
		field string
	}{
		{map[string]any{"address": "not an address", "password": "pw"}, 400, "invalid_request", "address"},
		{map[string]any{"address": "alice@example.org", "password": ""}, 400, "invalid_request", "password"},
		{map[string]any{"address": "alice@example.org", "password": "pw", "url": "http://cal.example.org/dav/"}, 400, "invalid_request", "url"},
		{map[string]any{"address": "alice@example.org", "password": "pw", "url": "ftp://cal.example.org/"}, 400, "invalid_request", "url"},
		{map[string]any{"address": caldavtest.User, "password": "wrong", "url": srv.Endpoint()}, 422, "sign_in_failed", ""},
	} {
		code, out := linkCall(t, h, "u1", http.MethodPost, "/api/v1/calendar-links", tc.body)
		if code != tc.code || out["error"] != tc.error || tc.field != "" && out["field"] != tc.field {
			t.Errorf("%v: %d %v", tc.body, code, out)
		}
	}
	for i := 0; i < calendar.MaxLinks; i++ {
		if _, err := store.AddLink(context.Background(), "u1", calendar.Link{Address: "alice@example.org", URL: fmt.Sprintf("https://cal%d.example.org/", i), Username: "alice"}, "pw"); err != nil {
			t.Fatal(err)
		}
	}
	before := srv.Requests()
	code, out := linkCall(t, h, "u1", http.MethodPost, "/api/v1/calendar-links", map[string]any{"address": caldavtest.User, "password": caldavtest.Password, "url": srv.Endpoint()})
	if code != http.StatusConflict || out["error"] != "too_many_links" {
		t.Errorf("eleventh: %d %v", code, out)
	}
	if srv.Requests() != before {
		t.Error("the server was asked for an eleventh link")
	}
}
