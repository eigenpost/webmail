package brand

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/imapio/imapio/backend/internal/config"
)

func testConfig(t *testing.T) *config.Config {
	t.Helper()
	dir := t.TempDir()
	logo := `<svg xmlns="http://www.w3.org/2000/svg"></svg>`
	if err := os.WriteFile(filepath.Join(dir, "logo.svg"), []byte(logo), 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "imapio.yaml")
	yaml := `
servers:
  - domains: ["example.org"]
    webmail: "https://mail.example.org"
    imap: {host: imap.example.org, port: 993, tls: tls}
    smtp: {host: smtp.example.org, port: 465, tls: tls}
    brand: {name: "Example </script> Co", logo: "logo.svg", accent: "#0a66c2"}
`
	if err := os.WriteFile(path, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func get(h http.Handler, host, path string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodGet, path, nil)
	r.Host = host
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestBrandScript(t *testing.T) {
	h := Handler(testConfig(t))
	w := get(h, "mail.example.org", "/brand.js")
	body := w.Body.String()
	if !strings.Contains(body, `"logoUrl":"/brand/logo/`) || !strings.Contains(body, `"brand":"#0a66c2"`) {
		t.Errorf("branded host: %s", body)
	}
	if strings.Contains(body, "</script>") {
		t.Error("a brand name can break out of the script")
	}
	if got := w.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q", got)
	}
	other := get(h, "mail.example.net", "/brand.js").Body.String()
	if !strings.Contains(other, "window.imapioHostBrand=null;") || strings.Contains(other, "Example") {
		t.Errorf("other host learned something: %s", other)
	}
}

func TestLogo(t *testing.T) {
	cfg := testConfig(t)
	h := Handler(cfg)
	w := get(h, "mail.example.net", cfg.BrandFor("example.org").LogoURL)
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "image/svg+xml" {
		t.Fatalf("code %d, type %q", w.Code, w.Header().Get("Content-Type"))
	}
	if !strings.Contains(w.Header().Get("Content-Security-Policy"), "sandbox") {
		t.Error("an SVG opened directly must be sandboxed")
	}
	if code := get(h, "x", "/brand/logo/0000").Code; code != http.StatusNotFound {
		t.Errorf("unknown hash: %d", code)
	}
}
