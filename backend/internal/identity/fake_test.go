package identity

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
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

	// withFactor are the accounts the password grant asks a second factor
	// of; setupFor those whose tokens only set one up. factorTokens maps each
	// open factor token to its account, wrongCodes counts per token.
	withFactor   map[string]bool
	setupFor     map[string]bool
	factorTokens map[string]string
	wrongCodes   map[string]int
	// factors by address; imports are the factors moved in.
	factors map[string][]map[string]any
	imports []map[string]string
	// verifies are the forms of the factor checks asked.
	verifies []map[string]string
	// factorCalls are the forms of every call to the factor endpoints.
	factorCalls []map[string]string

	// emailFactor are the accounts with an email factor, by the address its
	// codes go to; the right emailed code is 654321. codesMailed counts the
	// codes mailed per account, and codeLimit, when set, refuses more than
	// that many with too_many_codes.
	emailFactor map[string]string
	codesMailed map[string]int
	codeLimit   int
	// resetFactors are the accounts a reset check finds with a factor:
	// "totp" (one a code proves) or "email" (nothing a code proves);
	// "unknown" addresses the service doesn't know; resetChecks
	// the forms asked.
	resetFactors map[string]string
	resetChecks  []map[string]string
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
		withFactor:   map[string]bool{},
		setupFor:     map[string]bool{},
		factorTokens: map[string]string{},
		wrongCodes:   map[string]int{},
		factors:      map[string][]map[string]any{},
		emailFactor:  map[string]string{},
		codesMailed:  map[string]int{},
		resetFactors: map[string]string{},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /identity/token", f.token)
	mux.HandleFunc("POST /identity/revoke", f.revoke)
	mux.HandleFunc("POST /identity/app-passwords/{action}", f.appPassword)
	mux.HandleFunc("POST /identity/factors/{op...}", f.factor)
	mux.HandleFunc("POST /identity/reset/check", f.resetCheck)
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
		case f.withFactor[email]:
			token := random("ft_", 16)
			f.factorTokens[token] = email
			var options any
			if form["rp_id"] != "" && form["origin"] != "" {
				options = map[string]any{"publicKey": map[string]any{"challenge": "abc", "rpId": form["rp_id"]}}
			}
			factors := []string{"totp", "passkey", "recovery"}
			var hint any
			if address, ok := f.emailFactor[email]; ok {
				factors = []string{"totp", "passkey", "email", "recovery"}
				hint = address[:1] + "***@" + address[strings.Index(address, "@")+1:]
			}
			f.answer(w, http.StatusUnauthorized, map[string]any{
				"error": "factor_required", "factor_token": token, "factors": factors, "passkey_options": options, "email_hint": hint,
			})
			return
		}
		sid = random("", 16)
		f.sessions[sid] = &fakeSession{email: email}
	case "factor":
		email, ok := f.factorTokens[form["factor_token"]]
		if !ok {
			refuse("credentials")
			return
		}
		right := (form["method"] == "totp" && form["code"] == "123456") ||
			(form["method"] == "recovery" && form["code"] == "ABCDEFGHIJKLMNOP") ||
			(form["method"] == "passkey" && form["assertion"] == `{"id":"good"}` && form["origin"] == "https://mail.example.org") ||
			(form["method"] == "email" && form["code"] == "654321" && f.emailFactor[email] != "")
		if !right {
			f.wrongCodes[form["factor_token"]]++
			if f.wrongCodes[form["factor_token"]] >= 5 {
				delete(f.factorTokens, form["factor_token"])
			}
			refuse("factor")
			return
		}
		delete(f.factorTokens, form["factor_token"])
		sid = random("", 16)
		f.sessions[sid] = &fakeSession{email: email}
	case "factor_email":
		email, ok := f.factorTokens[form["factor_token"]]
		if !ok || f.emailFactor[email] == "" {
			refuse("credentials")
			return
		}
		if !f.mailCode(w, email) {
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	case "passkey_options":
		if form["rp_id"] == "" || form["origin"] == "" {
			f.answer(w, http.StatusBadRequest, map[string]any{"error": "invalid_request"})
			return
		}
		f.answer(w, http.StatusOK, map[string]any{"options": map[string]any{"publicKey": map[string]any{"challenge": "xyz"}}, "passkey_token": "pk_1"})
		return
	case "passkey":
		if form["passkey_token"] != "pk_1" || form["assertion"] != `{"id":"good"}` {
			refuse("credentials")
			return
		}
		sid = random("", 16)
		f.sessions[sid] = &fakeSession{email: "alice@example.org"}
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
		"setup": f.setupFor[s.email],
	})
}

