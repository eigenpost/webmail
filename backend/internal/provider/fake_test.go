package provider

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/config"
	"golang.org/x/oauth2"
)

// fakeProvider is a token endpoint in the test process: it issues tokens
// for one code and one refresh token, and can rotate, refuse or fail.
type fakeProvider struct {
	t   *testing.T
	srv *httptest.Server

	mu sync.Mutex
	// code, verifier and redirect are what the code exchange must carry.
	code, verifier, redirect string
	// claims go into the ID token; scope is the granted scopes ("" leaves
	// the field out).
	claims map[string]any
	scope  string
	// refresh is the grant renewals must present; rotate makes each
	// renewal hand out a new one.
	refresh string
	rotate  bool
	// noRefresh leaves the refresh token out of the code exchange.
	noRefresh bool
	// status, when set, answers every request with it and errorCode.
	status    int
	errorCode string
	renewals  int
	issued    int
}

const (
	testClientID     = "client-id.example.com"
	testClientSecret = "client-secret-value"
)

func newFakeProvider(t *testing.T) *fakeProvider {
	t.Helper()
	f := &fakeProvider{t: t, code: "the-code", redirect: "https://mail.example.com/api/v1/auth/providers/google/callback", refresh: "refresh-1"}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

// provider builds name's Provider against this endpoint.
func (f *fakeProvider) provider(t *testing.T, name string) *Provider {
	t.Helper()
	p, err := New(config.Provider{Name: name, ClientID: testClientID, ClientSecret: testClientSecret, Tenant: "common"},
		WithEndpoint(f.srv.URL+"/authorize", f.srv.URL+"/token"), WithHTTPClient(f.srv.Client()))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func (f *fakeProvider) idToken() string {
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256","typ":"JWT"}`))
	claims := map[string]any{"aud": testClientID}
	for k, v := range f.claims {
		claims[k] = v
	}
	body, err := json.Marshal(claims)
	if err != nil {
		f.t.Errorf("ID token claims: %v", err)
	}
	return header + "." + base64.RawURLEncoding.EncodeToString(body) + ".c2lnbmF0dXJl"
}

func (f *fakeProvider) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	refuse := func(status int, code string) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		if err := json.NewEncoder(w).Encode(map[string]string{"error": code, "error_description": "description with refresh-1 in it"}); err != nil {
			f.t.Error(err)
		}
	}
	if r.URL.Path != "/token" || r.ParseForm() != nil {
		refuse(http.StatusNotFound, "not_found")
		return
	}
	if f.status != 0 {
		refuse(f.status, f.errorCode)
		return
	}
	if r.PostForm.Get("client_id") != testClientID || r.PostForm.Get("client_secret") != testClientSecret {
		refuse(http.StatusUnauthorized, "invalid_client")
		return
	}
	answer := map[string]any{"token_type": "Bearer", "expires_in": 3600}
	f.issued++
	switch r.PostForm.Get("grant_type") {
	case "authorization_code":
		if r.PostForm.Get("code") != f.code || r.PostForm.Get("code_verifier") != f.verifier || r.PostForm.Get("redirect_uri") != f.redirect {
			refuse(http.StatusBadRequest, "invalid_grant")
			return
		}
		answer["access_token"] = "access-from-code"
		if !f.noRefresh {
			answer["refresh_token"] = f.refresh
		}
		answer["id_token"] = f.idToken()
	case "refresh_token":
		if r.PostForm.Get("refresh_token") != f.refresh {
			refuse(http.StatusBadRequest, "invalid_grant")
			return
		}
		f.renewals++
		answer["access_token"] = "access-" + string(rune('0'+f.renewals))
		if f.rotate {
			f.refresh = "refresh-" + string(rune('1'+f.renewals))
			answer["refresh_token"] = f.refresh
		}
	default:
		refuse(http.StatusBadRequest, "unsupported_grant_type")
		return
	}
	if f.scope != "" {
		answer["scope"] = f.scope
	}
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(answer); err != nil {
		f.t.Error(err)
	}
}

// verifierFor sets the verifier the exchange must carry and returns it.
func (f *fakeProvider) verifierFor() string {
	v := oauth2.GenerateVerifier()
	f.mu.Lock()
	f.verifier = v
	f.mu.Unlock()
	return v
}
