package oauth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/config"
)

const (
	site          = "https://mail.example.com"
	testVerifier  = "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
	testChallenge = "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"
	aliceID       = "user-alice"
	aliceAccount  = "account-alice"
	clientRedir   = "https://assistant.example.org/callback"
	// otherSite is a second webmail address of the same install.
	otherSite = "https://webmail.example.net"
)

// testSite maps a request's host to its webmail address as the server's configuration does:
// webmail.example.net is the second address, nowhere.example.com serves none, and anything
// else is the first.
func testSite(r *http.Request) string {
	switch r.Host {
	case "webmail.example.net":
		return otherSite + "/"
	case "nowhere.example.com":
		return ""
	case "broken.example.com":
		return "https://broken.example.com/path"
	}
	return site
}

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

type memClients struct {
	mu sync.Mutex
	m  map[string]Client
}

func (m *memClients) CreateClient(_ context.Context, c Client) (Client, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c.CreatedAt = time.Now()
	m.m[c.ID] = c
	return c, nil
}

func (m *memClients) GetClient(_ context.Context, id string) (Client, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.m[id]
	if !ok {
		return Client{}, ErrClientNotFound
	}
	return c, nil
}

// fakeConnections checks what auth.Assistants checks and records what it was asked.
type fakeConnections struct {
	mu      sync.Mutex
	created []auth.AssistantConnection
	revoked []string
}

func (f *fakeConnections) Create(_ context.Context, userID string, req auth.NewAssistant) (auth.AssistantConnection, string, error) {
	if req.Permission != auth.AssistantPermissionRead && req.Permission != auth.AssistantPermissionDraft {
		return auth.AssistantConnection{}, "", auth.ErrInvalidAssistantPermission
	}
	if len(req.AccountIDs) == 0 {
		return auth.AssistantConnection{}, "", auth.ErrInvalidAssistantAccounts
	}
	for _, id := range req.AccountIDs {
		if userID != aliceID || id != aliceAccount {
			return auth.AssistantConnection{}, "", fmt.Errorf("auth: create assistant: %w", auth.ErrInvalidAssistantAccounts)
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	c := auth.AssistantConnection{
		ID: fmt.Sprintf("conn-%d", len(f.created)+1), UserID: userID, Name: req.Name, Permission: req.Permission,
		Origin: req.Origin, ClientID: req.ClientID, AccountIDs: req.AccountIDs,
	}
	f.created = append(f.created, c)
	return c, auth.AssistantSecretPrefix + strings.Repeat("A", 42) + fmt.Sprint(len(f.created)%10), nil
}

func (f *fakeConnections) Revoke(_ context.Context, _ string, id string) (auth.AssistantConnection, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.revoked = append(f.revoked, id)
	return auth.AssistantConnection{ID: id}, nil
}

func (f *fakeConnections) wasRevoked(id string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Contains(f.revoked, id)
}

type userKey struct{}

type harness struct {
	t       *testing.T
	s       *Server
	cfg     *config.Config
	clock   *clock
	conns   *fakeConnections
	clients *memClients
	public  http.Handler
	consent http.Handler
}

func newHarness(t *testing.T, yaml string) *harness {
	t.Helper()
	cfg, err := config.Parse([]byte(yaml))
	if err != nil {
		t.Fatal(err)
	}
	h := &harness{t: t, clock: &clock{t: time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)}, conns: &fakeConnections{},
		clients: &memClients{m: map[string]Client{}}}
	s, err := New(Options{
		Site:        testSite,
		Config:      cfg,
		Connections: h.conns,
		People:      fakePeople{},
		Clients:     h.clients,
		User: func(ctx context.Context) (auth.User, bool) {
			u, ok := ctx.Value(userKey{}).(auth.User)
			return u, ok
		},
		ClientIP: func(r *http.Request) netip.Addr { return remoteAddr(r) },
	})
	if err != nil {
		t.Fatal(err)
	}
	s.requests.now, s.codes.now, s.docs.now = h.clock.now, h.clock.now, h.clock.now
	s.limiter = auth.NewLimiter(config.Limit{Attempts: registrationsPerMinute, Window: time.Minute}, auth.WithLimiterClock(h.clock.now))
	h.s, h.cfg, h.public, h.consent = s, cfg, s.Handler(), s.ConsentHandler()
	h.clients.m["client-1"] = Client{ID: "client-1", Name: "Example Assistant", RedirectURIs: []string{clientRedir}}
	return h
}

func remoteAddr(r *http.Request) netip.Addr {
	ap, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return netip.Addr{}
	}
	return ap.Addr()
}

func (h *harness) do(handler http.Handler, r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	return w
}

func authorizeQuery(clientID, redirect string) url.Values {
	return url.Values{
		"response_type":         {"code"},
		"client_id":             {clientID},
		"redirect_uri":          {redirect},
		"state":                 {"xyz"},
		"code_challenge":        {testChallenge},
		"code_challenge_method": {"S256"},
		"resource":              {site + "/mcp"},
	}
}

