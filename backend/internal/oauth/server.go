// Package oauth makes Eigenpost the authorization server for its own /mcp: a web assistant signs
// the person in, the person picks accounts and a permission on the app's consent page, and the
// assistant gets a connection secret like one made in Settings. There are no refresh tokens and
// no other kind of token.
package oauth

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/discovery"
)

const (
	// maxBodyBytes bounds a registration, consent or token body.
	maxBodyBytes = 64 << 10
	// registrationsPerMinute is how many registrations one client address may make a minute.
	registrationsPerMinute = 10
	// consentPath is the app's page that asks the person.
	consentPath = "/assistants/consent"
)

// pkcePattern is a PKCE verifier: 43 to 128 unreserved characters. An S256 challenge is the
// 43-character base64url of a SHA-256.
var (
	verifierPattern  = regexp.MustCompile(`^[A-Za-z0-9._~-]{43,128}$`)
	challengePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)
)

// Connections makes and revokes assistant connections. *auth.Assistants implements it.
type Connections interface {
	Create(ctx context.Context, userID string, req auth.NewAssistant) (auth.AssistantConnection, string, error)
	Revoke(ctx context.Context, userID, id string) (auth.AssistantConnection, error)
}

// People reads the signed-in person and their accounts. auth.Service implements it.
type People interface {
	GetUser(ctx context.Context, userID string) (auth.User, error)
	ListAccounts(ctx context.Context, userID string) ([]auth.AccountSummary, error)
}

var (
	_ People      = (auth.Service)(nil)
	_ Connections = (*auth.Assistants)(nil)
)

// Options are what New needs.
type Options struct {
	// Site returns the public origin a request was made at, such as https://mail.example.com:
	// the issuer, and with /mcp the only resource its tokens are for. One install serves several
	// webmail addresses, so it is read per request; it must come from the configured addresses,
	// never from the raw Host header. "" means no webmail is served there.
	Site func(r *http.Request) string
	// Config holds the assistants switch and lists.
	Config *config.Config
	// BrandForHost names the brand in the metadata, from the brands in the admin app.
	// Nil reads only the file's.
	BrandForHost func(host string) *config.Brand
	// Connections makes the connection an approval stands for.
	Connections Connections
	// People reads the person behind a consent request: their stored sign-in address, which
	// the assistants lists match, and their accounts.
	People People
	// Clients keeps registered clients.
	Clients ClientStore
	// User returns the signed-in person of a consent request, set by the app's session check;
	// only its ID is used.
	User func(ctx context.Context) (auth.User, bool)
	// ClientIP returns the address a request came from, behind the trusted proxies.
	ClientIP func(r *http.Request) netip.Addr
	// Dial fetches client metadata documents; nil is the guarded dialer, which refuses private
	// and loopback addresses. Anything else must refuse them too.
	Dial DialFunc
	// Logger defaults to slog.Default().
	Logger *slog.Logger
}

// Server answers the sign-in endpoints and the consent page's.
type Server struct {
	site        func(r *http.Request) string
	cfg         *config.Config
	brandFor    func(host string) *config.Brand
	connections Connections
	people      People
	clients     ClientStore
	user        func(ctx context.Context) (auth.User, bool)
	clientIP    func(r *http.Request) netip.Addr
	logger      *slog.Logger

	docs     *documents
	requests *requests
	codes    *codes
	limiter  *auth.Limiter
}

// New returns a Server for opts.
func New(opts Options) (*Server, error) {
	if opts.Site == nil || opts.Config == nil || opts.Connections == nil || opts.People == nil || opts.Clients == nil ||
		opts.User == nil || opts.ClientIP == nil {
		return nil, errors.New("oauth: Site, Config, Connections, People, Clients, User and ClientIP are required")
	}
	dial := opts.Dial
	if dial == nil {
		dial = discovery.NewSafeDialer(nil).DialContext
	}
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	brandFor := opts.BrandForHost
	if brandFor == nil {
		brandFor = opts.Config.BrandForHost
	}
	return &Server{
		site:        opts.Site,
		cfg:         opts.Config,
		brandFor:    brandFor,
		connections: opts.Connections,
		people:      opts.People,
		clients:     opts.Clients,
		user:        opts.User,
		clientIP:    opts.ClientIP,
		logger:      logger,
		docs:        newDocuments(dial, time.Now),
		requests:    newRequests(time.Now),
		codes:       newCodes(time.Now),
		limiter:     auth.NewLimiter(config.Limit{Attempts: registrationsPerMinute, Window: time.Minute}),
	}, nil
}

