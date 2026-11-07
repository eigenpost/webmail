package api

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestWithCORS_AllowedOriginReflectedWithCredentials(t *testing.T) {
	t.Setenv("IMAPIO_ALLOWED_ORIGINS", "http://localhost:5173")

	handlerCalled := false
	h := WithCORS(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handlerCalled = true
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/accounts", nil)
	req.Header.Set("Origin", "http://localhost:5173")
	rr := httptest.NewRecorder()

	h.ServeHTTP(rr, req)

	if got := rr.Header().Get("Access-Control-Allow-Origin"); got != "http://localhost:5173" {
		t.Errorf("Access-Control-Allow-Origin = %q, want %q", got, "http://localhost:5173")
	}
	if got := rr.Header().Get("Access-Control-Allow-Credentials"); got != "true" {
		t.Errorf("Access-Control-Allow-Credentials = %q, want %q", got, "true")
	}
	if !handlerCalled {
		t.Error("expected wrapped handler to be called for a non-OPTIONS request")
	}
}

func TestWithCORS_NonAllowlistedOriginNotReflected(t *testing.T) {
	t.Setenv("IMAPIO_ALLOWED_ORIGINS", "http://localhost:5173")

	h := WithCORS(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/accounts", nil)
	req.Header.Set("Origin", "https://evil.example.com")
	rr := httptest.NewRecorder()

	h.ServeHTTP(rr, req)

	if got := rr.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Errorf("Access-Control-Allow-Origin = %q, want empty for non-allowlisted origin", got)
	}
	if got := rr.Header().Get("Access-Control-Allow-Credentials"); got != "" {
		t.Errorf("Access-Control-Allow-Credentials = %q, want empty for non-allowlisted origin", got)
	}
}

func TestWithCORS_DefaultAllowlistIncludesViteDevOrigin(t *testing.T) {
	os.Unsetenv("IMAPIO_ALLOWED_ORIGINS")

	h := WithCORS(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/accounts", nil)
	req.Header.Set("Origin", "http://localhost:5173")
	rr := httptest.NewRecorder()

	h.ServeHTTP(rr, req)

	if got := rr.Header().Get("Access-Control-Allow-Origin"); got != "http://localhost:5173" {
		t.Errorf("Access-Control-Allow-Origin = %q, want %q (default allowlist)", got, "http://localhost:5173")
	}
}

func TestWithCORS_PreflightReturnsNoContentWithExpandedMethods(t *testing.T) {
	t.Setenv("IMAPIO_ALLOWED_ORIGINS", "http://localhost:5173")

	handlerCalled := false
	h := WithCORS(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handlerCalled = true
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest(http.MethodOptions, "/api/v1/accounts", nil)
	req.Header.Set("Origin", "http://localhost:5173")
	rr := httptest.NewRecorder()

	h.ServeHTTP(rr, req)

	if rr.Code != http.StatusNoContent {
		t.Errorf("status = %d, want %d", rr.Code, http.StatusNoContent)
	}
	if handlerCalled {
		t.Error("expected wrapped handler not to be called for an OPTIONS preflight request")
	}

	methods := rr.Header().Get("Access-Control-Allow-Methods")
	for _, want := range []string{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"} {
		if !containsToken(methods, want) {
			t.Errorf("Access-Control-Allow-Methods = %q, want it to include %q", methods, want)
		}
	}
}

func containsToken(header, token string) bool {
	for part := range strings.SplitSeq(header, ",") {
		if strings.TrimSpace(part) == token {
			return true
		}
	}
	return false
}

// The live events stream resumes with a Last-Event-ID header
// (specs/010-persistent-imap-connections/contracts/live-events.md), so the
// preflight must allow it or the browser blocks every reconnect.
func TestWithCORS_PreflightAllowsLastEventID(t *testing.T) {
	t.Setenv("IMAPIO_ALLOWED_ORIGINS", "http://localhost:5173")

	h := WithCORS(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest(http.MethodOptions, "/api/v1/accounts/1/events", nil)
	req.Header.Set("Origin", "http://localhost:5173")
	req.Header.Set("Access-Control-Request-Method", http.MethodGet)
	req.Header.Set("Access-Control-Request-Headers", "authorization, last-event-id")
	rr := httptest.NewRecorder()

	h.ServeHTTP(rr, req)

	allowed := rr.Header().Get("Access-Control-Allow-Headers")
	for _, want := range []string{"Authorization", "Content-Type", "Last-Event-ID"} {
		if !containsTokenFold(allowed, want) {
			t.Errorf("Access-Control-Allow-Headers = %q, want it to include %q", allowed, want)
		}
	}
}

func containsTokenFold(header, token string) bool {
	for part := range strings.SplitSeq(header, ",") {
		if strings.EqualFold(strings.TrimSpace(part), token) {
			return true
		}
	}
	return false
}
