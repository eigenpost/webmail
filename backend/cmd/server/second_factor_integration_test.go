//go:build integration

package main

// Second factors kept by the bundled mail server, against the test network's
// mox with its identity service and a real PostgreSQL: the webmail's own
// routes, mounted as main mounts them, over a domain and mailbox made for each
// test. Authenticator codes are computed here from the secret the server hands
// out, and passkeys come from a software authenticator built here. Nothing
// here prints a password, a code, a secret or a token.

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	goimap "github.com/emersion/go-imap/v2"
	gosmtp "github.com/emersion/go-smtp"
	"github.com/pquerna/otp"
	"github.com/pquerna/otp/totp"

	"github.com/eigenpost/webmail/backend/internal/api"
	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/identity"
	"github.com/eigenpost/webmail/backend/internal/imap"
)

// The page the tests sign in from: one of the test mox's identity client's
// Origins (compose.test.yaml), so passkeys are taken from it.
const (
	factorHost   = "webmail.example.net"
	factorOrigin = "https://" + factorHost
	// factorCallLimit bounds each test's calls to the mail server.
	factorCallLimit = 5 * time.Minute
)

// factorRig is identityRig with the routes a person and an administrator use
// for second factors, mounted as main mounts them, and every log line
// captured.
type factorRig struct {
	*identityRig
	svc    auth.Service
	domain string
	routes http.Handler
	logs   *syncBuffer
	// adminToken is an access token of an administrator, for the admin
	// routes.
	adminToken string
}

// newFactorRig makes the domain require a second factor or not, then wires
// the routes.
func newFactorRig(t *testing.T, required bool) *factorRig {
	t.Helper()
	r := newIdentityRig(t)
	ctx := context.Background()
	_, domain, _ := strings.Cut(r.address, "@")
	if err := r.bundled.mox.SetDomainSecondFactor(ctx, domain, required); err != nil {
		t.Fatalf("set the domain's second factor: %v", err)
	}

	logs := &syncBuffer{}
	logger := slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	previous := slog.Default()
	slog.SetDefault(logger)
	t.Cleanup(func() { slog.SetDefault(previous) })
	tokens, idStore, err := r.bundled.identityTokens(logger, r.keyring)
	if err != nil {
		t.Fatal(err)
	}
	if tokens == nil {
		t.Fatal("no identity tokens")
	}
	idStore.store = r.store
	r.tokens, r.creds.identity = tokens, tokens
	svc := r.service(true)

	// As main mounts them: the signed-out auth routes take every path under
	// /api/v1/auth/ that nothing more specific claims.
	mux := http.NewServeMux()
	mux.Handle("/api/v1/auth/", api.NewAuthHandlers(svc, true))
	protect := api.RequireAccessToken(r.signer, api.AccessCheck{})
	factors := protect(api.NewFactorHandlers(api.Factors{
		Service: tokens, Auth: svc, Required: r.bundled.secondFactorRequired(), SecureCookies: true,
	}))
	for _, route := range api.FactorRoutes {
		mux.Handle(route, factors)
	}
	access := protect(api.NewAccountAccessHandlers(svc))
	for _, route := range []string{
		"GET /api/v1/auth/password", "POST /api/v1/auth/password",
		"GET /api/v1/auth/verify", "POST /api/v1/auth/verify", "POST /api/v1/auth/verify/email",
		"POST /api/v1/auth/verify/passkey",
		"GET /api/v1/auth/recovery-address", "PUT /api/v1/auth/recovery-address",
	} {
		mux.Handle(route, access)
	}
	owned := func(h http.Handler) http.Handler {
		return protect(api.RequireAccountOwnership(r.store.GetMailAccount)(h))
	}
	sources := calendarSources{operator: r.cfg, servesBundled: r.resolver.ServesBundled, user: r.store.GetUserByID}
	appPasswords := owned(api.NewAppPasswordHandlers(api.AppPasswords{Service: tokens, Grants: svc, CalDAV: sources.deviceCalDAV}))
	for _, route := range api.AppPasswordRoutes {
		mux.Handle(route, appPasswords)
	}
	// A mail route: behind the same checks as every one, it lists the
	// account's folders over IMAP with its tokens.
	mux.Handle("GET /api/v1/accounts/{accountID}/folders", owned(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		account, ok := api.AccountFromContext(req.Context())
		if !ok {
			http.Error(w, "no account", http.StatusInternalServerError)
			return
		}
		names, err := r.folderNames(req.Context(), account)
		if err != nil {
			http.Error(w, "imap: "+err.Error(), http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(names); err != nil {
			t.Errorf("answer folders: %v", err)
		}
	})))
	admin := protect(api.NewMailAdminHandlers(api.MailAdmin{Auth: svc, Server: r.bundled.server(), Background: t.Context()}))
	for _, route := range api.MailAdminRoutes() {
		mux.Handle(route, admin)
	}

	// An administrator of this Eigenpost, signed in.
	var adminID string
	if err := r.pool.QueryRow(ctx, `INSERT INTO users (is_administrator, sign_in_address) VALUES (true, $1) RETURNING id::text`,
		"admin@example.com").Scan(&adminID); err != nil {
		t.Fatalf("make an administrator: %v", err)
	}
	adminToken, err := r.signer.MintAccessToken(auth.AccessTokenClaims{
		UserID: adminID, IsAdministrator: true, ExpiresAt: time.Now().Add(time.Hour), SignIn: "admin@example.com",
	})
	if err != nil {
		t.Fatal(err)
	}
	return &factorRig{identityRig: r, svc: svc, domain: domain, routes: mux, logs: logs, adminToken: adminToken}
}

// folderNames lists account's folders over IMAP as the server signs in.
func (r *identityRig) folderNames(ctx context.Context, account auth.MailAccount) ([]string, error) {
	cfg, err := imapSessionConfig(r.creds, r.dialFor, account)
	if err != nil {
		return nil, err
	}
	s := &imap.Session{}
	if err := s.Connect(ctx, cfg); err != nil {
		return nil, err
	}
	folders, _, listErr := s.ListFolders(ctx)
	closeErr := s.Close(context.WithoutCancel(ctx))
	if listErr != nil {
		return nil, listErr
	}
	if closeErr != nil {
		return nil, closeErr
	}
	names := make([]string, 0, len(folders))
	for _, f := range folders {
		names = append(names, f.Name)
	}
	return names, nil
}

// closeSession logs out of an IMAP session the test opened.
func closeSession(t *testing.T, s *imap.Session) {
	t.Helper()
	if err := s.Close(context.Background()); err != nil {
		t.Errorf("close IMAP: %v", err)
	}
}

// answer is a route's status, body and the session cookie it set, if any.
type answer struct {
	status int
	body   []byte
	cookie string
}