func (h *harness) authorize(q url.Values) *httptest.ResponseRecorder {
	return h.do(h.public, httptest.NewRequest(http.MethodGet, "/oauth/authorize?"+q.Encode(), nil))
}

// requestID authorizes q and returns the pending request's id from the redirect to the app.
func (h *harness) requestID(q url.Values) string {
	h.t.Helper()
	w := h.authorize(q)
	loc := w.Header().Get("Location")
	if w.Code != http.StatusFound || !strings.HasPrefix(loc, "/assistants/consent?request=") {
		h.t.Fatalf("authorize: %d %q %s", w.Code, loc, w.Body)
	}
	u, err := url.Parse(loc)
	if err != nil {
		h.t.Fatal(err)
	}
	return u.Query().Get("request")
}

// asAlice signs the request in as Alice the way the session check does: the ID alone.
func (h *harness) asAlice(r *http.Request) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), userKey{}, auth.User{ID: aliceID}))
}

// fakePeople knows Alice, who signs in as alice@example.com with one account.
type fakePeople struct{}

func (fakePeople) GetUser(_ context.Context, userID string) (auth.User, error) {
	if userID != aliceID {
		return auth.User{}, errors.New("no such user")
	}
	addr := "alice@example.com"
	return auth.User{ID: aliceID, SignInAddress: &addr}, nil
}

func (fakePeople) ListAccounts(_ context.Context, userID string) ([]auth.AccountSummary, error) {
	if userID != aliceID {
		return nil, errors.New("no such user")
	}
	return []auth.AccountSummary{{ID: aliceAccount, IMAPUsername: "Alice@Example.com", IsPrimary: true}}, nil
}

func (h *harness) approve(id, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, "/api/v1/oauth/requests/"+id+"/approve", strings.NewReader(body))
	return h.do(h.consent, h.asAlice(r))
}

// code approves the request with Alice's account and returns the code from the redirect.
func (h *harness) code(id string) string {
	h.t.Helper()
	w := h.approve(id, `{"accountIds":["`+aliceAccount+`"],"permission":"read"}`)
	if w.Code != http.StatusOK {
		h.t.Fatalf("approve: %d %s", w.Code, w.Body)
	}
	var answer struct{ Redirect string }
	if err := json.Unmarshal(w.Body.Bytes(), &answer); err != nil {
		h.t.Fatal(err)
	}
	u, err := url.Parse(answer.Redirect)
	if err != nil {
		h.t.Fatal(err)
	}
	q := u.Query()
	if q.Get("state") != "xyz" || q.Get("iss") != site || q.Get("code") == "" {
		h.t.Fatalf("approve redirect %q", answer.Redirect)
	}
	return q.Get("code")
}

func tokenForm(code, verifier string) url.Values {
	return url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {clientRedir},
		"client_id":     {"client-1"},
		"code_verifier": {verifier},
		"resource":      {site + "/mcp"},
	}
}

func (h *harness) token(form url.Values) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, "/oauth/token", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return h.do(h.public, r)
}

func oauthErrorCode(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	var body struct{ Error string }
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("body %q: %v", w.Body, err)
	}
	return body.Error
}

func TestMetadata(t *testing.T) {
	h := newHarness(t, "")
	for _, path := range []string{"/.well-known/oauth-protected-resource", "/.well-known/oauth-protected-resource/mcp"} {
		w := h.do(h.public, httptest.NewRequest(http.MethodGet, path, nil))
		var got map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
		want := map[string]any{"resource": site + "/mcp", "authorization_servers": []any{site},
			"bearer_methods_supported": []any{"header"}, "resource_name": "Eigenpost"}
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("%s = %v, want %v", path, got, want)
		}
	}
	w := h.do(h.public, httptest.NewRequest(http.MethodGet, "/.well-known/oauth-authorization-server", nil))
	var got map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != http.StatusOK {
		t.Fatalf("authorization server: %d %s", w.Code, w.Body)
	}
	want := map[string]any{
		"issuer": site, "authorization_endpoint": site + "/oauth/authorize", "token_endpoint": site + "/oauth/token",
		"registration_endpoint": site + "/oauth/register", "response_types_supported": []any{"code"},
		"grant_types_supported": []any{"authorization_code"}, "code_challenge_methods_supported": []any{"S256"},
		"token_endpoint_auth_methods_supported": []any{"none"}, "client_id_metadata_document_supported": true,
		"authorization_response_iss_parameter_supported": true,
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("authorization server = %v, want %v", got, want)
	}
	if got := h.s.ResourceMetadataURL(httptest.NewRequest(http.MethodGet, "/mcp", nil)); got != site+"/.well-known/oauth-protected-resource" {
		t.Errorf("ResourceMetadataURL = %q", got)
	}
	other := httptest.NewRequest(http.MethodGet, "/mcp", nil)
	other.Host = "webmail.example.net"
	if got := h.s.ResourceMetadataURL(other); got != otherSite+"/.well-known/oauth-protected-resource" {
		t.Errorf("ResourceMetadataURL at the other address = %q", got)
	}
	other.Host = "nowhere.example.com"
	if got := h.s.ResourceMetadataURL(other); got != "" {
		t.Errorf("ResourceMetadataURL with no webmail = %q", got)
	}
}