// cleanSite accepts an http or https origin, without a path, query or fragment; a trailing
// slash is dropped.
func cleanSite(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSuffix(raw, "/"))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil ||
		u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("oauth: site %q is not an origin such as https://mail.example.com", raw)
	}
	return u.Scheme + "://" + u.Host, nil
}

// siteKey holds the origin a public request was made at, checked once by Handler.
type siteKey struct{}

// siteOf returns the origin Handler checked for r.
func siteOf(r *http.Request) string {
	site, _ := r.Context().Value(siteKey{}).(string)
	return site
}

// originOf returns the origin r was made at, checked, and false when no webmail is served there.
func (s *Server) originOf(r *http.Request) (string, bool) {
	raw := s.site(r)
	if raw == "" {
		return "", false
	}
	site, err := cleanSite(raw)
	if err != nil {
		s.logger.Error("oauth: site of a request is not an origin", "error", err)
		return "", false
	}
	return site, true
}

// ResourceMetadataURL is where /mcp's 401 points the client, at the origin r was made at; ""
// when no webmail is served there.
func (s *Server) ResourceMetadataURL(r *http.Request) string {
	site, ok := s.originOf(r)
	if !ok {
		return ""
	}
	return site + "/.well-known/oauth-protected-resource"
}

// Handler serves the public endpoints: the metadata documents, registration, authorize and
// token. All of them answer 404 when the operator turned assistants off for everyone, or when
// the request's origin is not a webmail address.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/oauth-protected-resource", s.protectedResource)
	mux.HandleFunc("GET /.well-known/oauth-protected-resource/mcp", s.protectedResource)
	mux.HandleFunc("GET /.well-known/oauth-authorization-server", s.authorizationServer)
	mux.HandleFunc("POST /oauth/register", s.register)
	mux.HandleFunc("GET /oauth/authorize", s.authorize)
	mux.HandleFunc("POST /oauth/token", s.token)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		site, ok := s.originOf(r)
		if !s.cfg.Assistants().Enabled || !ok {
			http.NotFound(w, r)
			return
		}
		mux.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), siteKey{}, site)))
	})
}

// ConsentHandler serves the consent page's endpoints under /api/v1/oauth/requests/. It must run
// behind the app's session check, which sets the person Options.User reads.
func (s *Server) ConsentHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/oauth/requests/{id}", s.consentRequest)
	mux.HandleFunc("POST /api/v1/oauth/requests/{id}/approve", s.approve)
	mux.HandleFunc("POST /api/v1/oauth/requests/{id}/deny", s.deny)
	return mux
}

func (s *Server) protectedResource(w http.ResponseWriter, r *http.Request) {
	site := siteOf(r)
	s.writeJSON(w, http.StatusOK, map[string]any{
		"resource":                 site + "/mcp",
		"authorization_servers":    []string{site},
		"bearer_methods_supported": []string{"header"},
		"resource_name":            s.brandName(site),
	})
}

func (s *Server) authorizationServer(w http.ResponseWriter, r *http.Request) {
	site := siteOf(r)
	s.writeJSON(w, http.StatusOK, map[string]any{
		"issuer":                                         site,
		"authorization_endpoint":                         site + "/oauth/authorize",
		"token_endpoint":                                 site + "/oauth/token",
		"registration_endpoint":                          site + "/oauth/register",
		"response_types_supported":                       []string{"code"},
		"grant_types_supported":                          []string{"authorization_code"},
		"code_challenge_methods_supported":               []string{"S256"},
		"token_endpoint_auth_methods_supported":          []string{"none"},
		"client_id_metadata_document_supported":          true,
		"authorization_response_iss_parameter_supported": true,
	})
}