// errorCode is the answer's error code, never anything else of its body.
func (a answer) errorCode() string { return errorCode(a.body) }

// call sends a request from the page at factorOrigin, with an access token
// and a session cookie when given. Bodies may hold secrets: callers report
// only the status and the error code.
func (r *factorRig) call(t *testing.T, method, path, token, cookie string, body any) answer {
	t.Helper()
	var reader io.Reader = http.NoBody
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		reader = bytes.NewReader(b)
	}
	req := httptest.NewRequest(method, factorOrigin+path, reader)
	req.Header.Set("Origin", factorOrigin)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if cookie != "" {
		req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: cookie})
	}
	rec := httptest.NewRecorder()
	r.routes.ServeHTTP(rec, req)
	a := answer{status: rec.Code, body: rec.Body.Bytes()}
	for _, c := range rec.Result().Cookies() {
		if c.Name == auth.SessionCookieName && c.MaxAge >= 0 && c.Value != "" {
			a.cookie = c.Value
		}
	}
	return a
}

// decode reads a's body into v, failing the test without showing it.
func decode(t *testing.T, what string, a answer, v any) {
	t.Helper()
	if err := json.Unmarshal(a.body, v); err != nil {
		t.Fatalf("%s: unreadable answer", what)
	}
}

// signInAnswer is the answer of every sign-in route.
type signInAnswer struct {
	Status            string          `json:"status"`
	UserID            string          `json:"userId"`
	AccessToken       string          `json:"accessToken"`
	SetupRequired     bool            `json:"setupRequired"`
	PendingLoginToken string          `json:"pendingLoginToken"`
	Factors           []string        `json:"factors"`
	Passkey           json.RawMessage `json:"passkey"`
}

// person is someone signed in: their session cookie and access token.
type person struct {
	userID, cookie, token string
}

// signIn posts the address and password and returns the answer as it is.
func (r *factorRig) signIn(t *testing.T, password string) (answer, signInAnswer) {
	t.Helper()
	a := r.call(t, http.MethodPost, "/api/v1/auth/login", "", "", map[string]string{"email": r.address, "password": password})
	var s signInAnswer
	if a.status == http.StatusOK {
		decode(t, "sign in", a, &s)
	}
	return a, s
}

// pending signs in with the password and fails unless the factor is asked
// for; it returns the pending sign-in.
func (r *factorRig) pending(t *testing.T) signInAnswer {
	t.Helper()
	a, s := r.signIn(t, r.password)
	if a.status != http.StatusOK || s.Status != "two_factor_required" || s.PendingLoginToken == "" {
		t.Fatalf("sign in: %d %s, status %q; want the factor asked for", a.status, a.errorCode(), s.Status)
	}
	if a.cookie != "" || s.AccessToken != "" {
		t.Fatal("sign in: a session before the factor")
	}
	return s
}

// complete finishes a pending sign-in with body (a code or a passkey).
func (r *factorRig) complete(t *testing.T, pendingToken string, body map[string]any) (answer, signInAnswer) {
	t.Helper()
	body["pendingLoginToken"] = pendingToken
	a := r.call(t, http.MethodPost, "/api/v1/auth/login/2fa", "", "", body)
	var s signInAnswer
	if a.status == http.StatusOK {
		decode(t, "factor", a, &s)
	}
	return a, s
}

// signedIn fails unless a and s are a finished sign-in, and returns who.
func signedIn(t *testing.T, what string, a answer, s signInAnswer) person {
	t.Helper()
	if a.status != http.StatusOK || s.Status != "ok" || s.AccessToken == "" || a.cookie == "" {
		t.Fatalf("%s: %d %s, status %q, token %v, cookie %v", what, a.status, a.errorCode(), s.Status, s.AccessToken != "", a.cookie != "")
	}
	return person{userID: s.UserID, cookie: a.cookie, token: s.AccessToken}
}

// session asks for a new access token with the cookie, as the page does on
// load and after a factor is set up.
func (r *factorRig) session(t *testing.T, p *person) answer {
	t.Helper()
	a := r.call(t, http.MethodGet, "/api/v1/auth/session", "", p.cookie, nil)
	if a.status == http.StatusOK {
		var s struct {
			AccessToken string `json:"accessToken"`
		}
		decode(t, "session", a, &s)
		p.token = s.AccessToken
	}
	return a
}

// folders calls the mail route as p.
func (r *factorRig) folders(t *testing.T, p person) answer {
	t.Helper()
	return r.call(t, http.MethodGet, "/api/v1/accounts/"+r.primaryAccount(t, p.userID)+"/folders", p.token, "", nil)
}

// requireMail fails unless the mail route lists the INBOX for p.
func (r *factorRig) requireMail(t *testing.T, what string, p person) {
	t.Helper()
	a := r.folders(t, p)
	if a.status != http.StatusOK {
		t.Fatalf("%s: the mail route answered %d %s", what, a.status, a.errorCode())
	}
	var names []string
	decode(t, what, a, &names)
	if !slices.ContainsFunc(names, func(n string) bool { return strings.EqualFold(n, "INBOX") }) {
		t.Fatalf("%s: no INBOX among %d folders", what, len(names))
	}
}

func (r *factorRig) primaryAccount(t *testing.T, userID string) string {
	t.Helper()
	user, err := r.store.GetUserByID(context.Background(), userID)
	if err != nil {
		t.Fatal(err)
	}
	return user.PrimaryAccountID
}

// factorItem is a factor as the person's and the administrator's routes
// answer it.
type factorItem struct {
	ID         string  `json:"id"`
	Type       string  `json:"type"`
	Name       string  `json:"name"`
	CreatedAt  string  `json:"createdAt"`
	LastUsedAt *string `json:"lastUsedAt"`
}

type factorList struct {
	Factors           []factorItem `json:"factors"`
	RecoveryCodesLeft int          `json:"recoveryCodesLeft"`
	Required          bool         `json:"required"`
}

func (r *factorRig) listFactors(t *testing.T, p person) factorList {
	t.Helper()
	a := r.call(t, http.MethodGet, api.FactorsPath, p.token, "", nil)
	if a.status != http.StatusOK {
		t.Fatalf("list factors: %d %s", a.status, a.errorCode())
	}
	var l factorList
	decode(t, "list factors", a, &l)
	return l
}

func types(l []factorItem) []string {
	out := make([]string, 0, len(l))
	for _, f := range l {
		out = append(out, f.Type)
	}
	return out
}

// factorAdded is the answer to finishing a factor.
type factorAdded struct {
	Factor        factorItem `json:"factor"`
	RecoveryCodes []string   `json:"recoveryCodes"`
}