func TestEverythingIsNotFoundWhenAssistantsAreOff(t *testing.T) {
	h := newHarness(t, "assistants: {enabled: false}\n")
	for _, r := range []*http.Request{
		httptest.NewRequest(http.MethodGet, "/.well-known/oauth-protected-resource", nil),
		httptest.NewRequest(http.MethodGet, "/.well-known/oauth-protected-resource/mcp", nil),
		httptest.NewRequest(http.MethodGet, "/.well-known/oauth-authorization-server", nil),
		httptest.NewRequest(http.MethodGet, "/oauth/authorize?"+authorizeQuery("client-1", clientRedir).Encode(), nil),
		httptest.NewRequest(http.MethodPost, "/oauth/register", strings.NewReader(`{}`)),
		httptest.NewRequest(http.MethodPost, "/oauth/token", nil),
	} {
		if w := h.do(h.public, r); w.Code != http.StatusNotFound {
			t.Errorf("%s %s: %d, want 404", r.Method, r.URL.Path, w.Code)
		}
	}
}

func TestAuthorizeWithoutChallengeRedirectsWithInvalidRequest(t *testing.T) {
	h := newHarness(t, "")
	q := authorizeQuery("client-1", clientRedir)
	q.Del("code_challenge")
	w := h.authorize(q)
	if w.Code != http.StatusFound {
		t.Fatalf("status %d", w.Code)
	}
	u, err := url.Parse(w.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	got := u.Query()
	if !strings.HasPrefix(u.String(), clientRedir+"?") || got.Get("error") != "invalid_request" ||
		got.Get("iss") != site || got.Get("state") != "xyz" {
		t.Fatalf("redirect %q", u)
	}
}

func TestAuthorizeOtherProblemsGoBackToTheClient(t *testing.T) {
	h := newHarness(t, "")
	for name, tc := range map[string]struct {
		change func(url.Values)
		want   string
	}{
		"implicit flow":         {func(q url.Values) { q.Set("response_type", "token") }, "unsupported_response_type"},
		"no response type":      {func(q url.Values) { q.Del("response_type") }, "invalid_request"},
		"plain challenge":       {func(q url.Values) { q.Set("code_challenge_method", "plain") }, "invalid_request"},
		"no challenge method":   {func(q url.Values) { q.Del("code_challenge_method") }, "invalid_request"},
		"short challenge":       {func(q url.Values) { q.Set("code_challenge", "abc") }, "invalid_request"},
		"other resource":        {func(q url.Values) { q.Set("resource", "https://other.example.net/mcp") }, "invalid_request"},
		"no resource":           {func(q url.Values) { q.Del("resource") }, "invalid_request"},
		"repeated state":        {func(q url.Values) { q.Add("state", "again") }, "invalid_request"},
		"resource on site root": {func(q url.Values) { q.Set("resource", site) }, "invalid_request"},
	} {
		q := authorizeQuery("client-1", clientRedir)
		tc.change(q)
		w := h.authorize(q)
		u, err := url.Parse(w.Header().Get("Location"))
		if err != nil || w.Code != http.StatusFound || !strings.HasPrefix(u.String(), clientRedir) {
			t.Errorf("%s: %d %q", name, w.Code, w.Header().Get("Location"))
			continue
		}
		if got := u.Query().Get("error"); got != tc.want || u.Query().Get("iss") != site {
			t.Errorf("%s: redirect %q, want error %s", name, u, tc.want)
		}
	}
}

func TestAuthorizeUnknownClientOrRedirectIsAnErrorPage(t *testing.T) {
	h := newHarness(t, "")
	for name, q := range map[string]url.Values{
		"unregistered redirect": authorizeQuery("client-1", "https://elsewhere.example.net/callback"),
		"unknown client":        authorizeQuery("client-2", clientRedir),
		"no client":             authorizeQuery("", clientRedir),
		"no redirect":           authorizeQuery("client-1", ""),
		"http redirect":         authorizeQuery("client-1", "http://assistant.example.org/callback"),
	} {
		w := h.authorize(q)
		if w.Code != http.StatusBadRequest || w.Header().Get("Location") != "" ||
			!strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") {
			t.Errorf("%s: %d, Location %q", name, w.Code, w.Header().Get("Location"))
		}
	}
	q := authorizeQuery("client-1", clientRedir)
	q.Add("client_id", "client-1")
	if w := h.authorize(q); w.Code != http.StatusBadRequest || w.Header().Get("Location") != "" {
		t.Errorf("repeated client_id: %d %q", w.Code, w.Header().Get("Location"))
	}
}

