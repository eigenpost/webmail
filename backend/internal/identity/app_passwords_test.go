package identity

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAppPasswordsListCreateRemove(t *testing.T) {
	f, srv := newFakeService(t)
	c := f.client(t, srv)
	g, err := c.PasswordGrant(context.Background(), PasswordRequest{Username: "alice@example.org", Password: "correct horse"})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	list, err := c.ListAppPasswords(ctx, g.AccessToken)
	if err != nil || len(list) != 0 {
		t.Fatalf("ListAppPasswords = %v, %v; want none", list, err)
	}
	p, value, err := c.CreateAppPassword(ctx, g.AccessToken, "Phone", ScopeCalendar)
	if err != nil {
		t.Fatalf("CreateAppPassword: %v", err)
	}
	if !strings.HasPrefix(value, AppPasswordPrefix) || p.ID <= 0 || p.Name != "Phone" || p.Scope != ScopeCalendar || p.Created.IsZero() || !p.LastUsed.IsZero() {
		t.Fatalf("created %+v", p)
	}
	if _, _, err := c.CreateAppPassword(ctx, g.AccessToken, "Phone", ScopeMail); !errors.Is(err, ErrExists) {
		t.Errorf("same name: err = %v, want ErrExists", err)
	}
	if _, _, err := c.CreateAppPassword(ctx, g.AccessToken, "Laptop", "everything"); !errors.Is(err, ErrInvalidRequest) {
		t.Errorf("bad scope: err = %v, want ErrInvalidRequest", err)
	}
	list, err = c.ListAppPasswords(ctx, g.AccessToken)
	if err != nil || len(list) != 1 || list[0].ID != p.ID {
		t.Fatalf("after create = %+v, %v", list, err)
	}
	if err := c.RemoveAppPassword(ctx, g.AccessToken, p.ID+100); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown id: err = %v, want ErrNotFound", err)
	}
	if err := c.RemoveAppPassword(ctx, g.AccessToken, p.ID); err != nil {
		t.Fatalf("RemoveAppPassword: %v", err)
	}
	if list, _ := c.ListAppPasswords(ctx, g.AccessToken); len(list) != 0 {
		t.Errorf("after remove = %+v", list)
	}
}

func TestAppPasswordsRefusals(t *testing.T) {
	f, srv := newFakeService(t)
	c := f.client(t, srv)
	ctx := context.Background()

	if _, err := c.ListAppPasswords(ctx, "jwt.unknown"); !errors.Is(err, ErrInvalidToken) {
		t.Errorf("unknown token: err = %v, want ErrInvalidToken", err)
	}
	if _, err := c.ListAppPasswords(ctx, ""); !errors.Is(err, ErrInvalidToken) {
		t.Errorf("no token: err = %v, want ErrInvalidToken", err)
	}
	wrong, err := NewClient(srv.URL+"/identity/", testClientID, "epcs_wrong", WithHTTPClient(srv.Client()))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := wrong.ListAppPasswords(ctx, "jwt.unknown"); !errors.Is(err, ErrInvalidClient) || errors.Is(err, ErrInvalidToken) {
		t.Errorf("wrong client secret: err = %v, want ErrInvalidClient", err)
	}
}

