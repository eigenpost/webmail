package auth

import (
	"context"
	"fmt"
	"log/slog"
	"net/netip"
	"time"
	"unicode/utf8"
)

// SignIn results, as kept and as the API names them.
const (
	SignInOK              = "ok"
	SignInWrongPassword   = "wrong_password"
	SignInTwoFactorFailed = "two_factor_failed"
)

// SignInsKeep is how long a sign-in is kept and listed.
const SignInsKeep = 30 * 24 * time.Hour

// MaxSignIns is the most sign-ins a person's list shows.
const MaxSignIns = 100

// maxUserAgent bounds the user agent kept with a sign-in: a client chooses
// it, and only its browser and system are ever shown.
const maxUserAgent = 512

// SignIn is one sign-in to Eigenpost of a User's address.
type SignIn struct {
	UserID        string
	At            time.Time
	Result        string
	ClientAddress string
	UserAgent     string
	// SessionToken is the session an ok sign-in started, when recording;
	// the store keeps only its hash. Never set when listing.
	SessionToken string
	// Current marks, when listing, the sign-in that started the session
	// the list was asked from.
	Current bool
}

// SignInClient is who a request comes from, as a sign-in records it.
type SignInClient struct {
	Address   netip.Addr
	UserAgent string
}

type signInClientKey struct{}

// WithSignInClient carries the request's client to the sign-in history,
// which is written deep inside the sign-in flows.
func WithSignInClient(ctx context.Context, c SignInClient) context.Context {
	return context.WithValue(ctx, signInClientKey{}, c)
}

// addressString is the client's address as kept, "" when unknown.
func (c SignInClient) addressString() string {
	if c.Address.IsValid() {
		return c.Address.String()
	}
	return ""
}

// SignInClientFrom returns the client WithSignInClient carried, zero without one.
func SignInClientFrom(ctx context.Context) SignInClient {
	c, _ := ctx.Value(signInClientKey{}).(SignInClient)
	return c
}

// recordSignInAttempt keeps a sign-in of userID with the request's client. A
// failure is logged and never fails the sign-in, whose answer must not depend
// on the history; the write outlives a client that hangs up.
func (s *service) recordSignInAttempt(ctx context.Context, userID, result, sessionToken string) {
	client := SignInClientFrom(ctx)
	err := s.store.RecordSignIn(context.WithoutCancel(ctx), SignIn{
		UserID:        userID,
		At:            s.now(),
		Result:        result,
		ClientAddress: client.addressString(),
		UserAgent:     truncateUTF8(client.UserAgent, maxUserAgent),
		SessionToken:  sessionToken,
	})
	if err != nil {
		slog.Default().WarnContext(ctx, "auth: keeping a sign-in in the history failed", "userID", userID, "result", result, "error", err)
	}
}

// truncateUTF8 cuts s to at most n bytes without splitting a character.
func truncateUTF8(s string, n int) string {
	if len(s) <= n {
		return s
	}
	s = s[:n]
	for len(s) > 0 && !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}

// ListSignIns implements Service.ListSignIns.
func (s *service) ListSignIns(ctx context.Context, userID, currentSession string) ([]SignIn, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	list, err := s.store.ListSignIns(ctx, userID, currentSession, s.now().Add(-SignInsKeep), MaxSignIns)
	if err != nil {
		return nil, fmt.Errorf("auth: list sign-ins: %w", err)
	}
	return list, nil
}

// EndOtherSessions implements Service.EndOtherSessions. The kept-open mail
// connections stay: they belong to the person, not to a session, and this
// one still uses them.
func (s *service) EndOtherSessions(ctx context.Context, userID, keepSession string) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	n, err := s.store.DeleteOtherSessions(ctx, userID, keepSession)
	if err != nil {
		return 0, fmt.Errorf("auth: end other sessions: %w", err)
	}
	slog.Default().InfoContext(ctx, "auth: other sessions ended", "userID", userID, "ended", n)
	return n, nil
}