// addTOTP adds an authenticator app with grant ("" while setup is required)
// and returns it with the answer.
func (r *factorRig) addTOTP(t *testing.T, p person, grant, name string) (*authApp, factorAdded) {
	t.Helper()
	a := r.call(t, http.MethodPost, api.FactorsPath+"/totp", p.token, "", map[string]string{"grant": grant})
	if a.status != http.StatusOK {
		t.Fatalf("begin an authenticator: %d %s", a.status, a.errorCode())
	}
	var begun struct {
		EnrollToken     string `json:"enrollToken"`
		Secret          string `json:"secret"`
		ProvisioningURI string `json:"provisioningUri"`
	}
	decode(t, "begin an authenticator", a, &begun)
	if begun.EnrollToken == "" || begun.Secret == "" || !strings.HasPrefix(begun.ProvisioningURI, "otpauth://totp/") {
		t.Fatalf("begin an authenticator: token %v, secret %v, uri with the scheme %v", begun.EnrollToken != "", begun.Secret != "", strings.HasPrefix(begun.ProvisioningURI, "otpauth://totp/"))
	}
	app := &authApp{secret: begun.Secret}

	// A wrong code is refused and the enrolment goes on.
	finish := func(code string) answer {
		return r.call(t, http.MethodPost, api.FactorsPath+"/totp/finish", p.token, "", map[string]string{"enrollToken": begun.EnrollToken, "code": code, "name": name})
	}
	if a := finish(app.wrong(t)); a.status != http.StatusUnprocessableEntity || a.errorCode() != "invalid_code" {
		t.Fatalf("finish with a wrong code: %d %s", a.status, a.errorCode())
	}
	a = finish(app.code(t))
	if a.status != http.StatusCreated {
		t.Fatalf("finish an authenticator: %d %s", a.status, a.errorCode())
	}
	var added factorAdded
	decode(t, "finish an authenticator", a, &added)
	if added.Factor.Type != "totp" || added.Factor.Name != name || added.Factor.ID == "" {
		t.Fatalf("finish an authenticator: type %q, name %q, id %q", added.Factor.Type, added.Factor.Name, added.Factor.ID)
	}
	return app, added
}

// setUp signs in on a domain that requires a factor, adds an authenticator
// as the setup page does and gets a token without the setup state, as the
// page does after. It returns the person, the app and the recovery codes.
func (r *factorRig) setUp(t *testing.T) (person, *authApp, []string) {
	t.Helper()
	a, s := r.signIn(t, r.password)
	p := signedIn(t, "sign in", a, s)
	if !s.SetupRequired {
		t.Fatal("sign in: setupRequired not set on a domain that requires a factor")
	}
	app, added := r.addTOTP(t, p, "", "Phone")
	if len(added.RecoveryCodes) != 10 {
		t.Fatalf("the first factor came with %d recovery codes, want 10", len(added.RecoveryCodes))
	}
	if a := r.session(t, &p); a.status != http.StatusOK {
		t.Fatalf("session after the setup: %d %s", a.status, a.errorCode())
	}
	return p, app, added.RecoveryCodes
}

// signInWithCode signs in with the password and an authenticator code.
func (r *factorRig) signInWithCode(t *testing.T, app *authApp) person {
	t.Helper()
	s := r.pending(t)
	a, done := r.complete(t, s.PendingLoginToken, map[string]any{"code": app.code(t)})
	return signedIn(t, "sign in with a code", a, done)
}

// grant verifies action as p with method and secret.
func (r *factorRig) grant(t *testing.T, p person, action auth.VerifyAction, method auth.VerifyMethod, secret string) answer {
	t.Helper()
	return r.call(t, http.MethodPost, "/api/v1/auth/verify", p.token, "", map[string]string{"action": string(action), "method": string(method), "secret": secret})
}

// mustGrant is grant, failing unless one is given.
func (r *factorRig) mustGrant(t *testing.T, p person, action auth.VerifyAction, method auth.VerifyMethod, secret string) string {
	t.Helper()
	a := r.grant(t, p, action, method, secret)
	if a.status != http.StatusOK {
		t.Fatalf("verify %s with %s: %d %s", action, method, a.status, a.errorCode())
	}
	var g struct {
		Grant string `json:"grant"`
	}
	decode(t, "verify", a, &g)
	if g.Grant == "" {
		t.Fatal("verify: no grant")
	}
	return g.Grant
}

// passkeyGrant verifies action as p with key, through the verify routes.
func (r *factorRig) passkeyGrant(t *testing.T, p person, action auth.VerifyAction, key *authenticator) string {
	t.Helper()
	a := r.call(t, http.MethodPost, "/api/v1/auth/verify/passkey", p.token, "", map[string]string{"action": string(action)})
	if a.status != http.StatusOK {
		t.Fatalf("passkey options for %s: %d %s", action, a.status, a.errorCode())
	}
	var o struct {
		Options json.RawMessage `json:"options"`
	}
	decode(t, "passkey options", a, &o)
	return r.mustGrant(t, p, action, auth.MethodPasskey, key.get(t, o.Options, nil))
}

// addPasskey adds key as p's passkey with grant.
func (r *factorRig) addPasskey(t *testing.T, p person, grant, name string, key *authenticator) factorAdded {
	t.Helper()
	a := r.call(t, http.MethodPost, api.FactorsPath+"/passkey", p.token, "", map[string]string{"grant": grant})
	if a.status != http.StatusOK {
		t.Fatalf("begin a passkey: %d %s", a.status, a.errorCode())
	}
	var begun struct {
		EnrollToken string          `json:"enrollToken"`
		Options     json.RawMessage `json:"options"`
	}
	decode(t, "begin a passkey", a, &begun)
	a = r.call(t, http.MethodPost, api.FactorsPath+"/passkey/finish", p.token, "", map[string]any{
		"enrollToken": begun.EnrollToken, "credential": json.RawMessage(key.create(t, begun.Options)), "name": name,
	})
	if a.status != http.StatusCreated {
		t.Fatalf("finish a passkey: %d %s", a.status, a.errorCode())
	}
	var added factorAdded
	decode(t, "finish a passkey", a, &added)
	if added.Factor.Type != "passkey" || added.Factor.Name != name {
		t.Fatalf("finish a passkey: type %q, name %q", added.Factor.Type, added.Factor.Name)
	}
	return added
}

// admin calls an admin route as the administrator.
func (r *factorRig) admin(t *testing.T, method, path string, body any) answer {
	t.Helper()
	return r.call(t, method, "/api/v1/admin/"+path, r.adminToken, "", body)
}

// requireNotLogged fails if any of values was logged.
func (r *factorRig) requireNotLogged(t *testing.T, values ...string) {
	t.Helper()
	logged := r.logs.String()
	if logged == "" {
		t.Fatal("nothing was logged: the capture isn't working")
	}
	for i, v := range values {
		if v != "" && strings.Contains(logged, v) {
			t.Fatalf("secret %d of %d was logged", i+1, len(values))
		}
	}
}

