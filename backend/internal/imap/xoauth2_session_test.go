package imap

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"
)

// A session with a token source signs in with XOAUTH2: the server's token
// opens it, any other is a refused sign-in, and a token source that fails
// opens no connection at all.
func TestSession_Connect_XOAuth2(t *testing.T) {
	t.Parallel()
	srv := newFakeIMAPServer(t)
	t.Cleanup(srv.Close)
	srv.SetToken("good-token")

	for _, tc := range []struct {
		name      string
		token     func(ctx context.Context) (string, error)
		want      string // "", "reauth" or "unavailable"
		wantLogin bool
	}{
		{name: "good token", token: func(context.Context) (string, error) { return "good-token", nil }, wantLogin: true},
		{name: "bad token", token: func(context.Context) (string, error) { return "bad-token", nil }, want: "reauth", wantLogin: true},
		{name: "grant withdrawn", token: func(context.Context) (string, error) {
			return "", &ErrReauthRequired{Err: errors.New("invalid_grant")}
		}, want: "reauth"},
		{name: "provider unreachable", token: func(context.Context) (string, error) {
			return "", errors.New("token endpoint: connection refused")
		}, want: "unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var logs bytes.Buffer
			s := &Session{Logger: slog.New(slog.NewTextHandler(&logs, nil))}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			cfg := testSessionConfig(srv.Addr())
			cfg.Secret = ""
			cfg.Token = tc.token
			before := srv.Logins()
			err := s.Connect(ctx, cfg)
			defer func() {
				if err := s.Close(ctx); err != nil {
					t.Error(err)
				}
			}()

			var reauth *ErrReauthRequired
			var unavailable *ErrUnavailable
			switch tc.want {
			case "":
				if err != nil {
					t.Fatalf("Connect: %v", err)
				}
			case "reauth":
				if !errors.As(err, &reauth) {
					t.Fatalf("Connect: %v, want *ErrReauthRequired", err)
				}
			case "unavailable":
				if !errors.As(err, &unavailable) {
					t.Fatalf("Connect: %v, want *ErrUnavailable", err)
				}
			}
			if got := srv.Logins() > before; got != tc.wantLogin {
				t.Errorf("signed in: %v, want %v", got, tc.wantLogin)
			}
			for _, secret := range []string{"good-token", "bad-token"} {
				if strings.Contains(logs.String(), secret) || (err != nil && strings.Contains(err.Error(), secret)) {
					t.Errorf("the token %q reached a log line or the error", secret)
				}
			}
		})
	}
}
