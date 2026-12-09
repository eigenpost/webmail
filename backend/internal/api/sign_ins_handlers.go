package api

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/eigenpost/webmail/backend/internal/auth"
)

// SignInsRoutes are the person's own sign-in history, the sessions signed
// in now, and the ways to end them.
var SignInsRoutes = []string{
	"GET /api/v1/auth/sign-ins",
	"POST /api/v1/auth/sessions/end-others",
	"GET /api/v1/auth/sessions",
	"DELETE /api/v1/auth/sessions/{id}",
}

// NewSignInsHandlers serves SignInsRoutes. It expects RequireAccessToken in
// front of it; the session cookie, when sent, names the session in use.
func NewSignInsHandlers(service auth.Service) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc(SignInsRoutes[0], handleListSignIns(service))
	mux.HandleFunc(SignInsRoutes[1], handleEndOtherSessions(service))
	mux.HandleFunc(SignInsRoutes[2], handleListSessions(service))
	mux.HandleFunc(SignInsRoutes[3], handleEndSession(service))
	return mux
}

// sessionCookie returns the request's session token, "" without one.
func sessionCookie(r *http.Request) string {
	if cookie, err := r.Cookie(auth.SessionCookieName); err == nil {
		return cookie.Value
	}
	return ""
}

type mySignInJSON struct {
	At            string `json:"at"`
	Result        string `json:"result"`
	ClientAddress string `json:"clientAddress"`
	Device        string `json:"device"`
	Current       bool   `json:"current"`
}

func handleListSignIns(service auth.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, ok := UserFromContext(r.Context())
		if !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthenticated"})
			return
		}
		list, err := service.ListSignIns(r.Context(), user.ID, sessionCookie(r))
		if err != nil {
			writeInternalError(w, r, err)
			return
		}
		out := make([]mySignInJSON, 0, len(list))
		for _, in := range list {
			out = append(out, mySignInJSON{
				At:            in.At.UTC().Format(time.RFC3339),
				Result:        in.Result,
				ClientAddress: in.ClientAddress,
				Device:        deviceOf(in.UserAgent),
				Current:       in.Current,
			})
		}
		writeJSON(w, http.StatusOK, out)
	}
}

func handleEndOtherSessions(service auth.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, ok := UserFromContext(r.Context())
		if !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthenticated"})
			return
		}
		n, err := service.EndOtherSessions(r.Context(), user.ID, sessionCookie(r))
		if err != nil {
			writeInternalError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ended": n})
	}
}

type liveSessionJSON struct {
	ID           string `json:"id"`
	Device       string `json:"device"`
	LastAddress  string `json:"lastAddress"`
	LastActiveAt string `json:"lastActiveAt"`
	CreatedAt    string `json:"createdAt"`
	Current      bool   `json:"current"`
}

// liveSessionsJSON renders a list of sessions, [] for none.
func liveSessionsJSON(list []auth.LiveSession) []liveSessionJSON {
	out := make([]liveSessionJSON, 0, len(list))
	for _, ls := range list {
		out = append(out, liveSessionJSON{
			ID:           ls.ID,
			Device:       deviceOf(ls.UserAgent),
			LastAddress:  ls.LastAddress,
			LastActiveAt: ls.LastActiveAt.UTC().Format(time.RFC3339),
			CreatedAt:    ls.CreatedAt.UTC().Format(time.RFC3339),
			Current:      ls.Current,
		})
	}
	return out
}

func handleListSessions(service auth.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, ok := UserFromContext(r.Context())
		if !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthenticated"})
			return
		}
		list, err := service.ListSessions(r.Context(), user.ID, sessionCookie(r))
		if err != nil {
			writeInternalError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, liveSessionsJSON(list))
	}
}

func handleEndSession(service auth.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, ok := UserFromContext(r.Context())
		if !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthenticated"})
			return
		}
		if !writeEndSessionError(w, r, service.EndSession(r.Context(), user.ID, r.PathValue("id"), sessionCookie(r))) {
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// writeEndSessionError answers a failed EndSession and reports whether err
// was nil, so the caller goes on.
func writeEndSessionError(w http.ResponseWriter, r *http.Request, err error) bool {
	switch {
	case err == nil:
		return true
	case errors.Is(err, auth.ErrCurrentSession):
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_request", "message": "Sign out to end this session."})
	case errors.Is(err, auth.ErrSessionNotFound):
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found", "message": "session not found"})
	default:
		writeInternalError(w, r, err)
	}
	return false
}

// deviceOf cuts a user agent to "<browser> on <system>", or the one of them
// it can tell, "" for neither. Only the common browsers and systems are
// named: the list shows where an account was used, it doesn't catalogue
// clients.
func deviceOf(ua string) string {
	browser, system := browserOf(ua), systemOf(ua)
	switch {
	case browser != "" && system != "":
		return browser + " on " + system
	case browser != "":
		return browser
	default:
		return system
	}
}

// browserOf names the browser. Order matters: Edge and Opera carry
// Chrome's token, Chrome carries Safari's, and the iOS browsers carry their
// own beside Safari's.
func browserOf(ua string) string {
	has := func(tokens ...string) bool {
		for _, t := range tokens {
			if strings.Contains(ua, t) {
				return true
			}
		}
		return false
	}
	switch {
	case has("Edg/", "Edge/", "EdgA/", "EdgiOS/"):
		return "Edge"
	case has("OPR/", "Opera"):
		return "Opera"
	case has("Firefox/", "FxiOS/"):
		return "Firefox"
	case has("Chrome/", "CriOS/", "Chromium/"):
		return "Chrome"
	case has("Safari/") && has("Version/"):
		return "Safari"
	}
	return ""
}

// systemOf names the operating system. iPhones say "like Mac OS X", Android
// and ChromeOS say Linux, so those come first.
func systemOf(ua string) string {
	switch {
	case strings.Contains(ua, "iPhone"), strings.Contains(ua, "iPad"), strings.Contains(ua, "iPod"):
		return "iOS"
	case strings.Contains(ua, "Android"):
		return "Android"
	case strings.Contains(ua, "CrOS"):
		return "ChromeOS"
	case strings.Contains(ua, "Windows"):
		return "Windows"
	case strings.Contains(ua, "Macintosh"), strings.Contains(ua, "Mac OS X"):
		return "macOS"
	case strings.Contains(ua, "Linux"), strings.Contains(ua, "X11"):
		return "Linux"
	}
	return ""
}