// brandName is the brand of the site's own host, else Eigenpost.
func (s *Server) brandName(site string) string {
	host := strings.TrimPrefix(strings.TrimPrefix(site, "https://"), "http://")
	if b := s.brandFor(host); b != nil && b.Name != "" {
		return b.Name
	}
	return "Eigenpost"
}

// register is dynamic client registration, for clients without a metadata document.
func (s *Server) register(w http.ResponseWriter, r *http.Request) {
	if _, wait, ok := s.limiter.Acquire(s.clientIP(r).String()); !ok {
		w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(wait.Seconds()))))
		s.oauthError(w, http.StatusTooManyRequests, "too_many_attempts", "too many registrations, try again later")
		return
	}
	var body struct {
		ClientName   string   `json:"client_name"`
		RedirectURIs []string `json:"redirect_uris"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes)).Decode(&body); err != nil {
		s.oauthError(w, http.StatusBadRequest, "invalid_client_metadata", "the body is not a JSON client registration")
		return
	}
	name, redirects, err := cleanClientMetadata(body.ClientName, body.RedirectURIs)
	if errors.Is(err, errInvalidRedirectURI) {
		s.oauthError(w, http.StatusBadRequest, "invalid_redirect_uri", "redirect URIs must be https, or http on localhost, 127.0.0.1 or [::1]")
		return
	}
	if err != nil {
		s.oauthError(w, http.StatusBadRequest, "invalid_client_metadata", "client_name and redirect_uris are required")
		return
	}
	id, err := newClientID()
	if err != nil {
		s.serverError(w, "register client", err)
		return
	}
	c, err := s.clients.CreateClient(r.Context(), Client{ID: id, Name: name, RedirectURIs: redirects})
	if err != nil {
		s.serverError(w, "register client", err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	s.writeJSON(w, http.StatusCreated, map[string]any{
		"client_id":                  c.ID,
		"client_name":                c.Name,
		"redirect_uris":              c.RedirectURIs,
		"token_endpoint_auth_method": "none",
	})
}

// resolveClient finds a client by its id: a metadata document, or a registration.
func (s *Server) resolveClient(ctx context.Context, id string) (Client, error) {
	if isDocumentID(id) {
		return s.docs.get(ctx, id)
	}
	if id == "" || len(id) > maxClientIDLen {
		return Client{}, ErrClientNotFound
	}
	return s.clients.GetClient(ctx, id)
}

// single returns the one value of name; a parameter given twice is not valid.
func single(v url.Values, name string) (string, bool) {
	switch vs := v[name]; len(vs) {
	case 0:
		return "", true
	case 1:
		return vs[0], true
	default:
		return "", false
	}
}

func (s *Server) authorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	clientID, ok := single(q, "client_id")
	if !ok || clientID == "" {
		s.errorPage(w, http.StatusBadRequest)
		return
	}
	client, err := s.resolveClient(r.Context(), clientID)
	if err != nil {
		if errors.Is(err, ErrClientNotFound) {
			s.logger.Info("oauth: authorize: unknown client", "error", err)
			s.errorPage(w, http.StatusBadRequest)
			return
		}
		s.logger.Error("oauth: authorize: client lookup failed", "error", err)
		s.errorPage(w, http.StatusInternalServerError)
		return
	}
	redirectURI, ok := single(q, "redirect_uri")
	if !ok || !redirectAllowed(client.RedirectURIs, redirectURI) {
		s.errorPage(w, http.StatusBadRequest)
		return
	}

	// From here the client is known and so is where it wants answers: problems go back to it.
	site := siteOf(r)
	state, stateOK := single(q, "state")
	fail := func(code string) {
		http.Redirect(w, r, withParams(redirectURI, "error", code, "state", state, "iss", site), http.StatusFound)
	}
	responseType, rtOK := single(q, "response_type")
	challenge, chOK := single(q, "code_challenge")
	method, mOK := single(q, "code_challenge_method")
	resource, resOK := single(q, "resource")
	switch {
	case !stateOK || !rtOK || !chOK || !mOK || !resOK:
		fail("invalid_request")
	case responseType == "":
		fail("invalid_request")
	case responseType != "code":
		fail("unsupported_response_type")
	case method != "S256" || !challengePattern.MatchString(challenge):
		fail("invalid_request")
	case resource != site+"/mcp":
		fail("invalid_request")
	default:
		id, err := s.requests.add(pendingRequest{
			issuer: site, client: client, redirectURI: redirectURI, state: state, challenge: challenge, resource: resource,
		})
		if err != nil {
			s.logger.Error("oauth: authorize: keep request failed", "error", err)
			fail("server_error")
			return
		}
		http.Redirect(w, r, consentPath+"?request="+url.QueryEscape(id), http.StatusFound)
	}
}

// withParams adds the non-empty pairs to raw's query, keeping what it has.
func withParams(raw string, pairs ...string) string {
	u, err := url.Parse(raw)
	if err != nil {
		// Only checked redirect URIs get here, and those parse.
		return raw
	}
	q := u.Query()
	for i := 0; i+1 < len(pairs); i += 2 {
		if pairs[i+1] != "" {
			q.Set(pairs[i], pairs[i+1])
		}
	}
	u.RawQuery = q.Encode()
	return u.String()
}

// errorPage answers a request that can't be sent back to a client: its client or redirect URI
// isn't one Eigenpost knows, so redirecting would send the person somewhere unchecked.
func (s *Server) errorPage(w http.ResponseWriter, status int) {
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Security-Policy", "default-src 'none'")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if _, err := fmt.Fprint(w, errorPageHTML); err != nil {
		s.logger.Warn("oauth: writing error page failed", "error", err)
	}
}

const errorPageHTML = `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>Sign-in request not valid</title></head>
<body><h1>Sign-in request not valid</h1></body></html>
`

// consentUser is the signed-in person of a consent request, if assistants are theirs to use;
// otherwise the answer is written. The session carries only the person's ID, so the stored
// person is read for the address the assistants lists match.
func (s *Server) consentUser(w http.ResponseWriter, r *http.Request) (auth.User, bool) {
	signedIn, ok := s.user(r.Context())
	if !ok {
		s.apiError(w, http.StatusUnauthorized, "unauthenticated", "sign in first")
		return auth.User{}, false
	}
	user, err := s.people.GetUser(r.Context(), signedIn.ID)
	if err != nil {
		s.apiServerError(w, "read user", err)
		return auth.User{}, false
	}
	if !s.cfg.AssistantsAllowed(user.SignInSubject()) {
		s.apiError(w, http.StatusNotFound, "assistants_off", "assistants are turned off")
		return auth.User{}, false
	}
	return user, true
}

func (s *Server) consentRequest(w http.ResponseWriter, r *http.Request) {
	user, ok := s.consentUser(w, r)
	if !ok {
		return
	}
	p, ok := s.requests.get(r.PathValue("id"))
	if !ok {
		s.apiError(w, http.StatusNotFound, "request_expired", "the sign-in request has expired")
		return
	}
	summaries, err := s.people.ListAccounts(r.Context(), user.ID)
	if err != nil {
		s.apiServerError(w, "list accounts", err)
		return
	}
	type account struct {
		ID      string `json:"id"`
		Address string `json:"address"`
	}
	accounts := make([]account, 0, len(summaries))
	for _, a := range summaries {
		accounts = append(accounts, account{ID: a.ID, Address: accountAddress(user, a)})
	}
	uri := ""
	if p.client.Document {
		uri = p.client.ID
	}
	redirectHost := ""
	if u, err := url.Parse(p.redirectURI); err == nil {
		redirectHost = u.Host
	}
	s.writeJSON(w, http.StatusOK, map[string]any{
		"client":   map[string]string{"name": p.client.Name, "uri": uri, "redirectHost": redirectHost},
		"accounts": accounts,
	})
}

// accountAddress is how an account is named: the sign-in address for the primary account, else
// its IMAP username, which is usually the address.
func accountAddress(user auth.User, a auth.AccountSummary) string {
	if a.IsPrimary && user.SignInAddress != nil {
		if addr, err := config.NormalizeAddress(*user.SignInAddress); err == nil {
			return addr
		}
	}
	if addr, err := config.NormalizeAddress(a.IMAPUsername); err == nil {
		return addr
	}
	return a.IMAPUsername
}

// connectionName is the client's name cut to what a connection name may be.
func connectionName(name string) string {
	name = strings.TrimSpace(name)
	if utf8.RuneCountInString(name) <= auth.MaxAssistantName {
		return name
	}
	return strings.TrimSpace(string([]rune(name)[:auth.MaxAssistantName]))
}

func (s *Server) approve(w http.ResponseWriter, r *http.Request) {
	user, ok := s.consentUser(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	p, ok := s.requests.get(id)
	if !ok {
		s.apiError(w, http.StatusNotFound, "request_expired", "the sign-in request has expired")
		return
	}
	var body struct {
		AccountIDs []string                 `json:"accountIds"`
		Permission auth.AssistantPermission `json:"permission"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes)).Decode(&body); err != nil {
		s.apiError(w, http.StatusBadRequest, "bad_request", "the body is not valid JSON")
		return
	}
	conn, secret, err := s.connections.Create(r.Context(), user.ID, auth.NewAssistant{
		Name:       connectionName(p.client.Name),
		Permission: body.Permission,
		AccountIDs: body.AccountIDs,
		Origin:     auth.AssistantOriginSignIn,
		ClientID:   p.client.ID,
	})
	switch {
	case errors.Is(err, auth.ErrInvalidAssistantAccounts):
		s.apiError(w, http.StatusBadRequest, "invalid_accounts", "choose at least one of your accounts")
		return
	case errors.Is(err, auth.ErrInvalidAssistantPermission):
		s.apiError(w, http.StatusBadRequest, "invalid_permission", "permission must be read or draft")
		return
	case err != nil:
		s.apiServerError(w, "create connection", err)
		return
	}
	// The request is answered once: a second approval racing this one loses, and the
	// connection it made is revoked so it doesn't linger unreachable.
	if _, ok := s.requests.take(id); !ok {
		s.revoke(r.Context(), user.ID, conn.ID, "request answered twice")
		s.apiError(w, http.StatusNotFound, "request_expired", "the sign-in request has expired")
		return
	}
	code, orphans, err := s.codes.add(issuedCode{
		issuer: p.issuer, clientID: p.client.ID, redirectURI: p.redirectURI, challenge: p.challenge, resource: p.resource,
		userID: user.ID, connectionID: conn.ID, secret: secret,
	})
	s.revokeOrphans(r.Context(), orphans)
	if err != nil {
		s.revoke(r.Context(), user.ID, conn.ID, "no code issued")
		s.apiServerError(w, "issue code", err)
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]string{
		"redirect": withParams(p.redirectURI, "code", code, "state", p.state, "iss", p.issuer),
	})
}

