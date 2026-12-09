package identity

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"
	"time"
)

const (
	testClientID = "eigenpost-webmail"
	testSecret   = "epcs_testsecret"
)

// fakeService is the identity service as its contract describes it, in
// memory: password and refresh grants with rotation and reuse detection,
// revoke, client authentication and the per-visitor limit.
type fakeService struct {
	t *testing.T

	mu        sync.Mutex
	passwords map[string]string // address -> password
	system    map[string]bool
	disabled  map[string]bool
	// limited makes every grant answer 429 with this Retry-After.
	limited int
	// sessions by id; tokens maps every refresh token ever issued to its
	// session, current or replaced.
	sessions map[string]*fakeSession
	tokens   map[string]string
	// seen are the forms of the grants asked for, in order.
	seen     []map[string]string
	refreshs int
	revoked  []string
	// delay holds each grant this long, so concurrent callers overlap.
	delay time.Duration
	// lifetime is expires_in in seconds; 0 means 900.
	lifetime int
	// access maps every access token issued to its session; refused are
	// those the service no longer takes though their session goes on.
	access  map[string]string
	refused map[string]bool
	// refuseEvery refuses every access token, issued or to come.
	refuseEvery bool
	// appPasswords by address, oldest first; usedAccess are the access
	// tokens the app password calls were made with, in order.
	appPasswords    map[string][]fakeAppPassword
	lastAppPassword int64
	usedAccess      []string
}

type fakeAppPassword struct {
	ID       int64     `json:"id"`
	Name     string    `json:"name"`
	Scope    string    `json:"scope"`
	Created  time.Time `json:"created"`
	LastUsed *string   `json:"lastUsed"`
	Address  string    `json:"lastAddress"`
}

type fakeSession struct {
	email   string
	current string
	ended   bool
}

func newFakeService(t *testing.T) (*fakeService, *httptest.Server) {
	t.Helper()
	f := &fakeService{
		t:         t,
		passwords: map[string]string{"alice@example.org": "correct horse"},
		system:    map[string]bool{},
		disabled:  map[string]bool{},
		sessions:  map[string]*fakeSession{},
		tokens:    map[string]string{},
		access:    map[string]string{},
		refused:   map[string]bool{},

		appPasswords: map[string][]fakeAppPassword{},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /identity/token", f.token)
	mux.HandleFunc("POST /identity/revoke", f.revoke)
	mux.HandleFunc("POST /identity/app-passwords/{action}", f.appPassword)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return f, srv
}

func (f *fakeService) client(t *testing.T, srv *httptest.Server) *Client {
	t.Helper()
	c, err := NewClient(srv.URL+"/identity/", testClientID, testSecret, WithHTTPClient(srv.Client()))
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	return c
}

func random(prefix string, n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return prefix + base64.RawURLEncoding.EncodeToString(b)
}

func (f *fakeService) authorized(w http.ResponseWriter, r *http.Request) bool {
	id, secret, ok := r.BasicAuth()
	if ok && id == testClientID && secret == testSecret {
		return true
	}
	w.Header().Set("WWW-Authenticate", `Basic realm="identity"`)
	f.answer(w, http.StatusUnauthorized, map[string]any{"error": "invalid_client"})
	return false
}

func (f *fakeService) answer(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(body); err != nil {
		f.t.Errorf("fake identity: writing an answer: %v", err)
	}
}

func (f *fakeService) token(w http.ResponseWriter, r *http.Request) {
	if !f.authorized(w, r) {
		return
	}
	if err := r.ParseForm(); err != nil {
		f.answer(w, http.StatusBadRequest, map[string]any{"error": "invalid_request"})
		return
	}
	f.mu.Lock()
	delay := f.delay
	form := map[string]string{}
	for k := range r.PostForm {
		form[k] = r.PostForm.Get(k)
	}
	f.seen = append(f.seen, form)
	f.mu.Unlock()
	if delay > 0 {
		time.Sleep(delay)
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	if f.limited > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(f.limited))
		f.answer(w, http.StatusTooManyRequests, map[string]any{"error": "too_many_attempts"})
		return
	}
	refuse := func(reason string) {
		f.answer(w, http.StatusBadRequest, map[string]any{"error": "invalid_grant", "reason": reason})
	}
	var sid string
	switch form["grant_type"] {
	case "password":
		email := form["username"]
		password, ok := f.passwords[email]
		switch {
		case form["password"] == "" || email == "":
			f.answer(w, http.StatusBadRequest, map[string]any{"error": "invalid_request"})
			return
		case f.system[email]:
			refuse("system")
			return
		case !ok || password != form["password"]:
			refuse("credentials")
			return
		case f.disabled[email]:
			refuse("disabled")
			return
		}
		sid = random("", 16)
		f.sessions[sid] = &fakeSession{email: email}
	case "refresh_token":
		f.refreshs++
		var ok bool
		sid, ok = f.tokens[form["refresh_token"]]
		s := f.sessions[sid]
		switch {
		case !ok || s.ended:
			refuse("credentials")
			return
		case s.current != form["refresh_token"]:
			s.ended = true
			refuse("reused")
			return
		}
	default:
		f.answer(w, http.StatusBadRequest, map[string]any{"error": "unsupported_grant_type"})
		return
	}
	s := f.sessions[sid]
	s.current = random("eprt_", 32)
	f.tokens[s.current] = sid
	lifetime := f.lifetime
	if lifetime == 0 {
		lifetime = 900
	}
	access := random("jwt.", 24)
	f.access[access] = sid
	f.answer(w, http.StatusOK, map[string]any{
		"access_token": access, "token_type": "Bearer", "expires_in": lifetime,
		"refresh_token": s.current, "session_id": sid, "account": "alice", "email": s.email,
	})
}