func TestFullFlow(t *testing.T) {
	h := newHarness(t, "")
	id := h.requestID(authorizeQuery("client-1", clientRedir))

	w := h.do(h.consent, h.asAlice(httptest.NewRequest(http.MethodGet, "/api/v1/oauth/requests/"+id, nil)))
	if w.Code != http.StatusOK {
		t.Fatalf("consent request: %d %s", w.Code, w.Body)
	}
	want := `{"accounts":[{"id":"account-alice","address":"alice@example.com"}],"client":{"name":"Example Assistant","redirectHost":"assistant.example.org","uri":""}}`
	if got := strings.TrimSpace(w.Body.String()); got != want {
		t.Errorf("consent request = %s, want %s", got, want)
	}

	code := h.code(id)
	w = h.token(tokenForm(code, testVerifier))
	if w.Code != http.StatusOK {
		t.Fatalf("token: %d %s", w.Code, w.Body)
	}
	if w.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("Cache-Control %q", w.Header().Get("Cache-Control"))
	}
	var tok map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &tok); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(tok["access_token"], auth.AssistantSecretPrefix) || tok["token_type"] != "Bearer" || len(tok) != 2 {
		t.Errorf("token answer %v", tok)
	}
	c := h.conns.created[0]
	if c.Origin != auth.AssistantOriginSignIn || c.ClientID != "client-1" || c.Name != "Example Assistant" ||
		c.Permission != auth.AssistantPermissionRead || !slices.Equal(c.AccountIDs, []string{aliceAccount}) {
		t.Errorf("connection %+v", c)
	}
	if len(h.conns.revoked) != 0 {
		t.Errorf("revoked %v", h.conns.revoked)
	}
	// The request is answered: it can't be approved again.
	if w := h.approve(id, `{"accountIds":["`+aliceAccount+`"],"permission":"read"}`); w.Code != http.StatusNotFound ||
		!strings.Contains(w.Body.String(), "request_expired") {
		t.Errorf("second approve: %d %s", w.Code, w.Body)
	}
}

func TestCodeUsedTwiceRevokesItsConnection(t *testing.T) {
	h := newHarness(t, "")
	code := h.code(h.requestID(authorizeQuery("client-1", clientRedir)))
	if w := h.token(tokenForm(code, testVerifier)); w.Code != http.StatusOK {
		t.Fatalf("first: %d %s", w.Code, w.Body)
	}
	w := h.token(tokenForm(code, testVerifier))
	if w.Code != http.StatusBadRequest || oauthErrorCode(t, w) != "invalid_grant" {
		t.Fatalf("second: %d %s", w.Code, w.Body)
	}
	if strings.Contains(w.Body.String(), auth.AssistantSecretPrefix) {
		t.Error("second answer carries a secret")
	}
	if !h.conns.wasRevoked("conn-1") {
		t.Error("connection not revoked")
	}
}

