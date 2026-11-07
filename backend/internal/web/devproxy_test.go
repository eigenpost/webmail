package web

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDevProxy_ForwardsThePageKeepingTheBrowsersHost(t *testing.T) {
	var gotHost, gotPath string
	vite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHost, gotPath = r.Host, r.URL.Path
		w.Header().Set("Content-Type", "text/javascript")
		_, _ = w.Write([]byte("module"))
	}))
	defer vite.Close()
	h, err := DevProxy(vite.URL, slog.Default())
	if err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodGet, "http://localhost:8080/src/main.tsx", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK || rec.Body.String() != "module" {
		t.Fatalf("got %d %q", rec.Code, rec.Body.String())
	}
	if gotPath != "/src/main.tsx" || gotHost != "localhost:8080" {
		t.Fatalf("Vite got path %q host %q", gotPath, gotHost)
	}
}

// An unknown API path never becomes the app's page, and never reaches Vite.
func TestDevProxy_RefusesAPIPaths(t *testing.T) {
	vite := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("an API path reached Vite")
	}))
	defer vite.Close()
	h, err := DevProxy(vite.URL, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/api", "/api/v1/unknown"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s: status %d, want 404", path, rec.Code)
		}
	}
}

func TestDevProxy_ViteDownIsAPlain502(t *testing.T) {
	vite := httptest.NewServer(http.NotFoundHandler())
	url := vite.URL
	vite.Close()
	h, err := DevProxy(url, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusBadGateway || strings.Contains(rec.Body.String(), url) {
		t.Fatalf("got %d %q", rec.Code, rec.Body.String())
	}
}

func TestDevProxy_RefusesATargetThatIsNotAURL(t *testing.T) {
	for _, target := range []string{"localhost:5173", "frontend", "http://"} {
		if _, err := DevProxy(target, slog.Default()); err == nil {
			t.Errorf("DevProxy(%q) succeeded", target)
		}
	}
}
