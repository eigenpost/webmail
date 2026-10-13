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
// not_found if the authenticated User (set by a preceding RequireSession
// or RequireAccessToken) doesn't own the {accountID} path value --
// research.md §9's deliberate choice of 404 over 403, so a mismatched
// accountID never confirms to a non-owner whether that account exists at
// all. lookup is supplied by the caller (cmd/server/main.go) and performs
// an owner-scoped Store lookup; this middleware has no Store access
// itself. On success the resolved account is attached to the request
// context (AccountFromContext) for the protocol resolvers downstream.
//
// Must be mounted behind RequireSession or RequireAccessToken (it reads
// the User they attach to the request context); a missing User is itself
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