func (s *Server) deny(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.consentUser(w, r); !ok {
		return
	}
	p, ok := s.requests.take(r.PathValue("id"))
	if !ok {
		s.apiError(w, http.StatusNotFound, "request_expired", "the sign-in request has expired")
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]string{
		"redirect": withParams(p.redirectURI, "error", "access_denied", "state", p.state, "iss", p.issuer),
	})
}

func (s *Server) token(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("Pragma", "no-cache")
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	if err := r.ParseForm(); err != nil {
		s.oauthError(w, http.StatusBadRequest, "invalid_request", "the body is not a form")
		return
	}
	s.revokeOrphans(r.Context(), s.codes.prune())
	f := r.PostForm
	grantType, ok1 := single(f, "grant_type")
	code, ok2 := single(f, "code")
	redirectURI, ok3 := single(f, "redirect_uri")
	clientID, ok4 := single(f, "client_id")
	verifier, ok5 := single(f, "code_verifier")
	resource, ok6 := single(f, "resource")
	switch {
	case !ok1 || !ok2 || !ok3 || !ok4 || !ok5 || !ok6 || grantType == "":
		s.oauthError(w, http.StatusBadRequest, "invalid_request", "a parameter is missing or repeated")
		return
	case grantType != "authorization_code":
		s.oauthError(w, http.StatusBadRequest, "unsupported_grant_type", "only authorization_code is supported")
		return
	case code == "" || redirectURI == "" || clientID == "" || verifier == "" || resource == "":
		s.oauthError(w, http.StatusBadRequest, "invalid_request", "code, redirect_uri, client_id, code_verifier and resource are required")
		return
	}

	ic, result := s.codes.redeem(code)
	switch result {
	case codeUnknown:
		s.oauthError(w, http.StatusBadRequest, "invalid_grant", "the code is not valid")
		return
	case codeReused:
		// Someone else may hold the secret the first use handed out: take it back.
		s.revoke(r.Context(), ic.userID, ic.connectionID, "code used twice")
		s.oauthError(w, http.StatusBadRequest, "invalid_grant", "the code is not valid")
		return
	case codeExpired:
		s.revoke(r.Context(), ic.userID, ic.connectionID, "code expired")
		s.oauthError(w, http.StatusBadRequest, "invalid_grant", "the code is not valid")
		return
	}
	// A code is only good at the origin it was made at, which is also its issuer.
	if ic.issuer != siteOf(r) || ic.clientID != clientID || ic.redirectURI != redirectURI || ic.resource != resource ||
		!verifierMatches(verifier, ic.challenge) {
		// The code is used up, so nothing can ever reach its connection.
		s.revoke(r.Context(), ic.userID, ic.connectionID, "code exchange refused")
		s.oauthError(w, http.StatusBadRequest, "invalid_grant", "the code is not valid")
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]string{"access_token": ic.secret, "token_type": "Bearer"})
}