func TestWrongVerifierIsInvalidGrant(t *testing.T) {
	h := newHarness(t, "")
	code := h.code(h.requestID(authorizeQuery("client-1", clientRedir)))
	w := h.token(tokenForm(code, strings.Repeat("a", 43)))
	if w.Code != http.StatusBadRequest || oauthErrorCode(t, w) != "invalid_grant" {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	// The code is spent: the right verifier afterwards gets nothing either.
	if w := h.token(tokenForm(code, testVerifier)); oauthErrorCode(t, w) != "invalid_grant" {
		t.Fatalf("after a wrong verifier: %d %s", w.Code, w.Body)
	}
	if !h.conns.wasRevoked("conn-1") {
		t.Error("connection of a spent code not revoked")
	}
}

func TestCodeIsBoundToItsRequest(t *testing.T) {
	for name, change := range map[string]func(url.Values){
		"other client":   func(f url.Values) { f.Set("client_id", "client-2") },
		"other redirect": func(f url.Values) { f.Set("redirect_uri", "https://assistant.example.org/other") },
		"other resource": func(f url.Values) { f.Set("resource", "https://other.example.net/mcp") },
		"unknown code":   func(f url.Values) { f.Set("code", "not-a-code") },
	} {
		h := newHarness(t, "")
		form := tokenForm(h.code(h.requestID(authorizeQuery("client-1", clientRedir))), testVerifier)
		change(form)
		if w := h.token(form); w.Code != http.StatusBadRequest || oauthErrorCode(t, w) != "invalid_grant" {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
	}
}

func TestTokenRequestErrors(t *testing.T) {
	h := newHarness(t, "")
	for name, tc := range map[string]struct {
		change func(url.Values)
		want   string
	}{
		"refresh grant":     {func(f url.Values) { f.Set("grant_type", "refresh_token") }, "unsupported_grant_type"},
		"no grant":          {func(f url.Values) { f.Del("grant_type") }, "invalid_request"},
		"no verifier":       {func(f url.Values) { f.Del("code_verifier") }, "invalid_request"},
		"no code":           {func(f url.Values) { f.Del("code") }, "invalid_request"},
		"no resource":       {func(f url.Values) { f.Del("resource") }, "invalid_request"},
		"repeated code":     {func(f url.Values) { f.Add("code", "again") }, "invalid_request"},
		"no redirect":       {func(f url.Values) { f.Del("redirect_uri") }, "invalid_request"},
		"no client":         {func(f url.Values) { f.Del("client_id") }, "invalid_request"},
		"unknown, all set":  {func(url.Values) {}, "invalid_grant"},
		"short verifier":    {func(f url.Values) { f.Set("code_verifier", "abc") }, "invalid_grant"},
		"verifier with gap": {func(f url.Values) { f.Set("code_verifier", strings.Repeat("a b", 20)) }, "invalid_grant"},
	} {
		form := tokenForm("unknown", testVerifier)
		tc.change(form)
		w := h.token(form)
		if got := oauthErrorCode(t, w); w.Code != http.StatusBadRequest || got != tc.want {
			t.Errorf("%s: %d %s, want %s", name, w.Code, got, tc.want)
		}
		if w.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s: Cache-Control %q", name, w.Header().Get("Cache-Control"))
		}
	}
}

func TestPKCEVector(t *testing.T) {
	if !verifierMatches(testVerifier, testChallenge) {
		t.Error("the contract's verifier doesn't match its challenge")
	}
	if verifierMatches(testVerifier[:42]+"Y", testChallenge) {
		t.Error("a changed verifier matched")
	}
}

func TestLoopbackClientAnyPort(t *testing.T) {
	h := newHarness(t, "")
	r := httptest.NewRequest(http.MethodPost, "/oauth/register",
		strings.NewReader(`{"client_name":"Local Assistant","redirect_uris":["http://127.0.0.1/callback"]}`))
	w := h.do(h.public, r)
	if w.Code != http.StatusCreated {
		t.Fatalf("register: %d %s", w.Code, w.Body)
	}
	var reg struct {
		ClientID     string   `json:"client_id"`
		ClientName   string   `json:"client_name"`
		RedirectURIs []string `json:"redirect_uris"`
		AuthMethod   string   `json:"token_endpoint_auth_method"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &reg); err != nil {
		t.Fatal(err)
	}
	if reg.ClientID == "" || reg.ClientName != "Local Assistant" || !slices.Equal(reg.RedirectURIs, []string{"http://127.0.0.1/callback"}) || reg.AuthMethod != "none" {
		t.Fatalf("registration %+v", reg)
	}
	id := h.requestID(authorizeQuery(reg.ClientID, "http://127.0.0.1:49152/callback"))
	w = h.approve(id, `{"accountIds":["`+aliceAccount+`"],"permission":"draft"}`)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"redirect":"http://127.0.0.1:49152/callback?code=`) {
		t.Fatalf("approve: %d %s", w.Code, w.Body)
	}
	// Only the port may differ.
	if w := h.authorize(authorizeQuery(reg.ClientID, "http://127.0.0.1:49152/other")); w.Code != http.StatusBadRequest {
		t.Errorf("other path: %d", w.Code)
	}
	if w := h.authorize(authorizeQuery(reg.ClientID, "http://localhost:49152/callback")); w.Code != http.StatusBadRequest {
		t.Errorf("other loopback host: %d", w.Code)
	}
}

func TestRedirectURIRules(t *testing.T) {
	for raw, ok := range map[string]bool{
		"https://assistant.example.org/callback":     true,
		"https://assistant.example.org:8443/cb?x=1":  true,
		"http://localhost/callback":                  true,
		"http://127.0.0.1:3000/callback":             true,
		"http://[::1]:3000/callback":                 true,
		"http://assistant.example.org/callback":      false,
		"http://127.0.0.2/callback":                  false,
		"http://localhost.example.com/callback":      false,
		"https://assistant.example.org/callback#top": false,
		"https://alice@assistant.example.org/cb":     false,
		"javascript:alert(1)":                        false,
		"custom-app://callback":                      false,
		"/callback":                                  false,
		"https:///callback":                          false,
		"":                                           false,
	} {
		if _, err := checkRedirectURI(raw); (err == nil) != ok {
			t.Errorf("checkRedirectURI(%q) = %v, want ok %v", raw, err, ok)
		}
	}
	for _, tc := range []struct {
		registered []string
		requested  string
		want       bool
	}{
		{[]string{"https://a.example.org/cb"}, "https://a.example.org/cb", true},
		{[]string{"https://a.example.org/cb"}, "https://a.example.org:444/cb", false},
		{[]string{"https://a.example.org/cb"}, "https://a.example.org/cb?x=1", false},
		{[]string{"http://127.0.0.1/cb"}, "http://127.0.0.1:49152/cb", true},
		{[]string{"http://127.0.0.1:1000/cb"}, "http://127.0.0.1:2000/cb", true},
		{[]string{"http://[::1]/cb"}, "http://[::1]:5000/cb", true},
		{[]string{"http://localhost/cb"}, "http://localhost:5000/cb", true},
		{[]string{"http://127.0.0.1/cb"}, "http://127.0.0.1:49152/cb?x=1", false},
		{[]string{"http://127.0.0.1/cb"}, "http://[::1]:49152/cb", false},
		{[]string{"https://localhost/cb"}, "https://localhost:5000/cb", false},
		{[]string{"http://127.0.0.1/cb"}, "https://127.0.0.1:49152/cb", false},
	} {
		if got := redirectAllowed(tc.registered, tc.requested); got != tc.want {
			t.Errorf("redirectAllowed(%v, %q) = %v, want %v", tc.registered, tc.requested, got, tc.want)
		}
	}
}

func TestRegistrationRules(t *testing.T) {
	h := newHarness(t, "")
	for body, want := range map[string]string{
		`{"redirect_uris":["https://a.example.org/cb"]}`:                         "invalid_client_metadata",
		`{"client_name":"  ","redirect_uris":["https://a.example.org/cb"]}`:      "invalid_client_metadata",
		`{"client_name":"A\u0007","redirect_uris":["https://a.example.org/cb"]}`: "invalid_client_metadata",
		`{"client_name":"A"}`: "invalid_client_metadata",
		`{"client_name":"A","redirect_uris":["http://a.example.org/cb"]}`: "invalid_redirect_uri",
		`not json`: "invalid_client_metadata",
	} {
		r := httptest.NewRequest(http.MethodPost, "/oauth/register", strings.NewReader(body))
		r.RemoteAddr = "192.0.2.7:1234"
		w := h.do(h.public, r)
		if got := oauthErrorCode(t, w); w.Code != http.StatusBadRequest || got != want {
			t.Errorf("%s: %d %s, want %s", body, w.Code, got, want)
		}
	}
}

func TestRegistrationRateLimit(t *testing.T) {
	h := newHarness(t, "")
	register := func(addr string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/oauth/register",
			strings.NewReader(`{"client_name":"A","redirect_uris":["https://a.example.org/cb"]}`))
		r.RemoteAddr = addr
		return h.do(h.public, r)
	}
	for i := range registrationsPerMinute {
		if w := register("192.0.2.1:1000"); w.Code != http.StatusCreated {
			t.Fatalf("registration %d: %d", i+1, w.Code)
		}
	}
	w := register("192.0.2.1:1001")
	if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") == "" {
		t.Fatalf("eleventh: %d, Retry-After %q", w.Code, w.Header().Get("Retry-After"))
	}
	if w := register("192.0.2.2:1000"); w.Code != http.StatusCreated {
		t.Errorf("another address: %d", w.Code)
	}
	h.clock.advance(time.Minute + time.Second)
	if w := register("192.0.2.1:1000"); w.Code != http.StatusCreated {
		t.Errorf("a minute later: %d", w.Code)
	}
}

