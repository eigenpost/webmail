package provider

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/imap"
	"golang.org/x/oauth2"
)

func TestNewFixedSettings(t *testing.T) {
	g, err := New(config.Provider{Name: Google, ClientID: "id", ClientSecret: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	if m := g.Mail(); m.IMAP != (Endpoint{"imap.gmail.com", 993, imap.TLSModeTLS}) || m.SMTP != (Endpoint{"smtp.gmail.com", 465, imap.TLSModeTLS}) {
		t.Errorf("google mail = %+v", m)
	}
	m, err := New(config.Provider{Name: Microsoft, ClientID: "id", ClientSecret: "secret", Tenant: "organizations"})
	if err != nil {
		t.Fatal(err)
	}
	if mail := m.Mail(); mail.IMAP != (Endpoint{"outlook.office365.com", 993, imap.TLSModeTLS}) || mail.SMTP != (Endpoint{"smtp.office365.com", 587, imap.TLSModeStartTLS}) {
		t.Errorf("microsoft mail = %+v", mail)
	}
	u, err := url.Parse(m.AuthCodeURL("s", NewVerifier(), "n", "", "https://mail.example.com/cb"))
	if err != nil {
		t.Fatal(err)
	}
	if u.Host != "login.microsoftonline.com" || u.Path != "/organizations/oauth2/v2.0/authorize" {
		t.Errorf("microsoft authorize = %s", u)
	}
	if got := u.Query().Get("scope"); got != "openid email offline_access https://outlook.office.com/IMAP.AccessAsUser.All https://outlook.office.com/SMTP.Send" {
		t.Errorf("microsoft scope = %q", got)
	}
	if _, err := New(config.Provider{Name: "yahoo", ClientID: "id", ClientSecret: "secret"}); err == nil {
		t.Error("an unknown provider was built")
	}
	if _, err := New(config.Provider{Name: Google, ClientID: "id"}); err == nil {
		t.Error("a provider without a secret was built")
	}
}

func TestAuthCodeURL(t *testing.T) {
	g, err := New(config.Provider{Name: Google, ClientID: "id", ClientSecret: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	verifier := NewVerifier()
	u, err := url.Parse(g.AuthCodeURL("state-1", verifier, "nonce-1", "alice@example.com", "https://mail.example.com/cb"))
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	for key, want := range map[string]string{
		"client_id": "id", "response_type": "code", "state": "state-1", "nonce": "nonce-1",
		"login_hint": "alice@example.com", "redirect_uri": "https://mail.example.com/cb",
		"code_challenge": oauth2.S256ChallengeFromVerifier(verifier), "code_challenge_method": "S256",
		"access_type": "offline", "scope": "openid email https://mail.google.com/ https://www.googleapis.com/auth/calendar",
	} {
		if got := q.Get(key); got != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}
	if q.Has("prompt") || q.Has("code_verifier") || strings.Contains(u.String(), "secret") {
		t.Errorf("address carries more than it should: %s", u)
	}
	forced, err := url.Parse(g.AuthCodeURL("s", verifier, "n", "", "https://mail.example.com/cb", ForceConsent()))
	if err != nil {
		t.Fatal(err)
	}
	if forced.Query().Get("prompt") != "consent" || forced.Query().Has("login_hint") {
		t.Errorf("forced consent address = %s", forced)
	}
}

func TestExchange(t *testing.T) {
	googleScope := "openid https://mail.google.com/ https://www.googleapis.com/auth/userinfo.email"
	microsoftScope := "https://outlook.office.com/IMAP.AccessAsUser.All https://outlook.office.com/SMTP.Send"
	for _, tc := range []struct {
		name      string
		provider  string
		claims    map[string]any
		scope     string
		noRefresh bool
		want      string
		wantErr   error
	}{
		{name: "google", provider: Google, claims: map[string]any{"email": "Alice@Gmail.com", "email_verified": true, "nonce": "n1", "aud": testClientID}, scope: googleScope, want: "alice@gmail.com"},
		{name: "google verified as a string", provider: Google, claims: map[string]any{"email": "alice@example.com", "email_verified": "true", "nonce": "n1"}, want: "alice@example.com"},
		{name: "google unverified", provider: Google, claims: map[string]any{"email": "alice@example.com", "email_verified": false, "nonce": "n1"}, wantErr: ErrIdentity},
		{name: "google without verification", provider: Google, claims: map[string]any{"email": "alice@example.com", "nonce": "n1"}, wantErr: ErrIdentity},
		{name: "google without mail access", provider: Google, claims: map[string]any{"email": "alice@gmail.com", "email_verified": true, "nonce": "n1"}, scope: "openid email", wantErr: ErrScopeMissing},
		{name: "google again without a new grant", provider: Google, claims: map[string]any{"email": "alice@gmail.com", "email_verified": true, "nonce": "n1"}, noRefresh: true, want: "alice@gmail.com"},
		{name: "wrong nonce", provider: Google, claims: map[string]any{"email": "alice@gmail.com", "email_verified": true, "nonce": "other"}, wantErr: ErrIdentity},
		{name: "microsoft email", provider: Microsoft, claims: map[string]any{"email": "bob@example.org", "preferred_username": "other@example.org", "nonce": "n1"}, scope: microsoftScope, want: "bob@example.org"},
		{name: "microsoft preferred username", provider: Microsoft, claims: map[string]any{"preferred_username": "Bob@Example.org", "nonce": "n1"}, scope: "IMAP.AccessAsUser.All SMTP.Send offline_access", want: "bob@example.org"},
		{name: "microsoft without SMTP", provider: Microsoft, claims: map[string]any{"email": "bob@example.org", "nonce": "n1"}, scope: "https://outlook.office.com/IMAP.AccessAsUser.All", wantErr: ErrScopeMissing},
		{name: "another client's token", provider: Google, claims: map[string]any{"email": "alice@gmail.com", "email_verified": true, "nonce": "n1", "aud": "other-client.example.com"}, wantErr: ErrIdentity},
		{name: "audience as a list", provider: Microsoft, claims: map[string]any{"email": "bob@example.org", "nonce": "n1", "aud": []string{"other", testClientID}}, want: "bob@example.org"},
		{name: "no audience", provider: Microsoft, claims: map[string]any{"email": "bob@example.org", "nonce": "n1", "aud": nil}, wantErr: ErrIdentity},
		{name: "microsoft without an address", provider: Microsoft, claims: map[string]any{"preferred_username": "bob", "nonce": "n1"}, wantErr: ErrIdentity},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeProvider(t)
			f.claims, f.scope, f.noRefresh = tc.claims, tc.scope, tc.noRefresh
			p := f.provider(t, tc.provider)
			grant, err := p.Exchange(context.Background(), "the-code", f.verifierFor(), "n1", f.redirect)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("Exchange: %v, want %v", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("Exchange: %v", err)
			}
			wantRefresh := "refresh-1"
			if tc.noRefresh {
				wantRefresh = ""
			}
			if grant.Address != tc.want || grant.RefreshToken != wantRefresh || grant.AccessToken != "access-from-code" || time.Until(grant.Expiry) < 50*time.Minute {
				t.Fatalf("grant = %+v", grant)
			}
		})
	}
}

func TestExchangeRefusals(t *testing.T) {
	f := newFakeProvider(t)
	f.claims = map[string]any{"email": "alice@gmail.com", "email_verified": true, "nonce": "n1"}
	p := f.provider(t, Google)
	ctx := context.Background()

	if _, err := p.Exchange(ctx, "used-code", f.verifierFor(), "n1", f.redirect); !errors.Is(err, ErrInvalidGrant) {
		t.Errorf("a used code: %v, want ErrInvalidGrant", err)
	}
	f.verifierFor()
	if _, err := p.Exchange(ctx, "the-code", NewVerifier(), "n1", f.redirect); !errors.Is(err, ErrInvalidGrant) {
		t.Errorf("another flow's verifier: %v, want ErrInvalidGrant", err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := p.Exchange(cancelled, "the-code", f.verifierFor(), "n1", f.redirect); !errors.Is(err, context.Canceled) {
		t.Errorf("a cancelled exchange: %v, want context.Canceled", err)
	}
}

func TestRenew(t *testing.T) {
	f := newFakeProvider(t)
	p := f.provider(t, Microsoft)
	ctx := context.Background()

	tok, err := p.Renew(ctx, "refresh-1")
	if err != nil {
		t.Fatal(err)
	}
	if tok.AccessToken != "access-1" || tok.RefreshToken != "" || time.Until(tok.Expiry) < 50*time.Minute {
		t.Fatalf("renewal without rotation = %+v", tok)
	}

	f.mu.Lock()
	f.rotate = true
	f.mu.Unlock()
	tok, err = p.Renew(ctx, "refresh-1")
	if err != nil {
		t.Fatal(err)
	}
	if tok.AccessToken != "access-2" || tok.RefreshToken != "refresh-3" {
		t.Fatalf("rotated renewal = %+v", tok)
	}

	_, err = p.Renew(ctx, "refresh-1")
	if !errors.Is(err, ErrInvalidGrant) || errors.Is(err, ErrUnavailable) {
		t.Fatalf("renewal with the old grant: %v, want ErrInvalidGrant", err)
	}
	if strings.Contains(err.Error(), "refresh-") || strings.Contains(err.Error(), "description") {
		t.Errorf("the error carries the provider's answer: %v", err)
	}

	f.mu.Lock()
	f.status, f.errorCode = 503, "temporarily_unavailable"
	f.mu.Unlock()
	if _, err := p.Renew(ctx, "refresh-3"); !errors.Is(err, ErrUnavailable) || errors.Is(err, ErrInvalidGrant) {
		t.Errorf("a failing provider: %v, want ErrUnavailable", err)
	}
	f.srv.Close()
	if _, err := p.Renew(ctx, "refresh-3"); !errors.Is(err, ErrUnavailable) {
		t.Errorf("an unreachable provider: %v, want ErrUnavailable", err)
	}
}