// imap is the app password rig's direct mail logins, which need only the
// bundled server.
func (r *factorRig) imap() *appPasswordRig {
	return &appPasswordRig{identityRig: r.identityRig}
}

// requireIMAPRefused fails unless mox's IMAP refuses password for the
// mailbox, signing in directly as a mail app does.
func (r *factorRig) requireIMAPRefused(t *testing.T, ctx context.Context, what, password string) {
	t.Helper()
	err := r.imap().imapLogin(ctx, false, r.address, password)
	var refused *goimap.Error
	if !errors.As(err, &refused) || refused.Type != goimap.StatusResponseTypeNo {
		t.Fatalf("IMAP with %s: %v, want NO", what, err)
	}
}

// authApp is an authenticator app holding a secret. The mail server takes
// each time step once, so every code is of a later step than the last.
type authApp struct {
	secret string
	last   int64
}

const totpPeriod = 30

func totpAt(t *testing.T, secret string, step int64) string {
	t.Helper()
	code, err := totp.GenerateCodeCustom(secret, time.Unix(step*totpPeriod, 0), totp.ValidateOpts{
		Period: totpPeriod, Digits: otp.DigitsSix, Algorithm: otp.AlgorithmSHA1,
	})
	if err != nil {
		t.Fatalf("make a code: %v", err)
	}
	return code
}

// code returns a code the server takes: of the current step, else of the
// next one, which the server allows for clocks a bit off; past that it waits
// for the clock.
func (a *authApp) code(t *testing.T) string {
	t.Helper()
	for {
		now := time.Now().Unix() / totpPeriod
		step := max(now, a.last+1)
		if step <= now+1 {
			a.last = step
			return totpAt(t, a.secret, step)
		}
		time.Sleep(time.Until(time.Unix((now+1)*totpPeriod, 0)) + 100*time.Millisecond)
	}
}

// wrong returns a code no nearby step has.
func (a *authApp) wrong(t *testing.T) string {
	t.Helper()
	now := time.Now().Unix() / totpPeriod
	near := map[string]bool{}
	for step := now - 3; step <= now+3; step++ {
		near[totpAt(t, a.secret, step)] = true
	}
	for i := 0; ; i++ {
		if code := fmt.Sprintf("%06d", i); !near[code] {
			return code
		}
	}
}

// authenticator is a software passkey: an ES256 key, attestation "none",
// user present and verified, its sign count going up with every use.
type authenticator struct {
	key    *ecdsa.PrivateKey
	credID []byte
	handle []byte
	count  uint32
}

func newAuthenticator(t *testing.T) *authenticator {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	id := make([]byte, 16)
	if _, err := rand.Read(id); err != nil {
		t.Fatal(err)
	}
	return &authenticator{key: key, credID: id}
}

