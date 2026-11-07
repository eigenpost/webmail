package api

import (
	"net/http"
	"os"
	"slices"
	"strings"
)

// defaultAllowedOrigin is the Vite dev server's default origin, used when
// IMAPIO_ALLOWED_ORIGINS is unset (local development).
const defaultAllowedOrigin = "http://localhost:5173"

// allowedOrigins returns the configured CORS allowlist, read from the
// comma-separated IMAPIO_ALLOWED_ORIGINS env var, falling back to the Vite
// dev origin when unset.
func allowedOrigins() []string {
	raw := os.Getenv("IMAPIO_ALLOWED_ORIGINS")
	if raw == "" {
		return []string{defaultAllowedOrigin}
	}

	var origins []string
	for o := range strings.SplitSeq(raw, ",") {
		o = strings.TrimSpace(o)
		if o != "" {
			origins = append(origins, o)
		}
	}
	if len(origins) == 0 {
		return []string{defaultAllowedOrigin}
	}
	return origins
}

func isAllowedOrigin(origin string, allowed []string) bool {
	return slices.Contains(allowed, origin)
}

// WithCORS wraps h with CORS headers so the frontend (served from Vite's dev
// origin, e.g. http://localhost:5173, distinct from this server's origin)
// can call the REST endpoints from a browser, including credentialed
// requests carrying the HttpOnly session cookie established by
// 003-account-management's auth endpoints.
//
// Only origins in an explicit allowlist (IMAPIO_ALLOWED_ORIGINS, comma-
// separated, defaulting to the Vite dev origin) are ever reflected back in
// Access-Control-Allow-Origin. Reflecting any request Origin verbatim — the
// prior behavior — is safe only when responses carry no credentials; now
// that Access-Control-Allow-Credentials must be true for the session cookie
// to work cross-origin, reflecting an arbitrary Origin would let any site
// make authenticated, cookie-carrying requests against this server. Origins
// outside the allowlist receive no Access-Control-Allow-Origin header and
// so are refused credentialed (or any cross-origin) access by the browser.
func WithCORS(h http.Handler) http.Handler {
	allowed := allowedOrigins()

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		w.Header().Set("Vary", "Origin")

		if origin != "" && isAllowedOrigin(origin, allowed) {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Access-Control-Allow-Credentials", "true")
		}

		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, Last-Event-ID")

		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}

		h.ServeHTTP(w, r)
	})
}
