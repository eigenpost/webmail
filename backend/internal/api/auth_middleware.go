package api

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/imapio/imapio/backend/internal/auth"
)

// userContextKey is the unexported context key RequireSession/
// RequireAccessToken store the authenticated auth.User under, retrievable
// via UserFromContext.
type userContextKey struct{}

// UserFromContext returns the auth.User set by RequireSession or
// RequireAccessToken for this request, if any.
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

// withUserContext attaches user to ctx under userContextKey{} -- the one
// place RequireSession and RequireAccessToken share this line, so
// UserFromContext/RequireAccountOwnership/every downstream handler works
// unchanged regardless of which middleware authenticated the request.
func withUserContext(ctx context.Context, user auth.User) context.Context {
	return context.WithValue(ctx, userContextKey{}, user)
}

// RequireSession is HTTP middleware enforcing that a request carries a
// valid session cookie, resolved via service.CurrentUser. Its only
// remaining mount point is GET /api/v1/auth/session (contracts/auth-api.md)
// -- every other protected resource endpoint now authorizes via
// RequireAccessToken instead (see that middleware's doc comment for why).
// On success, the authenticated auth.User is attached to the request
// context (UserFromContext) for downstream handlers/middleware (e.g.
// RequireAccountOwnership) to use.
func RequireSession(service auth.Service) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			cookie, err := r.Cookie(auth.SessionCookieName)
			if err != nil {
				writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthenticated"})
				return
			}

			user, err := service.CurrentUser(r.Context(), cookie.Value)
			if err != nil {
				writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthenticated"})
				return
			}

			next.ServeHTTP(w, r.WithContext(withUserContext(r.Context(), user)))
		})
	}
}

// bearerPrefix is the required Authorization header prefix RequireAccessToken
// accepts -- anything else (missing header, wrong scheme, etc.) is rejected
// as unauthenticated.
const bearerPrefix = "Bearer "

// RequireAccessToken is HTTP middleware enforcing that a request carries a
// valid `Authorization: Bearer <token>` access token (encryptor.
// VerifyAccessToken), the two-tier auth design's second tier: this is now
// the sole authorization mechanism for every protected resource endpoint
// (folders/messages/sieve, accounts CRUD, 2FA management, admin) -- the
// session cookie alone no longer authorizes anything except
// GET /api/v1/auth/session (RequireSession, above). On success, the
// authenticated auth.User (reconstructed from the token's claims) is
// attached to the request context via the same mechanism RequireSession
// uses, so UserFromContext/RequireAccountOwnership/every existing
// downstream handler keeps working unchanged. Any failure (missing header,
// malformed token, invalid signature, expired token) responds with the same
// generic 401 shape as RequireSession's -- deliberately not distinguishing
// "expired" from "invalid" to the client.
func RequireAccessToken(encryptor *auth.Encryptor) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			header := r.Header.Get("Authorization")
			if !strings.HasPrefix(header, bearerPrefix) {
				writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthenticated"})
				return
			}
			token := strings.TrimPrefix(header, bearerPrefix)

			claims, err := encryptor.VerifyAccessToken(token, time.Now())
			if err != nil {
				writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthenticated"})
				return
			}

			user := auth.User{ID: claims.UserID, IsAdministrator: claims.IsAdministrator}
			ctx := withUserContext(r.Context(), user)
			ctx = context.WithValue(ctx, tokenExpiryContextKey{}, claims.ExpiresAt)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// RequireAccountOwnership is HTTP middleware rejecting a request with 404
// not_found if the authenticated User (set by a preceding RequireSession)
// doesn't own the {accountID} path value -- research.md §9's deliberate
// choice of 404 over 403, so a mismatched accountID never confirms to a
// non-owner whether that account exists at all. checkOwnership is supplied
// by the caller (cmd/server/main.go, tasks.md T022) and is expected to
// perform an owner-scoped Store lookup (e.g. Store.GetMailAccount(ctx,
// ownerUserID, accountID)) -- this middleware has no Store access itself,
// only the ownership predicate.
//
// Must be mounted behind RequireSession (it reads the User RequireSession
// attaches to the request context); a missing User is itself treated as
// unauthenticated rather than not-found.
func RequireAccountOwnership(checkOwnership func(ctx context.Context, ownerUserID string, accountID string) error) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			user, ok := UserFromContext(r.Context())
			if !ok {
				writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthenticated"})
				return
			}

			accountID := accountIDFromRequest(r)
			if accountID == "" || checkOwnership(r.Context(), user.ID, accountID) != nil {
				writeJSON(w, http.StatusNotFound, map[string]any{
					"error":   "not_found",
					"message": "account not found",
				})
				return
			}

			next.ServeHTTP(w, r)
		})
	}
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
