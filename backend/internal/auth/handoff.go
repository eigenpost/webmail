package auth

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"time"
)

// HandoffLifetime is how long a handoff link works: long enough for the
// browser to follow it at once, too short to be worth stealing.
const HandoffLifetime = 60 * time.Second

// Handoff is a one-use link that signs a person in on another of the
// server's hosts, where their session cookie isn't sent. Its token is never
// stored.
type Handoff struct {
	UserID string
	// TwoFactor is whether the person had two-factor on when the link was
	// made, so their session there had passed it.
	TwoFactor bool
	ExpiresAt time.Time
}

// BeginHandoff makes a handoff link's token for userID, who is signed in
// here. The token works once, within HandoffLifetime.
func (s *service) BeginHandoff(ctx context.Context, userID string) (string, error) {
	if _, err := s.store.GetUserByID(ctx, userID); err != nil {
		return "", fmt.Errorf("auth: handoff: %w", err)
	}
	twoFactor, err := s.twoFactorOn(ctx, userID)
	if err != nil {
		return "", fmt.Errorf("auth: handoff: %w", err)
	}
	token, err := newLinkToken()
	if err != nil {
		return "", err
	}
	now := s.now()
	h := Handoff{UserID: userID, TwoFactor: twoFactor, ExpiresAt: now.Add(HandoffLifetime)}
	if err := s.store.CreateHandoff(ctx, HashSessionToken(token), h, now); err != nil {
		return "", fmt.Errorf("auth: handoff: %w", err)
	}
	return token, nil
}

// RedeemHandoff uses a handoff link's token and signs its person in, as
// Login does: a new session and an access token. An unknown, used or
// expired token is ErrLinkInvalid, and so is one whose person turned
// two-factor on since: the session it came from hadn't passed it. Refusals
// count against the client like failed sign-ins; past the limit it is
// *ErrTooManyAttempts.
func (s *service) RedeemHandoff(ctx context.Context, token string, clientIP netip.Addr) (LoginResult, error) {
	attempt, wait, ok := s.signInLimit.Acquire(ipKey(clientIP))
	if !ok {
		return LoginResult{}, s.tooManyAttempts(ctx, "handoff", "", wait)
	}
	user, err := s.useHandoff(ctx, token)
	if err != nil {
		if !errors.Is(err, ErrLinkInvalid) {
			// The database failed, not the person.
			attempt.Release()
		}
		return LoginResult{}, err
	}
	attempt.Release()
	session, err := s.issueSession(ctx, user.ID)
	if err != nil {
		return LoginResult{}, fmt.Errorf("auth: handoff: issue session: %w", err)
	}
	user.SecondFactorSetup = s.secondFactorSetup(ctx, user)
	accessToken, expiresAt, err := s.mintAccessToken(user)
	if err != nil {
		return LoginResult{}, fmt.Errorf("auth: handoff: mint access token: %w", err)
	}
	return LoginResult{Session: session, AccessToken: accessToken, AccessTokenExpiresAt: expiresAt, SetupRequired: user.SecondFactorSetup}, nil
}

// useHandoff uses the link and returns whom it signs in, after the checks a
// sign-in makes of them.
func (s *service) useHandoff(ctx context.Context, token string) (User, error) {
	if token == "" {
		return User{}, ErrLinkInvalid
	}
	h, err := s.store.UseHandoff(ctx, HashSessionToken(token))
	if err != nil {
		return User{}, err
	}
	if !h.ExpiresAt.After(s.now()) {
		slog.Default().InfoContext(ctx, "auth: handoff refused: the link expired", "userID", h.UserID)
		return User{}, ErrLinkInvalid
	}
	user, err := s.store.GetUserByID(ctx, h.UserID)
	if errors.Is(err, ErrUserNotFound) {
		return User{}, ErrLinkInvalid
	}
	if err != nil {
		return User{}, fmt.Errorf("auth: handoff: %w", err)
	}
	if subject := user.SignInSubject(); !s.stillSignedIn(ctx, subject) {
		slog.Default().InfoContext(ctx, "auth: handoff refused: the rules do not let the user sign in", "userID", user.ID, "domain", domainOf(subject))
		return User{}, ErrLinkInvalid
	}
	if IsAdministratorsOnly(ctx) && !user.IsAdministrator {
		slog.Default().InfoContext(ctx, "auth: handoff refused: the admin app admits administrators only", "userID", user.ID)
		return User{}, ErrLinkInvalid
	}
	twoFactor, err := s.twoFactorOn(ctx, user.ID)
	if err != nil {
		return User{}, fmt.Errorf("auth: handoff: %w", err)
	}
	if twoFactor && !h.TwoFactor {
		slog.Default().InfoContext(ctx, "auth: handoff refused: two-factor was turned on since the link was made", "userID", user.ID)
		return User{}, ErrLinkInvalid
	}
	user.TwoFactorEnabled = twoFactor || s.serverHasFactor(ctx, user)
	return user, nil
}

// twoFactorOn reports whether userID has two-factor on: a confirmed
// authenticator, as sign-in asks for.
func (s *service) twoFactorOn(ctx context.Context, userID string) (bool, error) {
	cred, ok, err := s.store.GetTwoFactorCredential(ctx, userID)
	if err != nil {
		return false, err
	}
	return ok && len(cred.TOTPSecretEncrypted) > 0, nil
}