func TestAppPasswordsUnexpectedAnswers(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
	}{
		{"server error", http.StatusInternalServerError, `{"error":"server_error"}`},
		{"not json", http.StatusOK, `<html>`},
		{"no value", http.StatusCreated, `{"id":1,"name":"Phone","scope":"mail","created":"2026-12-01T10:00:00Z","lastUsed":null,"lastAddress":""}`},
		{"not an app password", http.StatusCreated, `{"id":1,"name":"Phone","scope":"mail","created":"2026-12-01T10:00:00Z","password":"hunter2"}`},
		{"no id", http.StatusCreated, `{"name":"Phone","scope":"mail","created":"2026-12-01T10:00:00Z","password":"epap_x"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				if _, err := w.Write([]byte(tc.body)); err != nil {
					t.Errorf("writing: %v", err)
				}
			}))
			t.Cleanup(srv.Close)
			c, err := NewClient(srv.URL+"/identity/", testClientID, testSecret, WithHTTPClient(srv.Client()))
			if err != nil {
				t.Fatal(err)
			}
			_, _, err = c.CreateAppPassword(context.Background(), "jwt.x", "Phone", ScopeMail)
			if !errors.Is(err, ErrUnavailable) {
				t.Fatalf("err = %v, want ErrUnavailable", err)
			}
			if strings.Contains(err.Error(), "hunter2") || strings.Contains(err.Error(), "jwt.x") {
				t.Errorf("err holds a secret: %v", err)
			}
		})
	}
}

func TestAppPasswordsIDAsString(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, err := w.Write([]byte(`[{"id":"7","name":"Phone","scope":"both","created":"2026-12-01T10:00:00Z","lastUsed":"2026-12-02T10:00:00Z","lastAddress":"192.0.2.7"}]`))
		if err != nil {
			t.Errorf("writing: %v", err)
		}
	}))
	t.Cleanup(srv.Close)
	c, err := NewClient(srv.URL+"/identity/", testClientID, testSecret, WithHTTPClient(srv.Client()))
	if err != nil {
		t.Fatal(err)
	}
	list, err := c.ListAppPasswords(context.Background(), "jwt.x")
	if err != nil || len(list) != 1 || list[0].ID != 7 || list[0].LastUsed.IsZero() || list[0].LastAddress != "192.0.2.7" {
		t.Fatalf("list = %+v, %v", list, err)
	}
}

func TestTokensRetryARefusedAccessTokenOnce(t *testing.T) {
	f, srv := newFakeService(t)
	c := f.client(t, srv)
	store := &memoryStore{held: signedIn(t, f, c)}
	var logs bytes.Buffer
	tokens := NewTokens(c, store, WithLogger(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))))
	ctx := context.Background()

	if _, err := tokens.ListAppPasswords(ctx, "u1", "a1"); err != nil {
		t.Fatalf("first list: %v", err)
	}
	refreshes := f.refreshCount()

	// The service no longer takes the cached token, though it hasn't lapsed
	// here: it is renewed and the call made again, once.
	f.refuseAccess()
	p, value, err := tokens.CreateAppPassword(ctx, "u1", "a1", "Phone", ScopeMail)
	if err != nil {
		t.Fatalf("create after a refused token: %v", err)
	}
	if got := f.refreshCount(); got != refreshes+1 {
		t.Errorf("refreshes = %d, want %d", got, refreshes+1)
	}
	f.mu.Lock()
	used := append([]string(nil), f.usedAccess...)
	made := len(f.appPasswords["alice@example.org"])
	f.mu.Unlock()
	if len(used) != 3 || used[1] == used[2] || made != 1 {
		t.Errorf("calls with tokens %d (want 3, the last two different), made %d (want 1)", len(used), made)
	}
	if err := tokens.RemoveAppPassword(ctx, "u1", "a1", p.ID); err != nil {
		t.Errorf("remove: %v", err)
	}
	if strings.Contains(logs.String(), value) {
		t.Error("the app password reached the log")
	}
}

func TestTokensARenewedTokenRefusedTooNeedsSignIn(t *testing.T) {
	f, srv := newFakeService(t)
	c := f.client(t, srv)
	store := &memoryStore{held: signedIn(t, f, c)}
	tokens := NewTokens(c, store)
	f.refuseAllAccess()

	_, err := tokens.ListAppPasswords(context.Background(), "u1", "a1")
	if !errors.Is(err, ErrInvalidGrant) {
		t.Fatalf("err = %v, want ErrInvalidGrant", err)
	}
	f.mu.Lock()
	calls := len(f.usedAccess)
	f.mu.Unlock()
	if calls != 2 {
		t.Errorf("calls = %d, want 2: one retry only", calls)
	}
}

func TestTokensAnEndedSessionNeedsSignIn(t *testing.T) {
	f, srv := newFakeService(t)
	c := f.client(t, srv)
	held := signedIn(t, f, c)
	store := &memoryStore{held: held}
	tokens := NewTokens(c, store)
	ctx := context.Background()
	if _, err := tokens.ListAppPasswords(ctx, "u1", "a1"); err != nil {
		t.Fatal(err)
	}
	// A password change at the server ends the session: the cached token
	// is refused and the refresh token too.
	f.mu.Lock()
	f.sessions[held.SessionID].ended = true
	f.mu.Unlock()
	if _, _, err := tokens.CreateAppPassword(ctx, "u1", "a1", "Phone", ScopeMail); !errors.Is(err, ErrInvalidGrant) {
		t.Fatalf("err = %v, want ErrInvalidGrant", err)
	}
}

func TestAppPasswordProfile(t *testing.T) {
	f, srv := newFakeService(t)
	c := f.client(t, srv)
	store := &memoryStore{held: signedIn(t, f, c)}
	tokens := NewTokens(c, store)
	ctx := context.Background()

	p, profile, signed, err := tokens.CreateAppPasswordProfile(ctx, "u1", "a1", "iPhone", ScopeBoth, "Alice Example", "")
	if err != nil {
		t.Fatalf("CreateAppPasswordProfile: %v", err)
	}
	if p.ID <= 0 || p.Name != "iPhone" || p.Scope != ScopeBoth || p.Created.IsZero() || !p.LastUsed.IsZero() || !signed {
		t.Fatalf("made %+v, signed %v", p, signed)
	}
	if !bytes.Contains(profile, []byte("alice@example.org Alice Example "+AppPasswordPrefix)) {
		t.Errorf("profile = %q", profile)
	}
	// It is an app password like any other: listed, and its name taken.
	if list, err := tokens.ListAppPasswords(ctx, "u1", "a1"); err != nil || len(list) != 1 || list[0].ID != p.ID {
		t.Errorf("list = %+v, %v", list, err)
	}
	if _, _, _, err := tokens.CreateAppPasswordProfile(ctx, "u1", "a1", "iPhone", ScopeMail, "", ""); !errors.Is(err, ErrExists) {
		t.Errorf("same name: err = %v, want ErrExists", err)
	}
	if _, _, _, err := tokens.CreateAppPasswordProfile(ctx, "u1", "a1", "Mac", "everything", "", ""); !errors.Is(err, ErrInvalidRequest) {
		t.Errorf("bad scope: err = %v, want ErrInvalidRequest", err)
	}
}

func TestAppPasswordProfileAnswers(t *testing.T) {
	for _, tc := range []struct {
		name     string
		status   int
		body     string
		wantErr  error
		wantSign bool
	}{
		{"signed", http.StatusCreated, `{"id":3,"name":"Mac","scope":"mail","created":"2026-12-10T10:00:00Z","lastUsed":null,"lastAddress":"","profile":"PHBsaXN0Lz4=","signed":true}`, nil, true},
		{"unsigned", http.StatusCreated, `{"id":3,"name":"Mac","scope":"mail","created":"2026-12-10T10:00:00Z","lastUsed":null,"lastAddress":"","profile":"PHBsaXN0Lz4=","signed":false}`, nil, false},
		{"no profile", http.StatusCreated, `{"id":3,"name":"Mac","scope":"mail","created":"2026-12-10T10:00:00Z","lastUsed":null,"lastAddress":""}`, ErrUnavailable, false},
		{"not base64", http.StatusCreated, `{"id":3,"name":"Mac","scope":"mail","created":"2026-12-10T10:00:00Z","profile":"%%%"}`, ErrUnavailable, false},
		{"no id", http.StatusCreated, `{"name":"Mac","scope":"mail","created":"2026-12-10T10:00:00Z","profile":"PHBsaXN0Lz4="}`, ErrUnavailable, false},
		{"needs a factor", http.StatusForbidden, `{"error":"factor_required"}`, ErrFactorNeeded, false},
		{"server error", http.StatusInternalServerError, `{"error":"server_error"}`, ErrUnavailable, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var form string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if err := r.ParseForm(); err != nil {
					t.Errorf("form: %v", err)
				}
				form = r.URL.Path + " " + r.PostForm.Get("name") + " " + r.PostForm.Get("scope") + " " + r.PostForm.Get("fullName")
				w.WriteHeader(tc.status)
				if _, err := w.Write([]byte(tc.body)); err != nil {
					t.Errorf("writing: %v", err)
				}
			}))
			t.Cleanup(srv.Close)
			c, err := NewClient(srv.URL+"/identity/", testClientID, testSecret, WithHTTPClient(srv.Client()))
			if err != nil {
				t.Fatal(err)
			}
			p, profile, signed, err := c.CreateAppPasswordProfile(context.Background(), "jwt.x", "Mac", ScopeMail, "Bob", "")
			if form != "/identity/app-passwords/profile Mac mail Bob" {
				t.Errorf("request = %q", form)
			}
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("err = %v, want %v", err, tc.wantErr)
				}
				if strings.Contains(err.Error(), "jwt.x") {
					t.Errorf("err holds the token: %v", err)
				}
				return
			}
			if err != nil || p.ID != 3 || string(profile) != "<plist/>" || signed != tc.wantSign {
				t.Fatalf("= %+v, %q, %v, %v", p, profile, signed, err)
			}
		})
	}
}
