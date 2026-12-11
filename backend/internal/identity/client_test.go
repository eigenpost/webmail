package identity

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func TestPasswordGrantSendsTheVisitorAndAnswersTheGrant(t *testing.T) {
	f, srv := newFakeService(t)
	c := f.client(t, srv)

	g, err := c.PasswordGrant(context.Background(), PasswordRequest{
		Username: "alice@example.org", Password: "correct horse",
		ClientIP: netip.MustParseAddr("192.0.2.7"), UserAgent: strings.Repeat("x", 300),
	})
	if err != nil {
		t.Fatalf("PasswordGrant: %v", err)
	}
	if g.AccessToken == "" || !strings.HasPrefix(g.RefreshToken, "eprt_") || g.SessionID == "" || g.Email != "alice@example.org" {
		t.Fatalf("grant = %+v", g)
	}
	if left := time.Until(g.Expiry); left < 14*time.Minute || left > 15*time.Minute {
		t.Errorf("expiry in %s, want about 15 minutes", left)
	}
	form := f.lastForm()
	if form["client_ip"] != "192.0.2.7" || len(form["user_agent"]) != maxUserAgent || form["grant_type"] != "password" {
		t.Errorf("form = %v", form)
	}
}

func TestPasswordGrantRefusals(t *testing.T) {
	f, srv := newFakeService(t)
	f.passwords["bob@example.org"] = "pw"
	f.disabled["bob@example.org"] = true
	f.passwords["postmaster@example.org"] = "pw"
	f.system["postmaster@example.org"] = true
	c := f.client(t, srv)

	for _, tc := range []struct {
		name, user, password string
		want                 error
	}{
		{"wrong password", "alice@example.org", "s3cret-guess", ErrCredentials},
		{"unknown address", "carol@example.org", "pw", ErrCredentials},
		{"empty password", "alice@example.org", "", ErrCredentials},
		{"disabled", "bob@example.org", "pw", ErrDisabled},
		{"system mailbox", "postmaster@example.org", "pw", ErrSystem},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := c.PasswordGrant(context.Background(), PasswordRequest{Username: tc.user, Password: tc.password})
			if !errors.Is(err, tc.want) || !errors.Is(err, ErrInvalidGrant) {
				t.Fatalf("err = %v, want %v (an invalid grant)", err, tc.want)
			}
			if strings.Contains(err.Error(), tc.password) && tc.password != "" {
				t.Errorf("the error shows the password: %v", err)
			}
		})
	}
}

func TestTooManyAttemptsCarriesRetryAfter(t *testing.T) {
	f, srv := newFakeService(t)
	f.limited = 42
	_, err := f.client(t, srv).PasswordGrant(context.Background(), PasswordRequest{Username: "alice@example.org", Password: "correct horse"})
	var tooMany *TooManyAttemptsError
	if !errors.As(err, &tooMany) || tooMany.RetryAfter != 42*time.Second {
		t.Fatalf("err = %v, want too many attempts for 42s", err)
	}
}

func TestWrongClientSecretIsUnavailable(t *testing.T) {
	_, srv := newFakeService(t)
	c, err := NewClient(srv.URL+"/identity", testClientID, "epcs_wrong", WithHTTPClient(srv.Client()))
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.PasswordGrant(context.Background(), PasswordRequest{Username: "alice@example.org", Password: "correct horse"})
	if !errors.Is(err, ErrInvalidClient) || !errors.Is(err, ErrUnavailable) || errors.Is(err, ErrInvalidGrant) {
		t.Fatalf("err = %v, want an invalid client, unavailable, not a refused grant", err)
	}
}

func TestRefreshRotatesAndReuseEndsTheSession(t *testing.T) {
	f, srv := newFakeService(t)
	c := f.client(t, srv)
	ctx := context.Background()
	first, err := c.PasswordGrant(ctx, PasswordRequest{Username: "alice@example.org", Password: "correct horse"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := c.Refresh(ctx, first.RefreshToken)
	if err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	if second.RefreshToken == first.RefreshToken || second.SessionID != first.SessionID {
		t.Fatalf("refresh didn't rotate within the session: %+v", second)
	}
	if _, err := c.Refresh(ctx, first.RefreshToken); !errors.Is(err, ErrReused) {
		t.Fatalf("reusing a replaced token: err = %v, want reused", err)
	}
	if _, err := c.Refresh(ctx, second.RefreshToken); !errors.Is(err, ErrCredentials) {
		t.Fatalf("the session ended by reuse: err = %v, want credentials", err)
	}
}

func TestRevokeEndsTheSessionAndIsIdempotent(t *testing.T) {
	f, srv := newFakeService(t)
	c := f.client(t, srv)
	ctx := context.Background()
	g, err := c.PasswordGrant(ctx, PasswordRequest{Username: "alice@example.org", Password: "correct horse"})
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := c.Revoke(ctx, g.SessionID); err != nil {
			t.Fatalf("Revoke: %v", err)
		}
	}
	if !f.ended(g.SessionID) {
		t.Fatal("the session wasn't ended")
	}
	if _, err := c.Refresh(ctx, g.RefreshToken); !errors.Is(err, ErrCredentials) {
		t.Fatalf("refresh after revoke: err = %v, want credentials", err)
	}
}

func TestUnexpectedAnswersAreUnavailable(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
	}{
		{"server error", http.StatusBadGateway, `{}`},
		{"invalid request", http.StatusBadRequest, `{"error":"invalid_request"}`},
		{"not json", http.StatusOK, `<html>`},
		{"no refresh token", http.StatusOK, `{"access_token":"a","token_type":"Bearer","session_id":"s"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				if _, err := w.Write([]byte(tc.body)); err != nil {
					t.Errorf("write: %v", err)
				}
			}))
			defer srv.Close()
			c, err := NewClient(srv.URL+"/identity/", testClientID, testSecret, WithHTTPClient(srv.Client()))
			if err != nil {
				t.Fatal(err)
			}
			_, err = c.Refresh(context.Background(), "eprt_x")
			if !errors.Is(err, ErrUnavailable) || errors.Is(err, ErrInvalidGrant) {
				t.Fatalf("err = %v, want unavailable", err)
			}
		})
	}
}

func TestNewClientChecksItsSettings(t *testing.T) {
	for _, tc := range []struct{ url, id, secret string }{
		{"mail.example.com/identity/", testClientID, testSecret},
		{"ftp://mail.example.com/identity/", testClientID, testSecret},
		{"https://mail.example.com/identity/", "", testSecret},
		{"https://mail.example.com/identity/", testClientID, ""},
	} {
		if _, err := NewClient(tc.url, tc.id, tc.secret); err == nil {
			t.Errorf("NewClient(%q, %q, …) accepted", tc.url, tc.id)
		}
	}
}
