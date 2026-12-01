package brand

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/imapio/webmail/backend/internal/config"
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
	h := Handler(testConfig(t), "")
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
	h := Handler(cfg, "")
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

// TestBrandForHost: a branded address gets its brand, in any case; another
// address, and the same name with a port the webmail doesn't have, get none.
func TestBrandForHost(t *testing.T) {
	cfg := testConfig(t)
	for _, host := range []string{"mail.example.org", "MAIL.Example.org"} {
		if b := cfg.BrandForHost(host); b == nil || b.Name != "Example </script> Co" {
			t.Errorf("BrandForHost(%q) = %+v, want the example.org brand", host, b)
		}
	}
	for _, host := range []string{"mail.example.net", "example.org", ""} {
		if b := cfg.BrandForHost(host); b != nil {
			t.Errorf("BrandForHost(%q) = %+v, want none", host, b)
		}
	}
}

// pageResult is what the served script leaves behind in a browser.
type pageResult struct {
	Brand  *struct{ Name string } `json:"brand"`
	Title  string                 `json:"title"`
	Stored *string                `json:"stored"`
}

// harness stands in for the few browser objects the script touches, then
// prints what it applied and what the browser keeps.
const harness = `
const stored = process.env.STORED;
const store = new Map(stored === undefined ? [] : [['imapio-brand', stored]]);
globalThis.window = globalThis;
globalThis.localStorage = {
  getItem: k => store.has(k) ? store.get(k) : null,
  setItem: (k, v) => store.set(k, String(v)),
  removeItem: k => store.delete(k),
};
globalThis.document = {
  title: '',
  documentElement: {},
  head: {appendChild() {}},
  getElementById: () => null,
  createElement: () => ({}),
  querySelector: () => null,
};
require('vm').runInThisContext(require('fs').readFileSync(process.argv[2], 'utf8'));
console.log(JSON.stringify({brand: window.imapioBrand, title: document.title, stored: store.has('imapio-brand') ? store.get('imapio-brand') : null}));
`

// runBrandScript runs the script served at host in Node, with stored as the
// brand an earlier sign-in kept ("" for none).
func runBrandScript(t *testing.T, h http.Handler, host, stored string) pageResult {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed; the script's text is checked by TestBrandScriptPrefersStored")
	}
	dir := t.TempDir()
	script := filepath.Join(dir, "brand.js")
	if err := os.WriteFile(script, get(h, host, "/brand.js").Body.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	run := filepath.Join(dir, "run.js")
	if err := os.WriteFile(run, []byte(harness), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), node, run, script)
	cmd.Env = os.Environ()
	if stored != "" {
		cmd.Env = append(cmd.Env, "STORED="+stored)
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	var res pageResult
	if err := json.Unmarshal(out, &res); err != nil {
		t.Fatalf("output %q: %v", out, err)
	}
	return res
}

// TestBrandScriptPrefersStored: the brand an earlier sign-in at this address
// stored is the person's, more specific than the address's, so the script
// reads it first and falls back on the address's brand.
func TestBrandScriptPrefersStored(t *testing.T) {
	body := get(Handler(testConfig(t), ""), "mail.example.org", "/brand.js").Body.String()
	if !strings.Contains(body, "localStorage.getItem('imapio-brand')") || !strings.Contains(body, "if(b==null)b=window.imapioHostBrand;") {
		t.Errorf("the stored brand isn't read before the address's:\n%s", body)
	}
	if strings.Contains(body, "setItem") || strings.Contains(body, "removeItem") {
		t.Errorf("the script changes what the browser keeps; only signing in does:\n%s", body)
	}
}

// TestBrandScriptVectors runs the served script for the rows where no one has
// signed in yet: what an earlier sign-in stored shows, else the address's
// brand, else the default. The script never changes what is stored.
func TestBrandScriptVectors(t *testing.T) {
	h := Handler(testConfig(t), "")
	const other = `{"name":"Other Co"}`
	for _, tc := range []struct {
		name, host, stored string
		want               string // brand name shown, "" for the default look
	}{
		{name: "branded address, nothing stored", host: "mail.example.org", want: "Example </script> Co"},
		{name: "branded address, another brand stored", host: "mail.example.org", stored: other, want: "Other Co"},
		{name: "branded address, unreadable brand stored", host: "mail.example.org", stored: "{not json", want: "Example </script> Co"},
		{name: "unbranded address, nothing stored", host: "mail.example.net"},
		{name: "unbranded address, a brand stored", host: "mail.example.net", stored: other, want: "Other Co"},
		{name: "unbranded address, unreadable brand stored", host: "mail.example.net", stored: "{not json"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := runBrandScript(t, h, tc.host, tc.stored)
			switch {
			case tc.want == "" && (res.Brand != nil || res.Title != "Imapio"):
				t.Errorf("shown %+v, title %q; want the default look", res.Brand, res.Title)
			case tc.want != "" && (res.Brand == nil || res.Brand.Name != tc.want || res.Title != tc.want):
				t.Errorf("shown %+v, title %q; want %q", res.Brand, res.Title, tc.want)
			}
			var stored string
			if res.Stored != nil {
				stored = *res.Stored
			}
			if stored != tc.stored {
				t.Errorf("stored %q, want it unchanged (%q)", stored, tc.stored)
			}
		})
	}
}
