package api

import "net/http"

// WithCORS wraps h with permissive CORS headers so the frontend (served from
// Vite's dev origin, e.g. http://localhost:5173, distinct from this server's
// origin) can call the REST endpoints from a browser. Reflects the request's
// Origin (or "*" when absent) rather than a fixed origin, since the frontend
// dev server's port isn't fixed (Vite picks the next free port when 5173 is
// taken). Safe to leave permissive: every endpoint here is an unauthenticated
// GET (per spec.md's Assumptions, the login/auth flow is out of scope for
// this feature) with no cookie/credential-based session, so there is no
// cross-origin credential leakage this could enable.
func WithCORS(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin == "" {
			origin = "*"
		}
		w.Header().Set("Access-Control-Allow-Origin", origin)
		w.Header().Set("Vary", "Origin")
		w.Header().Set("Access-Control-Allow-Methods", "GET, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type")

		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}

		h.ServeHTTP(w, r)
	})
}