func TestRequestExpires(t *testing.T) {
	h := newHarness(t, "")
	id := h.requestID(authorizeQuery("client-1", clientRedir))
	h.clock.advance(requestTTL)
	w := h.do(h.consent, h.asAlice(httptest.NewRequest(http.MethodGet, "/api/v1/oauth/requests/"+id, nil)))
	if w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), `"request_expired"`) {
		t.Fatalf("expired request: %d %s", w.Code, w.Body)
	}
	if w := h.approve(id, `{"accountIds":["`+aliceAccount+`"],"permission":"read"}`); w.Code != http.StatusNotFound {
		t.Errorf("approve expired: %d", w.Code)
	}
	if len(h.conns.created) != 0 {
		t.Error("an expired request made a connection")
	}
}

func TestCodeExpires(t *testing.T) {
	h := newHarness(t, "")
	code := h.code(h.requestID(authorizeQuery("client-1", clientRedir)))
	h.clock.advance(codeTTL)
	w := h.token(tokenForm(code, testVerifier))
	if w.Code != http.StatusBadRequest || oauthErrorCode(t, w) != "invalid_grant" {
		t.Fatalf("expired code: %d %s", w.Code, w.Body)
	}
	if !h.conns.wasRevoked("conn-1") {
		t.Error("the connection of an expired code wasn't revoked")
	}
}

func TestDeny(t *testing.T) {
	h := newHarness(t, "")
	id := h.requestID(authorizeQuery("client-1", clientRedir))
	r := h.asAlice(httptest.NewRequest(http.MethodPost, "/api/v1/oauth/requests/"+id+"/deny", nil))
	w := h.do(h.consent, r)
	if w.Code != http.StatusOK {
		t.Fatalf("deny: %d %s", w.Code, w.Body)
	}
	var answer struct{ Redirect string }
	if err := json.Unmarshal(w.Body.Bytes(), &answer); err != nil {
		t.Fatal(err)
	}
	want := clientRedir + "?error=access_denied&iss=" + url.QueryEscape(site) + "&state=xyz"
	if answer.Redirect != want {
		t.Errorf("deny redirect %q, want %q", answer.Redirect, want)
	}
	if len(h.conns.created) != 0 {
		t.Error("deny made a connection")
	}
	if w := h.approve(id, `{"accountIds":["`+aliceAccount+`"],"permission":"read"}`); w.Code != http.StatusNotFound {
		t.Errorf("approve after deny: %d", w.Code)
	}
}

