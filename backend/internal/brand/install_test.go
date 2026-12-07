package brand

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/config"
)

// installSetup is a config with a branded address that has an icon (mail.example.org), one with a
// brand but no icon (mail.example.com), and a web directory holding Eigenpost's iOS icon.
func installSetup(t *testing.T) (cfg *config.Config, icon []byte, webDir string) {
	t.Helper()
	dir := t.TempDir()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewNRGBA(image.Rect(0, 0, 512, 512))); err != nil {
		t.Fatal(err)
	}
	icon = buf.Bytes()
	if err := os.WriteFile(filepath.Join(dir, "icon.png"), icon, 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "eigenpost.yaml")
	yaml := `
servers:
  - domains: ["example.org"]
    webmail: "https://mail.example.org"
    imap: {host: imap.example.org, port: 993, tls: tls}
    smtp: {host: smtp.example.org, port: 465, tls: tls}
    brand: {name: "Example Co", icon: "icon.png", accent: "#0a66c2"}
  - domains: ["example.com"]
    webmail: "https://mail.example.com"
    imap: {host: imap.example.com, port: 993, tls: tls}
    smtp: {host: smtp.example.com, port: 465, tls: tls}
    brand: {name: "Plain Co"}
`
	if err := os.WriteFile(path, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	webDir = filepath.Join(dir, "web")
	if err := os.MkdirAll(filepath.Join(webDir, "icons"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(webDir, "icons", "apple-touch-icon.png"), []byte("eigenpost icon"), 0o600); err != nil {
		t.Fatal(err)
	}
	return cfg, icon, webDir
}

func TestManifest(t *testing.T) {
	t.Parallel()
	cfg, _, webDir := installSetup(t)
	h := Handler(cfg, webDir)
	iconURL := cfg.BrandFor("example.org").IconURL()
	eigenpost := []manifestIcon{
		{Src: "/icons/icon-192.png", Sizes: "192x192", Type: "image/png", Purpose: "any"},
		{Src: "/icons/icon-512.png", Sizes: "512x512", Type: "image/png", Purpose: "any"},
		{Src: "/icons/icon-maskable-512.png", Sizes: "512x512", Type: "image/png", Purpose: "maskable"},
	}
	for _, tc := range []struct {
		name, host, wantName, wantTheme string
		wantIcons                       []manifestIcon
	}{
		{"branded host", "mail.example.org", "Example Co", "#0a66c2",
			[]manifestIcon{{Src: iconURL, Sizes: "512x512", Type: "image/png", Purpose: "any"}}},
		{"brand without an icon", "mail.example.com", "Plain Co", "#000000", eigenpost},
		{"unbranded host", "mail.example.net", "Eigenpost", "#000000", eigenpost},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := get(h, tc.host, "/manifest.webmanifest")
			if w.Code != http.StatusOK {
				t.Fatalf("code %d", w.Code)
			}
			if got := w.Header().Get("Content-Type"); got != "application/manifest+json" {
				t.Errorf("Content-Type = %q", got)
			}
			if got := w.Header().Get("Cache-Control"); got != "no-store" {
				t.Errorf("Cache-Control = %q", got)
			}
			var m manifest
			if err := json.Unmarshal(w.Body.Bytes(), &m); err != nil {
				t.Fatal(err)
			}
			want := manifest{
				ID: "/", Name: tc.wantName, ShortName: tc.wantName, StartURL: "/mail", Scope: "/",
				Display: "standalone", ThemeColor: tc.wantTheme, BackgroundColor: "#ffffff", Icons: tc.wantIcons,
				ProtocolHandlers: []protocolHandler{{Protocol: "mailto", URL: "/compose?mailto=%s"}},
			}
			if !reflect.DeepEqual(m, want) {
				t.Errorf("manifest =\n%+v\nwant\n%+v", m, want)
			}
		})
	}
}

// TestManifestFieldNames pins the names the browser reads, which a Go struct could drift from.
func TestManifestFieldNames(t *testing.T) {
	t.Parallel()
	cfg, _, webDir := installSetup(t)
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(get(Handler(cfg, webDir), "mail.example.org", "/manifest.webmanifest").Body.Bytes(), &fields); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"id", "name", "short_name", "start_url", "scope", "display", "theme_color", "background_color", "icons", "protocol_handlers"} {
		if _, ok := fields[name]; !ok {
			t.Errorf("no %q", name)
		}
	}
	if len(fields) != 10 {
		t.Errorf("%d fields, want 10", len(fields))
	}
}

func TestBrandIconRoute(t *testing.T) {
	t.Parallel()
	cfg, icon, webDir := installSetup(t)
	h := Handler(cfg, webDir)
	w := get(h, "mail.example.net", cfg.BrandFor("example.org").IconURL())
	if w.Code != http.StatusOK || !bytes.Equal(w.Body.Bytes(), icon) {
		t.Fatalf("code %d, %d bytes", w.Code, w.Body.Len())
	}
	for name, want := range map[string]string{
		"Content-Type":           "image/png",
		"Cache-Control":          "public, max-age=31536000, immutable",
		"X-Content-Type-Options": "nosniff",
	} {
		if got := w.Header().Get(name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	if code := get(h, "mail.example.org", "/brand/icon/0000").Code; code != http.StatusNotFound {
		t.Errorf("unknown hash: %d", code)
	}
}

func TestAppleTouchIcon(t *testing.T) {
	t.Parallel()
	cfg, icon, webDir := installSetup(t)
	for _, tc := range []struct {
		name, host, webDir string
		code               int
		body               []byte
	}{
		{"branded host", "mail.example.org", webDir, http.StatusOK, icon},
		{"brand without an icon", "mail.example.com", webDir, http.StatusOK, []byte("eigenpost icon")},
		{"unbranded host", "mail.example.net", webDir, http.StatusOK, []byte("eigenpost icon")},
		{"no web directory", "mail.example.net", "", http.StatusNotFound, nil},
		{"web directory without the icon", "mail.example.net", t.TempDir(), http.StatusNotFound, nil},
		{"branded host without a web directory", "mail.example.org", "", http.StatusOK, icon},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := get(Handler(cfg, tc.webDir), tc.host, "/apple-touch-icon.png")
			if w.Code != tc.code {
				t.Fatalf("code %d, want %d", w.Code, tc.code)
			}
			if tc.code != http.StatusOK {
				return
			}
			if !bytes.Equal(w.Body.Bytes(), tc.body) {
				t.Errorf("body is %d bytes, not the expected %d", w.Body.Len(), len(tc.body))
			}
			if got := w.Header().Get("Content-Type"); got != "image/png" {
				t.Errorf("Content-Type = %q", got)
			}
			if got := w.Header().Get("Cache-Control"); got != "no-store" {
				t.Errorf("Cache-Control = %q", got)
			}
		})
	}
}
