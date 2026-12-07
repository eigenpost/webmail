package provider

import (
	"context"
	"net/url"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/config"
)

// The grant keeps which scopes it holds: mail alone still signs in, and calendar access is
// told from it.
func TestExchangeKeepsScopes(t *testing.T) {
	for _, tc := range []struct{ name, answered, want string }{
		{"mail and calendar", "openid https://mail.google.com/ https://www.googleapis.com/auth/calendar", "openid https://mail.google.com/ https://www.googleapis.com/auth/calendar"},
		{"calendar declined", "openid https://mail.google.com/", "openid https://mail.google.com/"},
		{"no scopes named", "", "openid email https://mail.google.com/ https://www.googleapis.com/auth/calendar"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeProvider(t)
			f.claims = map[string]any{"email": "alice@example.com", "email_verified": true, "nonce": "n1"}
			f.scope = tc.answered
			grant, err := f.provider(t, Google).Exchange(context.Background(), "the-code", f.verifierFor(), "n1", f.redirect)
			if err != nil {
				t.Fatal(err)
			}
			if grant.Scopes != tc.want {
				t.Errorf("Scopes = %q, want %q", grant.Scopes, tc.want)
			}
			if HasScope(grant.Scopes, CalendarScope) != (tc.name != "calendar declined") {
				t.Errorf("HasScope(%q) wrong", grant.Scopes)
			}
		})
	}
}

func TestIncludeGrantedScopes(t *testing.T) {
	g, err := New(config.Provider{Name: Google, ClientID: "id", ClientSecret: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(g.AuthCodeURL("s", NewVerifier(), "n", "alice@example.com", "https://mail.example.com/cb", ForceConsent(), IncludeGrantedScopes()))
	if err != nil {
		t.Fatal(err)
	}
	if q := u.Query(); q.Get("include_granted_scopes") != "true" || !HasScope(q.Get("scope"), CalendarScope) || !HasScope(q.Get("scope"), "https://mail.google.com/") {
		t.Errorf("address = %s", u)
	}
	m, err := New(config.Provider{Name: Microsoft, ClientID: "id", ClientSecret: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	if u, err := url.Parse(m.AuthCodeURL("s", NewVerifier(), "n", "", "https://mail.example.com/cb", IncludeGrantedScopes())); err != nil || u.Query().Has("include_granted_scopes") {
		t.Errorf("microsoft address = %s, %v", u, err)
	}
}