func b64u(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

// cborHead is a CBOR item's head: its major type and length or value.
func cborHead(major byte, n int) []byte {
	switch {
	case n < 24:
		return []byte{major<<5 | byte(n)}
	case n < 1<<8:
		return []byte{major<<5 | 24, byte(n)}
	default:
		return binary.BigEndian.AppendUint16([]byte{major<<5 | 25}, uint16(n))
	}
}

func cborBytes(b []byte) []byte { return append(cborHead(2, len(b)), b...) }
func cborText(s string) []byte  { return append(cborHead(3, len(s)), s...) }

// authData is the authenticator data for rpID, with the credential and its
// public key when attested.
func (a *authenticator) authData(rpID string, attested bool) []byte {
	h := sha256.Sum256([]byte(rpID))
	buf := append([]byte{}, h[:]...)
	flags := byte(0x01 | 0x04) // user present, user verified
	if attested {
		flags |= 0x40
	}
	buf = append(buf, flags)
	buf = binary.BigEndian.AppendUint32(buf, a.count)
	if attested {
		buf = append(buf, make([]byte, 16)...) // AAGUID
		buf = binary.BigEndian.AppendUint16(buf, uint16(len(a.credID)))
		buf = append(buf, a.credID...)
		// The COSE key, keys in CTAP2's canonical order: kty EC2, alg
		// ES256, crv P-256, x, y.
		x := a.key.X.FillBytes(make([]byte, 32))
		y := a.key.Y.FillBytes(make([]byte, 32))
		cose := append(cborHead(5, 5), 0x01, 0x02, 0x03, 0x26, 0x20, 0x01, 0x21)
		cose = append(cose, cborBytes(x)...)
		cose = append(cose, 0x22)
		cose = append(cose, cborBytes(y)...)
		buf = append(buf, cose...)
	}
	return buf
}

// publicKey returns the publicKey member of WebAuthn options.
func publicKey(t *testing.T, raw json.RawMessage) map[string]any {
	t.Helper()
	var o struct {
		PublicKey map[string]any `json:"publicKey"`
	}
	if err := json.Unmarshal(raw, &o); err != nil || o.PublicKey == nil {
		t.Fatal("passkey options without publicKey")
	}
	return o.PublicKey
}

// create answers creation options, as navigator.credentials.create does.
func (a *authenticator) create(t *testing.T, raw json.RawMessage) string {
	t.Helper()
	pk := publicKey(t, raw)
	rp, _ := pk["rp"].(map[string]any)
	user, _ := pk["user"].(map[string]any)
	rpID, _ := rp["id"].(string)
	userID, _ := user["id"].(string)
	handle, err := base64.RawURLEncoding.DecodeString(userID)
	if err != nil || rpID == "" {
		t.Fatalf("creation options: relying party %q, user id readable %v", rpID, err == nil)
	}
	if rpID != factorHost {
		t.Fatalf("creation options: relying party %q, want %q", rpID, factorHost)
	}
	a.handle = handle
	cd, err := json.Marshal(map[string]any{"type": "webauthn.create", "challenge": pk["challenge"], "origin": factorOrigin, "crossOrigin": false})
	if err != nil {
		t.Fatal(err)
	}
	att := append(cborHead(5, 3), cborText("fmt")...)
	att = append(att, cborText("none")...)
	att = append(att, cborText("attStmt")...)
	att = append(att, cborHead(5, 0)...)
	att = append(att, cborText("authData")...)
	att = append(att, cborBytes(a.authData(rpID, true))...)
	resp, err := json.Marshal(map[string]any{
		"id": b64u(a.credID), "rawId": b64u(a.credID), "type": "public-key",
		"response": map[string]any{
			"clientDataJSON": b64u(cd), "attestationObject": b64u(att), "transports": []string{"internal"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(resp)
}

// get answers request options, as navigator.credentials.get does, signing
// with key, the authenticator's own when nil.
func (a *authenticator) get(t *testing.T, raw json.RawMessage, key *ecdsa.PrivateKey) string {
	t.Helper()
	pk := publicKey(t, raw)
	rpID, _ := pk["rpId"].(string)
	if rpID != factorHost {
		t.Fatalf("request options: relying party %q, want %q", rpID, factorHost)
	}
	a.count++
	cd, err := json.Marshal(map[string]any{"type": "webauthn.get", "challenge": pk["challenge"], "origin": factorOrigin, "crossOrigin": false})
	if err != nil {
		t.Fatal(err)
	}
	ad := a.authData(rpID, false)
	h := sha256.Sum256(cd)
	if key == nil {
		key = a.key
	}
	digest := sha256.Sum256(append(append([]byte{}, ad...), h[:]...))
	sig, err := ecdsa.SignASN1(rand.Reader, key, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	resp, err := json.Marshal(map[string]any{
		"id": b64u(a.credID), "rawId": b64u(a.credID), "type": "public-key",
		"response": map[string]any{
			"clientDataJSON": b64u(cd), "authenticatorData": b64u(ad), "signature": b64u(sig), "userHandle": b64u(a.handle),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(resp)
}

// A new mailbox on a domain that requires a second factor signs in to the
// setup alone: every other route answers second_factor_setup_required, and
// the server's background logins treat it as not ready, never as a password
// to ask for again. Adding an authenticator app needs no grant then, comes
// with ten recovery codes, and ends the setup: the mail is there.
func TestSecondFactor_Integration_SetupOnRequiredDomain(t *testing.T) {
	r := newFactorRig(t, true)
	ctx, cancel := context.WithTimeout(context.Background(), factorCallLimit)
	defer cancel()

	a, s := r.signIn(t, r.password)
	p := signedIn(t, "sign in", a, s)
	if !s.SetupRequired {
		t.Fatal("sign in: setupRequired not set")
	}
	accountID := r.primaryAccount(t, p.userID)
	r.requireTokenRow(t, accountID)

	if a := r.folders(t, p); a.status != http.StatusForbidden || a.errorCode() != "second_factor_setup_required" {
		t.Fatalf("mail route during the setup: %d %s", a.status, a.errorCode())
	}
	if a := r.call(t, http.MethodGet, "/api/v1/accounts/"+accountID+"/app-passwords", p.token, "", nil); a.status != http.StatusForbidden || a.errorCode() != "second_factor_setup_required" {
		t.Fatalf("app passwords during the setup: %d %s", a.status, a.errorCode())
	}
	if a := r.session(t, &p); a.status != http.StatusOK {
		t.Fatalf("session during the setup: %d %s", a.status, a.errorCode())
	}
	if a := r.folders(t, p); a.status != http.StatusForbidden || a.errorCode() != "second_factor_setup_required" {
		t.Fatalf("mail route with a renewed token during the setup: %d %s", a.status, a.errorCode())
	}
	list := r.listFactors(t, p)
	if len(list.Factors) != 0 || !list.Required {
		t.Fatalf("factors during the setup: %v, required %v", types(list.Factors), list.Required)
	}

	// The server's own logins, a watch or the pool, find the account not
	// ready; the mail server refuses its tokens on IMAP; neither marks it as
	// needing a new password.
	statuses := newCredentialStatuses(quiet)
	statuses.store, statuses.keyring, statuses.setup = r.store, r.keyring, r.tokens.SetupRequired
	account := r.account(t, p.userID)
	cfg, err := imapSessionConfig(r.creds, r.dialFor, account)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := statuses.start(p.userID, cfg); !errors.Is(err, errSetupPending) {
		t.Fatalf("a background login during the setup: %v, want not ready", err)
	}
	refused := &imap.Session{}
	if err := refused.Connect(ctx, cfg); err == nil {
		closeSession(t, refused)
		t.Fatal("IMAP took a token that should only set up a factor")
	}
	if got := r.row(t, accountID).status; got != auth.CredentialStatusOK {
		t.Fatalf("credential status %q during the setup, want ok", got)
	}

	app, added := r.addTOTP(t, p, "", "Phone")
	if len(added.RecoveryCodes) != 10 {
		t.Fatalf("%d recovery codes with the first factor, want 10", len(added.RecoveryCodes))
	}
	// The token from before still carries the setup; the next one doesn't.
	if a := r.folders(t, p); a.status != http.StatusForbidden {
		t.Fatalf("mail route with the setup's token: %d", a.status)
	}
	if a := r.session(t, &p); a.status != http.StatusOK {
		t.Fatalf("session after the setup: %d %s", a.status, a.errorCode())
	}
	var sess struct {
		TwoFactorEnabled bool `json:"twoFactorEnabled"`
	}
	decode(t, "session", r.call(t, http.MethodGet, "/api/v1/auth/session", "", p.cookie, nil), &sess)
	if !sess.TwoFactorEnabled {
		t.Fatal("session after the setup: twoFactorEnabled false")
	}
	r.requireMail(t, "after the setup", p)
	done, err := statuses.start(p.userID, cfg)
	if err != nil {
		t.Fatalf("a background login after the setup: %v", err)
	}
	session := &imap.Session{}
	err = session.Connect(ctx, cfg)
	done(err)
	if err != nil {
		t.Fatalf("IMAP after the setup: %v", err)
	}
	closeSession(t, session)
	if got := r.row(t, accountID).status; got != auth.CredentialStatusOK {
		t.Fatalf("credential status %q after the setup, want ok", got)
	}
	list = r.listFactors(t, p)
	if !slices.Equal(types(list.Factors), []string{"totp"}) || list.RecoveryCodesLeft != 10 {
		t.Fatalf("factors after the setup: %v, %d recovery codes", types(list.Factors), list.RecoveryCodesLeft)
	}
	r.requireNotLogged(t, append([]string{r.password, app.secret}, added.RecoveryCodes...)...)
}

// Once there is a factor, signing in with the password asks for it: a wrong
// code is refused and the pending sign-in survives it, the right code signs
// in, and a recovery code signs in once.
func TestSecondFactor_Integration_SignInAsksForTheFactor(t *testing.T) {
	r := newFactorRig(t, true)
	_, app, recovery := r.setUp(t)

	s := r.pending(t)
	if !slices.Contains(s.Factors, "totp") || !slices.Contains(s.Factors, "recovery") || slices.Contains(s.Factors, "passkey") {
		t.Fatalf("factors offered %v, want totp and recovery", s.Factors)
	}
	if len(s.Passkey) != 0 && string(s.Passkey) != "null" {
		t.Fatal("passkey options offered without a passkey")
	}
	if a, _ := r.complete(t, s.PendingLoginToken, map[string]any{"code": app.wrong(t)}); a.status != http.StatusUnauthorized || a.errorCode() != "invalid_credentials" {
		t.Fatalf("a wrong code: %d %s", a.status, a.errorCode())
	}
	a, done := r.complete(t, s.PendingLoginToken, map[string]any{"code": app.code(t)})
	p := signedIn(t, "the right code", a, done)
	if done.SetupRequired {
		t.Fatal("setupRequired after signing in with the factor")
	}
	r.requireMail(t, "signed in with a code", p)

	// The same pending sign-in is spent: an unused recovery code doesn't
	// finish it again, and isn't used up by trying.
	if a, _ := r.complete(t, s.PendingLoginToken, map[string]any{"code": recovery[1]}); a.status != http.StatusUnauthorized {
		t.Fatalf("a spent pending sign-in: %d", a.status)
	}

	s = r.pending(t)
	a, done = r.complete(t, s.PendingLoginToken, map[string]any{"code": strings.ToLower(recovery[0])})
	p = signedIn(t, "a recovery code", a, done)
	r.requireMail(t, "signed in with a recovery code", p)
	if left := r.listFactors(t, p).RecoveryCodesLeft; left != 9 {
		t.Fatalf("%d recovery codes left after one was used, want 9", left)
	}
	s = r.pending(t)
	if a, _ := r.complete(t, s.PendingLoginToken, map[string]any{"code": recovery[0]}); a.status != http.StatusUnauthorized {
		t.Fatalf("a used recovery code again: %d", a.status)
	}
	r.requireNotLogged(t, append([]string{r.password, app.secret}, recovery...)...)
}

// A passkey, added after verifying with the authenticator at the mail
// server, signs in as the second factor and alone.
func TestSecondFactor_Integration_Passkey(t *testing.T) {
	r := newFactorRig(t, true)
	p, app, _ := r.setUp(t)
	key := newAuthenticator(t)

	// With a factor, adding another takes a grant for managing them.
	if a := r.call(t, http.MethodPost, api.FactorsPath+"/passkey", p.token, "", map[string]string{}); a.status != http.StatusForbidden || a.errorCode() != "verification_required" {
		t.Fatalf("begin a passkey without a grant: %d %s", a.status, a.errorCode())
	}
	a := r.call(t, http.MethodGet, "/api/v1/auth/verify?action=two_factor_manage", p.token, "", nil)
	var methods struct {
		Methods []string `json:"methods"`
	}
	decode(t, "verify options", a, &methods)
	if !slices.Equal(methods.Methods, []string{"authenticator"}) {
		t.Fatalf("methods for managing factors %v, want authenticator alone", methods.Methods)
	}
	grant := r.mustGrant(t, p, auth.ActionTwoFactorManage, auth.MethodAuthenticator, app.code(t))
	r.addPasskey(t, p, grant, "Laptop", key)
	if got := types(r.listFactors(t, p).Factors); !slices.Equal(got, []string{"totp", "passkey"}) {
		t.Fatalf("factors %v, want totp and passkey", got)
	}

	t.Run("second factor", func(t *testing.T) {
		s := r.pending(t)
		if !slices.Contains(s.Factors, "passkey") || len(s.Passkey) == 0 || string(s.Passkey) == "null" {
			t.Fatalf("factors offered %v, passkey options %v", s.Factors, len(s.Passkey) > 0)
		}
		// Another key's signature is refused.
		other := newAuthenticator(t)
		if a, _ := r.complete(t, s.PendingLoginToken, map[string]any{"passkey": json.RawMessage(key.get(t, s.Passkey, other.key))}); a.status != http.StatusUnauthorized {
			t.Fatalf("a passkey signed by another key: %d %s", a.status, a.errorCode())
		}
		a, done := r.complete(t, s.PendingLoginToken, map[string]any{"passkey": json.RawMessage(key.get(t, s.Passkey, nil))})
		r.requireMail(t, "signed in with a passkey as the factor", signedIn(t, "password and passkey", a, done))
	})

	t.Run("alone", func(t *testing.T) {
		a := r.call(t, http.MethodPost, "/api/v1/auth/login/passkey/options", "", "", nil)
		if a.status != http.StatusOK {
			t.Fatalf("passkey options: %d %s", a.status, a.errorCode())
		}
		var o struct {
			Options      json.RawMessage `json:"options"`
			PasskeyToken string          `json:"passkeyToken"`
		}
		decode(t, "passkey options", a, &o)
		a = r.call(t, http.MethodPost, "/api/v1/auth/login/passkey", "", "", map[string]any{"passkeyToken": o.PasskeyToken, "passkey": json.RawMessage(key.get(t, o.Options, nil))})
		var s signInAnswer
		if a.status == http.StatusOK {
			decode(t, "passkey sign-in", a, &s)
		}
		alone := signedIn(t, "passkey alone", a, s)
		if alone.userID != p.userID {
			t.Fatal("the passkey signed in someone else")
		}
		r.requireMail(t, "signed in with a passkey alone", alone)
		// The token is used once.
		a = r.call(t, http.MethodPost, "/api/v1/auth/login/passkey", "", "", map[string]any{"passkeyToken": o.PasskeyToken, "passkey": json.RawMessage(key.get(t, o.Options, nil))})
		if a.status != http.StatusUnauthorized || a.errorCode() != "invalid_credentials" {
			t.Fatalf("a spent passkey token: %d %s", a.status, a.errorCode())
		}
	})
	r.requireNotLogged(t, r.password, app.secret)
}

// While the domain requires a factor the mail server refuses the main
// password over IMAP and submission, before and after the factor; an app
// password made afterwards works.
func TestSecondFactor_Integration_RequiredRefusesPasswordOnIMAP(t *testing.T) {
	r := newFactorRig(t, true)
	ctx, cancel := context.WithTimeout(context.Background(), factorCallLimit)
	defer cancel()
	r.requireIMAPRefused(t, ctx, "the main password before any factor", r.password)

	_, app, _ := r.setUp(t)
	r.requireIMAPRefused(t, ctx, "the main password after the setup", r.password)
	var refused *gosmtp.SMTPError
	if err := r.imap().submissionAuth(ctx, false, r.address, r.password); !errors.As(err, &refused) || refused.Code != 535 {
		t.Fatalf("submission with the main password: %v, want 535", err)
	}

	// An app password is made from a sign-in with the factor.
	p := r.signInWithCode(t, app)
	accountID := r.primaryAccount(t, p.userID)
	grant := r.mustGrant(t, p, auth.ActionAppPassword, auth.MethodPassword, r.password)
	a := r.call(t, http.MethodPost, "/api/v1/accounts/"+accountID+"/app-passwords", p.token, "", map[string]string{"grant": grant, "name": "Phone mail", "scope": identity.ScopeMail})
	if a.status != http.StatusCreated {
		t.Fatalf("create an app password: %d %s", a.status, a.errorCode())
	}
	var item appPasswordItem
	decode(t, "create an app password", a, &item)
	if err := r.imap().imapLogin(ctx, false, r.address, item.Password); err != nil {
		t.Fatalf("IMAP with the app password: %v", err)
	}
	if err := r.imap().submissionAuth(ctx, false, r.address, item.Password); err != nil {
		t.Fatalf("submission with the app password: %v", err)
	}
	r.requireIMAPRefused(t, ctx, "the main password beside an app password", r.password)
	r.requireNotLogged(t, r.password, app.secret, item.Password)
}

// Removing a factor takes a grant from an authenticator or a passkey, checked
// by the mail server; never the password. The last factor stays while the
// domain requires one.
func TestSecondFactor_Integration_ManagingFactors(t *testing.T) {
	r := newFactorRig(t, true)
	p, app, _ := r.setUp(t)
	key := newAuthenticator(t)
	r.addPasskey(t, p, r.mustGrant(t, p, auth.ActionTwoFactorManage, auth.MethodAuthenticator, app.code(t)), "Laptop", key)
	list := r.listFactors(t, p)
	if !slices.Equal(types(list.Factors), []string{"totp", "passkey"}) {
		t.Fatalf("factors %v", types(list.Factors))
	}
	totpID, passkeyID := list.Factors[0].ID, list.Factors[1].ID
	remove := func(id, grant string) answer {
		return r.call(t, http.MethodDelete, api.FactorsPath+"/"+id, p.token, "", map[string]string{"grant": grant})
	}

	if a := remove(totpID, ""); a.status != http.StatusForbidden || a.errorCode() != "verification_required" {
		t.Fatalf("remove without a grant: %d %s", a.status, a.errorCode())
	}
	var methods struct {
		Methods []string `json:"methods"`
	}
	decode(t, "verify options", r.call(t, http.MethodGet, "/api/v1/auth/verify?action=two_factor_manage", p.token, "", nil), &methods)
	if !slices.Equal(methods.Methods, []string{"authenticator", "passkey"}) {
		t.Fatalf("methods for managing factors %v, want authenticator and passkey", methods.Methods)
	}
	if a := r.grant(t, p, auth.ActionTwoFactorManage, auth.MethodPassword, r.password); a.status != http.StatusUnprocessableEntity || a.errorCode() != "invalid_request" {
		t.Fatalf("verify managing factors with the password: %d %s", a.status, a.errorCode())
	}
	if a := r.grant(t, p, auth.ActionTwoFactorManage, auth.MethodAuthenticator, app.wrong(t)); a.status != http.StatusUnprocessableEntity || a.errorCode() != "invalid_code" {
		t.Fatalf("verify with a wrong code: %d %s", a.status, a.errorCode())
	}
	// Another action's grant doesn't do.
	if a := remove(totpID, r.mustGrant(t, p, auth.ActionAppPassword, auth.MethodPassword, r.password)); a.status != http.StatusForbidden {
		t.Fatalf("remove with an app password grant: %d %s", a.status, a.errorCode())
	}

	grant := r.passkeyGrant(t, p, auth.ActionTwoFactorManage, key)
	if a := remove(totpID, grant); a.status != http.StatusNoContent {
		t.Fatalf("remove the authenticator with a passkey's grant: %d %s", a.status, a.errorCode())
	}
	if a := remove(passkeyID, grant); a.status != http.StatusForbidden || a.errorCode() != "verification_required" {
		t.Fatalf("a grant used twice: %d %s", a.status, a.errorCode())
	}
	if a := remove(passkeyID, r.passkeyGrant(t, p, auth.ActionTwoFactorManage, key)); a.status != http.StatusConflict || a.errorCode() != "last_factor" {
		t.Fatalf("remove the last factor of a required domain: %d %s", a.status, a.errorCode())
	}
	if got := types(r.listFactors(t, p).Factors); !slices.Equal(got, []string{"passkey"}) {
		t.Fatalf("factors after the removals %v, want the passkey", got)
	}

	// Once the domain makes it optional, the last one goes too.
	if a := r.admin(t, http.MethodPut, "domains/"+r.domain+"/second-factor", map[string]bool{"required": false}); a.status != http.StatusNoContent {
		t.Fatalf("make the domain's factor optional: %d %s", a.status, a.errorCode())
	}
	if a := remove(passkeyID, r.passkeyGrant(t, p, auth.ActionTwoFactorManage, key)); a.status != http.StatusNoContent {
		t.Fatalf("remove the last factor of an optional domain: %d %s", a.status, a.errorCode())
	}
	if l := r.listFactors(t, p); len(l.Factors) != 0 || l.Required {
		t.Fatalf("after removing all: %v, required %v", types(l.Factors), l.Required)
	}
	r.requireNotLogged(t, r.password, app.secret)
}

// An authenticator a version before kept in Eigenpost's own tables moves to
// the mail server at the next sign-in, with its unused recovery codes: then
// the server lists it, Eigenpost's rows are gone, and the same app signs in.
func TestSecondFactor_Integration_MovesTheWebmailFactor(t *testing.T) {
	r := newFactorRig(t, false)
	ctx := context.Background()
	a, s := r.signIn(t, r.password)
	first := signedIn(t, "first sign-in", a, s)
	if s.SetupRequired {
		t.Fatal("setupRequired on a domain that doesn't require a factor")
	}

	// The rows as the version before wrote them: the sealed secret and the
	// hashes of ten codes, one of them used.
	secret, _, err := auth.GenerateTOTPSecret(r.address)
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := r.keyring.Seal([]byte(secret), auth.TOTPSecretColumn.AD(first.userID))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.pool.Exec(ctx, `INSERT INTO two_factor_credentials (user_id, totp_secret_encrypted) VALUES ($1, $2)`, first.userID, sealed); err != nil {
		t.Fatalf("seed the authenticator: %v", err)
	}
	codes, hashes, err := auth.GenerateRecoveryCodes()
	if err != nil {
		t.Fatal(err)
	}
	for i, h := range hashes {
		if _, err := r.pool.Exec(ctx, `INSERT INTO two_factor_recovery_codes (user_id, code_hash, consumed) VALUES ($1, $2, $3)`, first.userID, h, i == 0); err != nil {
			t.Fatalf("seed a recovery code: %v", err)
		}
	}
	app := &authApp{secret: secret}

	// Eigenpost asks for its own code this once.
	s = r.pending(t)
	if slices.Contains(s.Factors, "passkey") {
		t.Fatalf("Eigenpost's own factor offered %v", s.Factors)
	}
	a, done := r.complete(t, s.PendingLoginToken, map[string]any{"code": app.code(t)})
	p := signedIn(t, "Eigenpost's own code", a, done)

	list := r.listFactors(t, p)
	if !slices.Equal(types(list.Factors), []string{"totp"}) || list.RecoveryCodesLeft != 9 {
		t.Fatalf("the server's factors after the move: %v, %d recovery codes; want one authenticator and 9", types(list.Factors), list.RecoveryCodesLeft)
	}
	admin, err := r.bundled.mox.Factors(ctx, r.address)
	if err != nil {
		t.Fatalf("admin list: %v", err)
	}
	if len(admin) != 1 || admin[0].Type != "totp" {
		t.Fatalf("the administrator sees %d factors after the move", len(admin))
	}
	var credentials, recoveryRows int
	if err := r.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM two_factor_credentials WHERE user_id = $1),
			(SELECT count(*) FROM two_factor_recovery_codes WHERE user_id = $1)`, p.userID).Scan(&credentials, &recoveryRows); err != nil {
		t.Fatal(err)
	}
	if credentials != 0 || recoveryRows != 0 {
		t.Fatalf("Eigenpost still keeps %d authenticators and %d recovery codes after the move", credentials, recoveryRows)
	}

	// From now on the mail server asks, and the same app answers.
	s = r.pending(t)
	if a, _ := r.complete(t, s.PendingLoginToken, map[string]any{"code": codes[0]}); a.status != http.StatusUnauthorized {
		t.Fatalf("a recovery code used before the move: %d", a.status)
	}
	a, done = r.complete(t, s.PendingLoginToken, map[string]any{"code": app.code(t)})
	r.requireMail(t, "signed in with the moved authenticator", signedIn(t, "the moved authenticator", a, done))
	s = r.pending(t)
	a, done = r.complete(t, s.PendingLoginToken, map[string]any{"code": codes[1]})
	signedIn(t, "a moved recovery code", a, done)
	r.requireNotLogged(t, append([]string{r.password, secret}, codes...)...)
}

// An administrator's reset removes every factor and app password and ends
// the person's sessions, Eigenpost's and the mail server's; the domain's
// setting reads and saves through the admin routes.
func TestSecondFactor_Integration_AdminReset(t *testing.T) {
	r := newFactorRig(t, true)
	ctx, cancel := context.WithTimeout(context.Background(), factorCallLimit)
	defer cancel()
	_, app, _ := r.setUp(t)
	p := r.signInWithCode(t, app)
	accountID := r.primaryAccount(t, p.userID)
	a := r.call(t, http.MethodPost, "/api/v1/accounts/"+accountID+"/app-passwords", p.token, "", map[string]string{
		"grant": r.mustGrant(t, p, auth.ActionAppPassword, auth.MethodAuthenticator, app.code(t)), "name": "Phone", "scope": identity.ScopeMail,
	})
	if a.status != http.StatusCreated {
		t.Fatalf("create an app password: %d %s", a.status, a.errorCode())
	}
	var item appPasswordItem
	decode(t, "create an app password", a, &item)
	if err := r.imap().imapLogin(ctx, false, r.address, item.Password); err != nil {
		t.Fatalf("IMAP with the app password: %v", err)
	}

	a = r.admin(t, http.MethodGet, "mailboxes/"+r.address+"/factors", nil)
	if a.status != http.StatusOK {
		t.Fatalf("admin factors: %d %s", a.status, a.errorCode())
	}
	var listed []factorItem
	decode(t, "admin factors", a, &listed)
	if len(listed) != 1 || listed[0].Type != "totp" || listed[0].Name != "Phone" || listed[0].LastUsedAt == nil {
		t.Fatalf("admin factors: %d, want the used authenticator", len(listed))
	}
	if a := r.admin(t, http.MethodPost, "mailboxes/"+r.address+"/factors/reset", map[string]string{"confirm": "bob@example.org"}); a.status != http.StatusBadRequest || a.errorCode() != "confirm_mismatch" {
		t.Fatalf("reset with another address: %d %s", a.status, a.errorCode())
	}
	if a := r.admin(t, http.MethodPost, "mailboxes/"+r.address+"/factors/reset", map[string]string{"confirm": r.address}); a.status != http.StatusNoContent {
		t.Fatalf("reset: %d %s", a.status, a.errorCode())
	}

	if factors, err := r.bundled.mox.Factors(ctx, r.address); err != nil || len(factors) != 0 {
		t.Fatalf("factors after the reset: %d, %v", len(factors), err)
	}
	if passwords, err := r.bundled.mox.AppPasswords(ctx, r.address); err != nil || len(passwords) != 0 {
		t.Fatalf("app passwords after the reset: %d, %v", len(passwords), err)
	}
	r.requireIMAPRefused(t, ctx, "the app password after the reset", item.Password)
	if a := r.session(t, &p); a.status != http.StatusUnauthorized {
		t.Fatalf("Eigenpost's session after the reset: %d", a.status)
	}
	r.tokens.Forget(accountID)
	if _, err := r.tokens.Token(ctx, p.userID, accountID); !errors.Is(err, identity.ErrInvalidGrant) {
		t.Fatalf("renewing the mail server's session after the reset: %v, want refused", err)
	}
	// Signing in again starts at the setup.
	a, s := r.signIn(t, r.password)
	signedIn(t, "sign in after the reset", a, s)
	if !s.SetupRequired {
		t.Fatal("sign in after the reset: setupRequired not set")
	}

	t.Run("domain setting", func(t *testing.T) {
		path := "domains/" + r.domain + "/second-factor"
		read := func() bool {
			t.Helper()
			a := r.admin(t, http.MethodGet, path, nil)
			if a.status != http.StatusOK {
				t.Fatalf("read the setting: %d %s", a.status, a.errorCode())
			}
			var v struct {
				Required *bool `json:"required"`
			}
			decode(t, "read the setting", a, &v)
			if v.Required == nil {
				t.Fatal("read the setting: no required")
			}
			return *v.Required
		}
		if !read() {
			t.Fatal("a required domain reads as optional")
		}
		if a := r.admin(t, http.MethodPut, path, map[string]any{}); a.status != http.StatusBadRequest || a.errorCode() != "invalid_request" {
			t.Fatalf("save without required: %d %s", a.status, a.errorCode())
		}
		for _, want := range []bool{false, true} {
			if a := r.admin(t, http.MethodPut, path, map[string]bool{"required": want}); a.status != http.StatusNoContent {
				t.Fatalf("save required %v: %d %s", want, a.status, a.errorCode())
			}
			if got := read(); got != want {
				t.Fatalf("saved required %v, read %v", want, got)
			}
			conf, err := r.bundled.mox.DomainConfig(ctx, r.domain)
			if err != nil || conf.SecondFactorRequired != want {
				t.Fatalf("the mail server's setting after saving %v: %v, %v", want, conf.SecondFactorRequired, err)
			}
		}
	})
	r.requireNotLogged(t, r.password, app.secret, item.Password)
}