func TestApproveValidation(t *testing.T) {
	h := newHarness(t, "")
	id := h.requestID(authorizeQuery("client-1", clientRedir))
	for body, want := range map[string]string{
		`{"accountIds":["account-bob"],"permission":"read"}`:       "invalid_accounts",
		`{"accountIds":[],"permission":"read"}`:                    "invalid_accounts",
		`{"accountIds":["` + aliceAccount + `"],"permission":"x"}`: "invalid_permission",
		`{`: "bad_request",
	} {
		w := h.approve(id, body)
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), `"error":"`+want+`"`) {
			t.Errorf("%s: %d %s, want %s", body, w.Code, w.Body, want)
		}
	}
	// A refused approval leaves the request open for another try.
	h.code(id)
}

// A request started while assistants were on is refused at consent once
// they're turned off.
func TestConsentRefusedOnceAssistantsAreOff(t *testing.T) {
	h := newHarness(t, "")
	id := h.requestID(authorizeQuery("client-1", clientRedir))
	if err := h.cfg.Apply(config.Overrides{Assistants: &config.AssistantAccess{Enabled: false}}); err != nil {
		t.Fatal(err)
	}
	for _, r := range []*http.Request{
		httptest.NewRequest(http.MethodGet, "/api/v1/oauth/requests/"+id, nil),
		httptest.NewRequest(http.MethodPost, "/api/v1/oauth/requests/"+id+"/approve", strings.NewReader(`{"accountIds":["`+aliceAccount+`"],"permission":"read"}`)),
		httptest.NewRequest(http.MethodPost, "/api/v1/oauth/requests/"+id+"/deny", nil),
	} {
		w := h.do(h.consent, h.asAlice(r))
		if w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), `"assistants_off"`) {
			t.Errorf("%s %s: %d %s", r.Method, r.URL.Path, w.Code, w.Body)
		}
	}
	w := h.do(h.consent, httptest.NewRequest(http.MethodGet, "/api/v1/oauth/requests/"+id, nil))
	if w.Code != http.StatusUnauthorized {
		t.Errorf("signed out: %d", w.Code)
	}
}

func TestConcurrentApprovalsMakeOneCode(t *testing.T) {
	h := newHarness(t, "")
	id := h.requestID(authorizeQuery("client-1", clientRedir))
	const n = 8
	var wg sync.WaitGroup
	statuses := make([]int, n)
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			statuses[i] = h.approve(id, `{"accountIds":["`+aliceAccount+`"],"permission":"read"}`).Code
		}()
	}
	wg.Wait()
	ok := 0
	for _, s := range statuses {
		if s == http.StatusOK {
			ok++
		}
	}
	h.conns.mu.Lock()
	defer h.conns.mu.Unlock()
	if ok != 1 || len(h.conns.revoked) != len(h.conns.created)-1 {
		t.Fatalf("%d approvals succeeded, %d connections, %d revoked", ok, len(h.conns.created), len(h.conns.revoked))
	}
}

func TestConnectionNameIsCut(t *testing.T) {
	long := strings.Repeat("é", auth.MaxAssistantName+5)
	if got := connectionName(long); got != strings.Repeat("é", auth.MaxAssistantName) {
		t.Errorf("connectionName = %q", got)
	}
	if got := connectionName("  Example  "); got != "Example" {
		t.Errorf("connectionName = %q", got)
	}
}

func TestNewChecksTheSite(t *testing.T) {
	for _, s := range []string{"", "mail.example.com", "https://mail.example.com/webmail", "ftp://mail.example.com", "https://mail.example.com?x=1"} {
		if _, err := cleanSite(s); err == nil {
			t.Errorf("cleanSite(%q) accepted", s)
		}
	}
	if got, err := cleanSite("https://mail.example.com:8443/"); err != nil || got != "https://mail.example.com:8443" {
		t.Errorf("cleanSite = %q, %v", got, err)
	}
	if _, err := New(Options{Site: testSite}); err == nil {
		t.Error("New without its dependencies succeeded")
	}
}

func TestErrorPageIsInert(t *testing.T) {
	h := newHarness(t, "")
	w := h.authorize(authorizeQuery("client-2", clientRedir))
	body, err := io.ReadAll(w.Result().Body)
	if err != nil {
		t.Fatal(err)
	}
	if w.Header().Get("Content-Security-Policy") != "default-src 'none'" || strings.Contains(string(body), "client-2") {
		t.Errorf("error page headers %v body %s", w.Header(), body)
	}
}

func TestClientLookupFailureIsAServerErrorPage(t *testing.T) {
	h := newHarness(t, "")
	h.s.clients = failingClients{}
	w := h.authorize(authorizeQuery("client-1", clientRedir))
	if w.Code != http.StatusInternalServerError || w.Header().Get("Location") != "" {
		t.Errorf("%d %q", w.Code, w.Header().Get("Location"))
	}
}

