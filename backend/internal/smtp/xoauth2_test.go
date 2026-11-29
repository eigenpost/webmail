package smtp

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// A sender with a token source signs in with XOAUTH2: the server's token
// opens it, any other is a refused sign-in, and a token source that fails
// opens no connection.
func TestConnect_XOAuth2(t *testing.T) {
	srv := newFakeSMTPServer(t, withXOAuth2Token("good-token"))
	defer srv.Close()

	for _, tc := range []struct {
		name  string
		token func(ctx context.Context) (string, error)
		want  string // "", "reauth" or "unavailable"
	}{
		{name: "good token", token: func(context.Context) (string, error) { return "good-token", nil }},
		{name: "bad token", token: func(context.Context) (string, error) { return "bad-token", nil }, want: "reauth"},
		{name: "grant withdrawn", token: func(context.Context) (string, error) {
			return "", &ErrReauthRequired{Err: errors.New("invalid_grant")}
		}, want: "reauth"},
		{name: "provider unreachable", token: func(context.Context) (string, error) {
			return "", errors.New("token endpoint: connection refused")
		}, want: "unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			cfg := testSMTPConfig(srv.Addr())
			cfg.Username = "alice@example.com"
			cfg.Secret = ""
			cfg.Token = tc.token
			client, err := connect(ctx, cfg)
			if err == nil {
				defer client.Close()
			}
			var reauth *ErrReauthRequired
			var unavailable *ErrUnavailable
			switch tc.want {
			case "":
				if err != nil {
					t.Fatalf("connect: %v", err)
				}
			case "reauth":
				if !errors.As(err, &reauth) {
					t.Fatalf("connect: %v, want *ErrReauthRequired", err)
				}
			case "unavailable":
				if !errors.As(err, &unavailable) {
					t.Fatalf("connect: %v, want *ErrUnavailable", err)
				}
			}
			if err != nil && strings.Contains(err.Error(), "-token") {
				t.Errorf("the token reached the error: %v", err)
			}
		})
	}
}
