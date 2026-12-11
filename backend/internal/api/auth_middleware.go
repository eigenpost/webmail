package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/eigenpost/webmail/backend/internal/auth"
)

// userContextKey is the unexported context key RequireAccessToken/
// RequireAccessToken store the authenticated auth.User under, retrievable
// via UserFromContext.
type userContextKey struct{}

// UserFromContext returns the auth.User set by RequireAccessToken for this request, if any.
func UserFromContext(ctx context.Context) (auth.User, bool) {
	u, ok := ctx.Value(userContextKey{}).(auth.User)
	return u, ok
}

// tokenExpiryContextKey holds the expiry of the access token that
// authenticated the request (RequireAccessToken).
type tokenExpiryContextKey struct{}

// TokenExpiryFromContext returns when the request's access token expires,
// if it was authenticated by RequireAccessToken. Long-lived responses (the
// live-events stream) end at that time.
func TokenExpiryFromContext(ctx context.Context) (time.Time, bool) {
	t, ok := ctx.Value(tokenExpiryContextKey{}).(time.Time)
	return t, ok
}

// withUserContext attaches user to ctx under userContextKey{}, where
// UserFromContext/RequireAccountOwnership/every downstream handler read it.
func withUserContext(ctx context.Context, user auth.User) context.Context {
	return context.WithValue(ctx, userContextKey{}, user)
}

// writeUnauthenticated answers a failed session lookup with 401
// unauthenticated, expiring the session cookie when the sign-in lists
// refused the User (their sessions are already deleted).
func writeUnauthenticated(w http.ResponseWriter, err error, secureCookies bool) {
	if errors.Is(err, auth.ErrSignInRefused) {
		http.SetCookie(w, auth.ExpiredSessionCookie(secureCookies))
	}
	writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthenticated"})
}

// AccessCheck is what RequireAccessToken needs to refuse a User the rules no
// longer let sign in. Access tokens are stateless and outlive a restart, so
// each request is checked against the rules in force, by the sign-in subject
// the token carries (no database query).
type AccessCheck struct {
	// Access is the rules; nil lets every User through.
	Access StillSignedIn
	// Service ends a refused User's sessions, and notes the last activity
	// of the session a request's cookie names. Required when Access is set.
	Service auth.Service
	// SecureCookies must match the session cookie's Secure attribute, so
	// the expired cookie replaces it.
	SecureCookies bool
}

// StillSignedIn decides whether someone already signed in may stay.
// *access.Evaluator implements it; a failed lookup never signs anyone out.
type StillSignedIn interface {
	StillSignedIn(ctx context.Context, address string) bool
}

// bearerPrefix is the required Authorization header prefix RequireAccessToken
// accepts -- anything else (missing header, wrong scheme, etc.) is rejected
// as unauthenticated.
const bearerPrefix = "Bearer "