type failingClients struct{}

func (failingClients) CreateClient(context.Context, Client) (Client, error) {
	return Client{}, errors.New("database down")
}

func (failingClients) GetClient(context.Context, string) (Client, error) {
	return Client{}, errors.New("database down")
}

func TestUnexchangedCodeRevokedWhenItExpires(t *testing.T) {
	h := newHarness(t, "")
	h.code(h.requestID(authorizeQuery("client-1", clientRedir)))
	h.clock.advance(codeTTL)
	// Any later exchange sweeps the codes that ran out.
	if w := h.token(tokenForm("unknown", testVerifier)); oauthErrorCode(t, w) != "invalid_grant" {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if !h.conns.wasRevoked("conn-1") {
		t.Error("the connection of a code nobody exchanged wasn't revoked")
	}
}

func TestMetadataFollowsTheRequestOrigin(t *testing.T) {
	h := newHarness(t, "")
	r := httptest.NewRequest(http.MethodGet, "/.well-known/oauth-authorization-server", nil)
	r.Host = "webmail.example.net"
	w := h.do(h.public, r)
	var as map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &as); err != nil || w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if as["issuer"] != otherSite || as["token_endpoint"] != otherSite+"/oauth/token" {
		t.Errorf("authorization server at the other address = %v", as)
	}
	r = httptest.NewRequest(http.MethodGet, "/.well-known/oauth-protected-resource/mcp", nil)
	r.Host = "webmail.example.net"
	w = h.do(h.public, r)
	var pr map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &pr); err != nil || w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if pr["resource"] != otherSite+"/mcp" || fmt.Sprint(pr["authorization_servers"]) != fmt.Sprint([]any{otherSite}) {
		t.Errorf("protected resource at the other address = %v", pr)
	}
	for _, host := range []string{"nowhere.example.com", "broken.example.com"} {
		r := httptest.NewRequest(http.MethodGet, "/.well-known/oauth-authorization-server", nil)
		r.Host = host
		if w := h.do(h.public, r); w.Code != http.StatusNotFound {
			t.Errorf("%s: %d, want 404", host, w.Code)
		}
	}
}

func TestAuthorizeAtAnotherOrigin(t *testing.T) {
	h := newHarness(t, "")
	// The first address's resource asked for at the second is not this origin's resource.
	r := httptest.NewRequest(http.MethodGet, "/oauth/authorize?"+authorizeQuery("client-1", clientRedir).Encode(), nil)
	r.Host = "webmail.example.net"
	w := h.do(h.public, r)
	u, err := url.Parse(w.Header().Get("Location"))
	if err != nil || u.Query().Get("error") != "invalid_request" || u.Query().Get("iss") != otherSite {
		t.Fatalf("%d %q", w.Code, w.Header().Get("Location"))
	}
	// Its own resource is fine, and the code's redirect names it as the issuer.
	q := authorizeQuery("client-1", clientRedir)
	q.Set("resource", otherSite+"/mcp")
	r = httptest.NewRequest(http.MethodGet, "/oauth/authorize?"+q.Encode(), nil)
	r.Host = "webmail.example.net"
	loc, err := url.Parse(h.do(h.public, r).Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	w = h.approve(loc.Query().Get("request"), `{"accountIds":["`+aliceAccount+`"],"permission":"read"}`)
	if !strings.Contains(w.Body.String(), "iss="+url.QueryEscape(otherSite)) {
		t.Errorf("approve at the other address: %s", w.Body)
	}
}

func TestCodeRefusedAtAnotherOrigin(t *testing.T) {
	h := newHarness(t, "")
	code := h.code(h.requestID(authorizeQuery("client-1", clientRedir)))
	r := httptest.NewRequest(http.MethodPost, "/oauth/token", strings.NewReader(tokenForm(code, testVerifier).Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Host = "webmail.example.net"
	w := h.do(h.public, r)
	if w.Code != http.StatusBadRequest || oauthErrorCode(t, w) != "invalid_grant" {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if !h.conns.wasRevoked("conn-1") {
		t.Error("the connection of a code spent at the wrong origin wasn't revoked")
	}
}

// The metadata names the brand of the site's host from the store every page uses, so a
// brand set in the dashboard shows here too.
func TestMetadataNamesTheDashboardBrand(t *testing.T) {
	h := newHarness(t, "")
	dashboard, err := config.DashboardBrand("example.com", config.DashboardFields{Name: "Dashboard Co"})
	if err != nil {
		t.Fatal(err)
	}
	h.s.brandFor = func(host string) *config.Brand {
		if host == "mail.example.com" {
			return dashboard
		}
		return nil
	}
	w := h.do(h.public, httptest.NewRequest(http.MethodGet, "/.well-known/oauth-protected-resource", nil))
	var got map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || got["resource_name"] != "Dashboard Co" {
		t.Errorf("resource_name = %v (%v): %s", got["resource_name"], err, w.Body)
	}
}
