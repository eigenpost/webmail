package web

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/config"
)

func appDir(t *testing.T, page string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte(page), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

// The contract's vectors, through the handler the server mounts: the admin
// app on its hosts, with the same page policy, and the webmail elsewhere.
func TestByHost(t *testing.T) {
	cfg, err := config.Parse([]byte(`admin: {hosts: ["admin.example.com", "manage.example.org", "192.0.2.10", "2001:db8::5"]}`))
	if err != nil {
		t.Fatal(err)
	}
	admin, err := Handler(appDir(t, "admin app"))
	if err != nil {
		t.Fatal(err)
	}
	webmail, err := Handler(appDir(t, "webmail"))
	if err != nil {
		t.Fatal(err)
	}
	h := ByHost(cfg.IsAdminHost, admin, webmail)
	for host, want := range map[string]string{
		"admin.example.com":      "admin app",
		"ADMIN.example.com":      "admin app",
		"admin.example.com:8080": "admin app",
		"mail.example.com":       "webmail",
		"example.com":            "webmail",
		"manage.example.org":     "admin app",
		"admin.example.org":      "webmail",
		"192.0.2.10":             "admin app",
		"192.0.2.10:8080":        "admin app",
		"192.0.2.11":             "webmail",
		"[2001:db8::5]":          "admin app",
		"[2001:db8:0::5]:443":    "admin app",
		"[2001:db8::6]":          "webmail",
	} {
		req := httptest.NewRequest(http.MethodGet, "/mailboxes", nil)
		req.Host = host
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		body, err := io.ReadAll(rec.Body)
		if err != nil {
			t.Fatal(err)
		}
		if string(body) != want {
			t.Errorf("%s gets %q, want %q", host, body, want)
		}
		if rec.Header().Get("Content-Security-Policy") != PagePolicy {
			t.Errorf("%s: page policy %q", host, rec.Header().Get("Content-Security-Policy"))
		}
	}
}

func TestByHostWithoutAnApp(t *testing.T) {
	webmail, err := Handler(appDir(t, "webmail"))
	if err != nil {
		t.Fatal(err)
	}
	// No admin app built: its hosts get a 404, never the webmail.
	h := ByHost(func(host string) bool { return host == "admin.example.com" }, nil, webmail)
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Host = "admin.example.com"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Errorf("admin host without an app = %d", rec.Code)
	}
	// Without admin hosts, every host gets the webmail.
	none := ByHost(nil, nil, webmail)
	rec = httptest.NewRecorder()
	none.ServeHTTP(rec, req)
	if rec.Body.String() != "webmail" {
		t.Errorf("no admin hosts: %q", rec.Body)
	}
}

// In development each app's pages come from its own dev server.
func TestByHostDevServers(t *testing.T) {
	dev := func(name string) http.Handler {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			if _, err := io.WriteString(w, name); err != nil {
				t.Error(err)
			}
		}))
		t.Cleanup(srv.Close)
		h, err := DevProxy(srv.URL, slog.New(slog.NewTextHandler(io.Discard, nil)))
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	h := ByHost(func(host string) bool { return host == "admin.localhost:8080" }, dev("admin dev"), dev("webmail dev"))
	for host, want := range map[string]string{"admin.localhost:8080": "admin dev", "localhost:8080": "webmail dev"} {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Host = host
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Body.String() != want {
			t.Errorf("%s gets %q, want %q", host, rec.Body, want)
		}
	}
}