// RequireAccessToken is HTTP middleware enforcing that a request carries a
// valid `Authorization: Bearer <token>` access token (tokens.
// VerifyAccessToken), the two-tier auth design's second tier: this is now
// the sole authorization mechanism for every protected resource endpoint
// (folders/messages/sieve, accounts CRUD, 2FA management, admin) -- the
// session cookie alone no longer authorizes anything except
// GET /api/v1/auth/session. On success, the
// authenticated auth.User (reconstructed from the token's claims) is
// attached to the request context, so UserFromContext/RequireAccountOwnership/every existing
// downstream handler keeps working unchanged. Any failure (missing header,
// malformed token, invalid signature, expired token) responds with the same
// generic 401 shape -- deliberately not distinguishing
// "expired" from "invalid" to the client.
//
// A valid token whose User the rules refuse (check.Access) is also
// 401 unauthenticated: every session of that User is deleted and the
// session cookie expired, so the client can't refresh it either.
func RequireAccessToken(tokens *auth.TokenSigner, check AccessCheck) func(http.Handler) http.Handler {
	if check.Access != nil && check.Service == nil {
		panic("api: RequireAccessToken: AccessCheck.Access is set without a Service to end refused sessions")
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			header := r.Header.Get("Authorization")
			if !strings.HasPrefix(header, bearerPrefix) {
				writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthenticated"})
				return
			}
			token := strings.TrimPrefix(header, bearerPrefix)

			claims, err := tokens.VerifyAccessToken(token, time.Now())
			if err != nil {
				writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthenticated"})
				return
			}

			if check.Access != nil && !check.Access.StillSignedIn(r.Context(), claims.SignIn) {
				refuseUser(w, r, check, claims.UserID)
				return
			}

			// Someone whose domain requires a second factor and who has none
			// reaches only the routes that set one up.
			if claims.SecondFactorSetup && !setupRoute(r.URL.Path) {
				writeSetupRequired(w)
				return
			}

			// The session's last activity, for the list of what is signed
			// in now; the service writes it at most once a minute.
			if session := sessionCookie(r); check.Service != nil && session != "" {
				check.Service.TouchSession(r.Context(), claims.UserID, session)
			}

			user := auth.User{ID: claims.UserID, IsAdministrator: claims.IsAdministrator, SecondFactorSetup: claims.SecondFactorSetup}
			ctx := withUserContext(r.Context(), user)
			ctx = context.WithValue(ctx, tokenExpiryContextKey{}, claims.ExpiresAt)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// setupRoute reports whether path is one of the factor routes, the only ones
// open while a second factor must be set up. GET /auth/session and sign-out
// go by the session cookie and never reach this check.
func setupRoute(path string) bool {
	return path == FactorsPath || strings.HasPrefix(path, FactorsPath+"/")
}

// writeSetupRequired answers a request from someone who must set up a second
// factor first.
func writeSetupRequired(w http.ResponseWriter) {
	writeJSON(w, http.StatusForbidden, map[string]any{"error": "second_factor_setup_required", "message": "Set up a second factor first."})
}

// refuseUser ends the sessions of a User the rules refuse and
// answers 401 unauthenticated with the session cookie expired. A failure to
// end the sessions is logged; the request is refused either way, and so is
// every later one.
func refuseUser(w http.ResponseWriter, r *http.Request, check AccessCheck, userID string) {
	slog.Default().InfoContext(r.Context(), "api: request refused: the rules do not let the user sign in", "userID", userID)
	if err := check.Service.EndSessions(r.Context(), userID); err != nil {
		slog.Default().WarnContext(r.Context(), "api: ending a refused user's sessions failed", "userID", userID, "error", err)
	}
	http.SetCookie(w, auth.ExpiredSessionCookie(check.SecureCookies))
	writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthenticated"})
}

// accountContextKey is the unexported context key RequireAccountOwnership
// stores the resolved auth.MailAccount under, retrievable via
// AccountFromContext.
type accountContextKey struct{}

// AccountFromContext returns the Mail Account RequireAccountOwnership
// resolved for this request's {accountID}, if any. The account lives only
// in the request's context, so concurrent requests on one account never
// share or consume each other's state, and nothing outlives the request.
func AccountFromContext(ctx context.Context) (auth.MailAccount, bool) {
	a, ok := ctx.Value(accountContextKey{}).(auth.MailAccount)
	return a, ok
}

// withAccountContext attaches account to ctx under accountContextKey{}.
func withAccountContext(ctx context.Context, account auth.MailAccount) context.Context {
	return context.WithValue(ctx, accountContextKey{}, account)
}

// AccountLookup fetches the Mail Account accountID, scoped to
// ownerUserID; any error (not found, not owned, store failure) denies
// access. cmd/server/main.go passes Store.GetMailAccount.
type AccountLookup func(ctx context.Context, ownerUserID string, accountID string) (auth.MailAccount, error)

// RequireAccountOwnership is HTTP middleware rejecting a request with 404
// not_found if the authenticated User (set by a preceding
// RequireAccessToken) doesn't own the {accountID} path value --
// deliberately 404 rather than 403, so a mismatched
// accountID never confirms to a non-owner whether that account exists at
// all. lookup is supplied by the caller (cmd/server/main.go) and performs
// an owner-scoped Store lookup; this middleware has no Store access
// itself. On success the resolved account is attached to the request
// context (AccountFromContext) for the protocol resolvers downstream.
//
// Must be mounted behind RequireAccessToken (it reads
// the User it attaches to the request context); a missing User is itself
// treated as unauthenticated rather than not-found.
func RequireAccountOwnership(lookup AccountLookup) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			user, ok := UserFromContext(r.Context())
			if !ok {
				writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthenticated"})
				return
			}

			accountID := accountIDFromRequest(r)
			if accountID == "" {
				writeAccountNotFound(w)
				return
			}
			account, err := lookup(r.Context(), user.ID, accountID)
			if err != nil {
				writeAccountNotFound(w)
				return
			}

			next.ServeHTTP(w, r.WithContext(withAccountContext(r.Context(), account)))
		})
	}
}

// writeAccountNotFound is RequireAccountOwnership's single 404 response,
// identical for a missing, unknown or someone else's account.
func writeAccountNotFound(w http.ResponseWriter) {
	writeJSON(w, http.StatusNotFound, map[string]any{
		"error":   "not_found",
		"message": "account not found",
	})
}

// accountIDFromRequest extracts the {accountID} path segment. It prefers
// r.PathValue("accountID") (set when the currently-matching ServeMux
// pattern names that wildcard directly), falling back to a manual parse of
// the well-known "/api/v1/accounts/{accountID}/..." URL shape used by every
// route this middleware wraps -- necessary because this middleware may run
// while mounted on a broader subtree registration (e.g.
// "/api/v1/accounts/") whose own pattern does not itself name the
// {accountID} wildcard; that naming only happens one layer down, inside
// each protocol's own internal ServeMux (imap_handlers.go,
// smtp_handlers.go, sieve_handlers.go), which this middleware wraps from
// the outside.
func accountIDFromRequest(r *http.Request) string {
	if v := r.PathValue("accountID"); v != "" {
		return v
	}

	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	for i, p := range parts {
		if p == "accounts" && i+1 < len(parts) {
			return parts[i+1]
		}
	}
	return ""
}