// verifierMatches checks a PKCE verifier against its S256 challenge.
func verifierMatches(verifier, challenge string) bool {
	if !verifierPattern.MatchString(verifier) {
		return false
	}
	sum := sha256.Sum256([]byte(verifier))
	got := base64.RawURLEncoding.EncodeToString(sum[:])
	return subtle.ConstantTimeCompare([]byte(got), []byte(challenge)) == 1
}

// revoke revokes a connection nobody may use, logging a failure: the person still sees it in
// Settings and can revoke it there.
func (s *Server) revoke(ctx context.Context, userID, connectionID, why string) {
	if _, err := s.connections.Revoke(ctx, userID, connectionID); err != nil {
		s.logger.Error("oauth: revoke connection failed", "connection", connectionID, "reason", why, "error", err)
		return
	}
	s.logger.Info("oauth: connection revoked", "connection", connectionID, "reason", why)
}

// revokeOrphans revokes the connections of codes that expired unexchanged.
func (s *Server) revokeOrphans(ctx context.Context, orphans []issuedCode) {
	for _, o := range orphans {
		s.revoke(ctx, o.userID, o.connectionID, "code expired")
	}
}

func (s *Server) writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		s.logger.Warn("oauth: writing JSON response failed", "status", status, "error", err)
	}
}

// oauthError is an OAuth error answer.
func (s *Server) oauthError(w http.ResponseWriter, status int, code, description string) {
	s.writeJSON(w, status, map[string]string{"error": code, "error_description": description})
}

func (s *Server) serverError(w http.ResponseWriter, what string, err error) {
	s.logger.Error("oauth: "+what+" failed", "error", err)
	s.oauthError(w, http.StatusInternalServerError, "server_error", "something went wrong")
}

// apiError is an error in the app's own shape, for the consent page.
func (s *Server) apiError(w http.ResponseWriter, status int, code, message string) {
	s.writeJSON(w, status, map[string]string{"error": code, "message": message})
}

func (s *Server) apiServerError(w http.ResponseWriter, what string, err error) {
	s.logger.Error("oauth: "+what+" failed", "error", err)
	s.apiError(w, http.StatusInternalServerError, "internal_error", "something went wrong")
}