// factor is the person's own factor endpoints.
func (f *fakeService) factor(w http.ResponseWriter, r *http.Request) {
	if !f.authorized(w, r) {
		return
	}
	if err := r.ParseForm(); err != nil {
		f.answer(w, http.StatusBadRequest, map[string]any{"error": "invalid_request"})
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	call := map[string]string{}
	for k := range r.PostForm {
		call[k] = r.PostForm.Get(k)
	}
	f.factorCalls = append(f.factorCalls, call)
	token := r.PostForm.Get("access_token")
	sid, ok := f.access[token]
	if !ok || f.refused[token] || f.sessions[sid].ended {
		f.answer(w, http.StatusUnauthorized, map[string]any{"error": "invalid_token"})
		return
	}
	email := f.sessions[sid].email
	created := "2026-12-01T10:00:00Z"
	switch r.PathValue("op") {
	case "list":
		list := f.factors[email]
		if list == nil {
			list = []map[string]any{}
		}
		f.answer(w, http.StatusOK, map[string]any{"factors": list, "recoveryCodesLeft": 7})
	case "totp/begin":
		f.answer(w, http.StatusOK, map[string]any{"enroll_token": "et_1", "secret": "JBSWY3DPEHPK3PXP", "uri": "otpauth://totp/example.org:alice@example.org?secret=JBSWY3DPEHPK3PXP&issuer=example.org"})
	case "totp/finish":
		switch {
		case r.PostForm.Get("enroll_token") != "et_1":
			f.answer(w, http.StatusBadRequest, map[string]any{"error": "invalid_request"})
		case r.PostForm.Get("code") != "123456":
			f.answer(w, http.StatusBadRequest, map[string]any{"error": "invalid_code"})
		default:
			first := len(f.factors[email]) == 0
			factor := map[string]any{"id": len(f.factors[email]) + 1, "type": "totp", "name": r.PostForm.Get("name"), "created": created, "lastUsed": nil}
			f.factors[email] = append(f.factors[email], factor)
			f.setupFor[email] = false
			answer := map[string]any{}
			for k, v := range factor {
				answer[k] = v
			}
			if first {
				answer["recovery_codes"] = []string{"AAAABBBBCCCCDDDD"}
			}
			f.answer(w, http.StatusCreated, answer)
		}
	case "passkey/begin":
		f.answer(w, http.StatusOK, map[string]any{"enroll_token": "et_2", "options": map[string]any{"publicKey": map[string]any{"rp": map[string]any{"id": r.PostForm.Get("rp_id")}}}})
	case "passkey/finish":
		if r.PostForm.Get("credential") != `{"id":"new"}` {
			f.answer(w, http.StatusBadRequest, map[string]any{"error": "invalid_credential"})
			return
		}
		f.answer(w, http.StatusCreated, map[string]any{"id": 9, "type": "passkey", "name": r.PostForm.Get("name"), "created": created, "lastUsed": created})
	case "verify/begin":
		hasPasskey := false
		for _, factor := range f.factors[email] {
			hasPasskey = hasPasskey || factor["type"] == "passkey"
		}
		if !hasPasskey {
			f.answer(w, http.StatusConflict, map[string]any{"error": "no_passkey"})
			return
		}
		f.answer(w, http.StatusOK, map[string]any{"verify_token": "vt_1", "options": map[string]any{"publicKey": map[string]any{"rpId": r.PostForm.Get("rp_id")}}})
	case "verify":
		form := map[string]string{}
		for k := range r.PostForm {
			form[k] = r.PostForm.Get(k)
		}
		f.verifies = append(f.verifies, form)
		code := r.PostForm.Get("code")
		switch {
		case code == "429":
			w.Header().Set("Retry-After", "60")
			f.answer(w, http.StatusTooManyRequests, map[string]any{"error": "too_many_attempts"})
		case code == "123456", code == "ABCDEFGHIJKLMNOP":
			w.WriteHeader(http.StatusNoContent)
		case code != "":
			f.answer(w, http.StatusBadRequest, map[string]any{"error": "invalid_code"})
		case r.PostForm.Get("verify_token") == "vt_1" && r.PostForm.Get("assertion") == `{"id":"good"}` && r.PostForm.Get("origin") == "https://mail.example.org":
			w.WriteHeader(http.StatusNoContent)
		default:
			f.answer(w, http.StatusBadRequest, map[string]any{"error": "invalid_credential"})
		}
	case "email/begin":
		address := r.PostForm.Get("address")
		switch {
		case address == email:
			f.answer(w, http.StatusBadRequest, map[string]any{"error": "invalid_address"})
		case f.emailFactor[email] != "":
			f.answer(w, http.StatusConflict, map[string]any{"error": "exists"})
		case f.mailCode(w, email):
			f.answer(w, http.StatusOK, map[string]any{"enroll_token": "et_3"})
		}
	case "email/finish":
		switch {
		case r.PostForm.Get("enroll_token") != "et_3":
			f.answer(w, http.StatusBadRequest, map[string]any{"error": "invalid_request"})
		case r.PostForm.Get("code") != "654321":
			f.answer(w, http.StatusBadRequest, map[string]any{"error": "invalid_code"})
		default:
			f.emailFactor[email] = "bob@example.net"
			f.answer(w, http.StatusCreated, map[string]any{"id": 11, "type": "email", "name": "b***@example.net", "created": created, "lastUsed": nil})
		}
	case "remove":
		f.answer(w, http.StatusConflict, map[string]any{"error": "last_factor"})
	case "recovery":
		f.answer(w, http.StatusOK, map[string]any{"codes": []string{"AAAABBBBCCCCDDDD", "EEEEFFFFGGGGHHHH"}})
	case "import":
		if len(f.factors[email]) > 0 {
			f.answer(w, http.StatusConflict, map[string]any{"error": "exists"})
			return
		}
		f.imports = append(f.imports, map[string]string{"totp_secret": r.PostForm.Get("totp_secret"), "recovery_hashes": r.PostForm.Get("recovery_hashes")})
		f.factors[email] = append(f.factors[email], map[string]any{"id": 1, "type": "totp", "name": "Authenticator app", "created": created, "lastUsed": nil})
		f.setupFor[email] = false
		f.answer(w, http.StatusCreated, map[string]any{"id": 1, "type": "totp", "name": "Authenticator app", "created": created, "lastUsed": nil})
	default:
		http.NotFound(w, r)
	}
}

// mailCode counts a code mailed to email's account, or answers
// too_many_codes past the limit; called with f.mu held.
func (f *fakeService) mailCode(w http.ResponseWriter, email string) bool {
	if f.codeLimit > 0 && f.codesMailed[email] >= f.codeLimit {
		w.Header().Set("Retry-After", "60")
		f.answer(w, http.StatusTooManyRequests, map[string]any{"error": "too_many_codes"})
		return false
	}
	f.codesMailed[email]++
	return true
}

// resetCheck is the password reset's factor check, by the client alone.
func (f *fakeService) resetCheck(w http.ResponseWriter, r *http.Request) {
	if !f.authorized(w, r) {
		return
	}
	if err := r.ParseForm(); err != nil {
		f.answer(w, http.StatusBadRequest, map[string]any{"error": "invalid_request"})
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	form := map[string]string{}
	for k := range r.PostForm {
		form[k] = r.PostForm.Get(k)
	}
	f.resetChecks = append(f.resetChecks, form)
	code := form["code"]
	switch kind := f.resetFactors[form["address"]]; {
	case kind == "":
		w.WriteHeader(http.StatusNoContent)
	case kind == "unknown":
		f.answer(w, http.StatusNotFound, map[string]any{"error": "not_found"})
	case kind == "email":
		f.answer(w, http.StatusConflict, map[string]any{"error": "needs_administrator"})
	case code == "":
		f.answer(w, http.StatusConflict, map[string]any{"error": "code_required"})
	case code == "429":
		w.Header().Set("Retry-After", "30")
		f.answer(w, http.StatusTooManyRequests, map[string]any{"error": "too_many_attempts"})
	case code == "123456", code == "ABCDEFGHIJKLMNOP":
		w.WriteHeader(http.StatusNoContent)
	default:
		f.answer(w, http.StatusBadRequest, map[string]any{"error": "invalid_code"})
	}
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
	case "create", "profile":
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
		answer := map[string]any{"id": p.ID, "name": p.Name, "scope": p.Scope, "created": p.Created, "lastUsed": nil, "lastAddress": ""}
		if r.PathValue("action") == "profile" {
			// The value stays inside the profile, as the real service keeps it.
			answer["profile"] = []byte("<plist>" + email + " " + r.PostForm.Get("fullName") + " " + random("epap_", 32) + "</plist>")
			answer["signed"] = true
		} else {
			answer["password"] = random("epap_", 32)
		}
		f.answer(w, http.StatusCreated, answer)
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