func (f *fakeService) revoke(w http.ResponseWriter, r *http.Request) {
	if !f.authorized(w, r) {
		return
	}
	if err := r.ParseForm(); err != nil {
		f.answer(w, http.StatusBadRequest, map[string]any{"error": "invalid_request"})
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	sid := r.PostForm.Get("session_id")
	f.revoked = append(f.revoked, sid)
	if s := f.sessions[sid]; s != nil {
		s.ended = true
	}
	w.WriteHeader(http.StatusNoContent)
}

func (f *fakeService) refreshCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.refreshs
}

func (f *fakeService) lastForm() map[string]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.seen) == 0 {
		return nil
	}
	return f.seen[len(f.seen)-1]
}

func (f *fakeService) ended(sid string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	s := f.sessions[sid]
	return s != nil && s.ended
}

// appPassword is the person's app password endpoints, the account named by
// the access token sent.
func (f *fakeService) appPassword(w http.ResponseWriter, r *http.Request) {
	if !f.authorized(w, r) {
		return
	}
	if err := r.ParseForm(); err != nil {
		f.answer(w, http.StatusBadRequest, map[string]any{"error": "invalid_request"})
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	token := r.PostForm.Get("access_token")
	f.usedAccess = append(f.usedAccess, token)
	sid, ok := f.access[token]
	if !ok || f.refuseEvery || f.refused[token] || f.sessions[sid].ended {
		f.answer(w, http.StatusUnauthorized, map[string]any{"error": "invalid_token"})
		return
	}
	email := f.sessions[sid].email
	list := f.appPasswords[email]
	switch r.PathValue("action") {
	case "list":
		if list == nil {
			list = []fakeAppPassword{}
		}
		f.answer(w, http.StatusOK, list)
	case "create":
		name, scope := r.PostForm.Get("name"), r.PostForm.Get("scope")
		if name == "" || len(name) > 64 || (scope != "mail" && scope != "calendar" && scope != "both") {
			f.answer(w, http.StatusBadRequest, map[string]any{"error": "invalid_request"})
			return
		}
		for _, p := range list {
			if p.Name == name {
				f.answer(w, http.StatusConflict, map[string]any{"error": "exists"})
				return
			}
		}
		f.lastAppPassword++
		p := fakeAppPassword{ID: f.lastAppPassword, Name: name, Scope: scope, Created: time.Now().UTC().Truncate(time.Second)}
		f.appPasswords[email] = append(list, p)
		f.answer(w, http.StatusCreated, map[string]any{
			"id": p.ID, "name": p.Name, "scope": p.Scope, "created": p.Created, "lastUsed": nil, "lastAddress": "",
			"password": random("epap_", 32),
		})
	case "remove":
		id, err := strconv.ParseInt(r.PostForm.Get("id"), 10, 64)
		for i, p := range list {
			if err == nil && p.ID == id {
				f.appPasswords[email] = append(list[:i:i], list[i+1:]...)
				w.WriteHeader(http.StatusNoContent)
				return
			}
		}
		f.answer(w, http.StatusNotFound, map[string]any{"error": "not_found"})
	default:
		http.NotFound(w, r)
	}
}

// refuseAccess makes the service refuse every access token issued so far,
// though their sessions go on, as after the service restarted with new keys.
func (f *fakeService) refuseAccess() {
	f.mu.Lock()
	defer f.mu.Unlock()
	for token := range f.access {
		f.refused[token] = true
	}
}

// refuseAllAccess makes the service refuse every access token, issued or to
// come.
func (f *fakeService) refuseAllAccess() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.refuseEvery = true
}
