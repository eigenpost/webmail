package web

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func site(t *testing.T) http.Handler {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{
		"index.html":         "<!doctype html>app",
		"theme-init.js":      "theme",
		"sw.js":              "worker",
		"sw.js.gz":           "gzipped worker",
		"assets/app-1.js":    "plain script",
		"assets/app-1.js.gz": "gzipped script",
		"assets/pic-1.png":   "png",
	}
	if err := os.Mkdir(filepath.Join(dir, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	h, err := Handler(dir)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func get(h http.Handler, method, target, acceptEncoding string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, target, nil)
	if acceptEncoding != "" {
		r.Header.Set("Accept-Encoding", acceptEncoding)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestHandler(t *testing.T) {
	h := site(t)
	tests := []struct {
		name, target, encoding string
		status                 int
		body, cache, csp       string
		gzip                   bool
	}{
		{name: "root is the app", target: "/", status: 200, body: "<!doctype html>app", cache: noCache, csp: PagePolicy},
		{name: "an app route is the app", target: "/mail/a/INBOX/3", status: 200, body: "<!doctype html>app", cache: noCache, csp: PagePolicy},
		{name: "a root file is itself", target: "/theme-init.js", status: 200, body: "theme", cache: noCache, csp: PagePolicy},
		{name: "the worker is never stored", target: "/sw.js", status: 200, body: "worker", cache: noStore, csp: PagePolicy},
		{name: "the gzipped worker is never stored", target: "/sw.js", encoding: "gzip", status: 200, body: "gzipped worker", cache: noStore, csp: PagePolicy, gzip: true},
		{name: "an asset is kept for a year", target: "/assets/app-1.js", status: 200, body: "plain script", cache: immutable, csp: PagePolicy},
		{name: "gzip when taken", target: "/assets/app-1.js", encoding: "br, gzip", status: 200, body: "gzipped script", cache: immutable, csp: PagePolicy, gzip: true},
		{name: "not gzip when refused", target: "/assets/app-1.js", encoding: "gzip;q=0", status: 200, body: "plain script", cache: immutable, csp: PagePolicy},
		{name: "a file without a copy stays plain", target: "/assets/pic-1.png", encoding: "gzip", status: 200, body: "png", cache: immutable, csp: PagePolicy},
		{name: "a missing asset is a 404, never the app", target: "/assets/gone-1.js", status: 404, cache: immutable, csp: PagePolicy},
		{name: "the assets folder lists nothing", target: "/assets/", status: 200, body: "<!doctype html>app", cache: noCache, csp: PagePolicy},
		{name: "unknown API path is a 404, never the app", target: "/api/v2/x", status: 404},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := get(h, http.MethodGet, tt.target, tt.encoding)
			if w.Code != tt.status {
				t.Fatalf("status = %d, want %d", w.Code, tt.status)
			}
			if tt.body != "" && w.Body.String() != tt.body {
				t.Errorf("body = %q, want %q", w.Body.String(), tt.body)
			}
			if got := w.Header().Get("Cache-Control"); got != tt.cache {
				t.Errorf("Cache-Control = %q, want %q", got, tt.cache)
			}
			if got := w.Header().Get("Content-Security-Policy"); got != tt.csp {
				t.Errorf("CSP = %q, want %q", got, tt.csp)
			}
			if got := w.Header().Get("Content-Encoding") == "gzip"; got != tt.gzip {
				t.Errorf("gzip = %v, want %v", got, tt.gzip)
			}
		})
	}
}

func TestGzippedCopyKeepsTheType(t *testing.T) {
	w := get(site(t), http.MethodGet, "/assets/app-1.js", "gzip")
	if got := w.Header().Get("Content-Type"); got != "text/javascript; charset=utf-8" {
		t.Errorf("Content-Type = %q", got)
	}
}

func TestOnlyReads(t *testing.T) {
	w := get(site(t), http.MethodPost, "/", "")
	if w.Code != http.StatusMethodNotAllowed {
		t.Errorf("status = %d, want 405", w.Code)
	}
}

func TestPathsStayInside(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "site")
	if err := os.Mkdir(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "index.html"), []byte("app"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "secret"), []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	h, err := Handler(root)
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.URL.Path = "/../secret"
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Body.String() == "secret" {
		t.Error("served a file outside the site")
	}
}

func TestStartFailsWithoutAnApp(t *testing.T) {
	if _, err := Handler(t.TempDir()); err == nil {
		t.Error("no error for a folder without index.html")
	}
}

func TestSecurityHeaders(t *testing.T) {
	h := SecurityHeaders(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	w := get(h, http.MethodGet, "/api/v1/accounts", "")
	want := map[string]string{"X-Content-Type-Options": "nosniff", "Referrer-Policy": "no-referrer", "X-Frame-Options": "DENY"}
	for name, value := range want {
		if got := w.Header().Get(name); got != value {
			t.Errorf("%s = %q, want %q", name, got, value)
		}
	}
}

// TestPagePolicyAllowsInstalling: default-src 'none' would otherwise block the worker and the
// manifest.
func TestPagePolicyAllowsInstalling(t *testing.T) {
	for _, directive := range []string{"worker-src 'self'", "manifest-src 'self'"} {
		if !strings.Contains(PagePolicy, directive+";") && !strings.HasSuffix(PagePolicy, directive) {
			t.Errorf("PagePolicy has no %q", directive)
		}
	}
}

// directives splits a policy into its directives by name.
func directives(policy string) map[string]string {
	out := map[string]string{}
	for d := range strings.SplitSeq(policy, ";") {
		d = strings.TrimSpace(d)
		name, _, _ := strings.Cut(d, " ")
		out[name] = d
	}
	return out
}

// TestHumanCheckPolicy: with the human check on, the page may load Cloudflare's script and frame
// and nothing else changes; off, the page keeps PagePolicy.
func TestHumanCheckPolicy(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("app"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		opts []Option
		want string
	}{
		{name: "off", want: PagePolicy},
		{name: "on", opts: []Option{WithHumanCheck()}, want: HumanCheckPolicy},
	} {
		h, err := Handler(dir, tc.opts...)
		if err != nil {
			t.Fatal(err)
		}
		if got := get(h, http.MethodGet, "/", "").Header().Get("Content-Security-Policy"); got != tc.want {
			t.Errorf("%s: policy %q", tc.name, got)
		}
	}

	off, on := directives(PagePolicy), directives(HumanCheckPolicy)
	if len(off) != len(on) {
		t.Fatalf("%d directives with the check, %d without", len(on), len(off))
	}
	for name, d := range off {
		want := d
		if name == "script-src" || name == "frame-src" {
			want = d + " https://challenges.cloudflare.com"
		}
		if on[name] != want {
			t.Errorf("with the check %q, want %q", on[name], want)
		}
	}
	if strings.Contains(PagePolicy, "cloudflare") {
		t.Error("the policy without the check names Cloudflare")
	}
}
