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

	"github.com/eigenpost/webmail/backend/internal/config"
)

func testConfig(t *testing.T) *config.Config {
	t.Helper()
	dir := t.TempDir()
	logo := `<svg xmlns="http://www.w3.org/2000/svg"></svg>`
	if err := os.WriteFile(filepath.Join(dir, "logo.svg"), []byte(logo), 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "eigenpost.yaml")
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
	t.Parallel()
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
	if !strings.Contains(other, "window.eigenpostHostBrand=null;") || strings.Contains(other, "Example") {
		t.Errorf("other host learned something: %s", other)
	}
}

func TestLogo(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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
	// Icon is the tab icon's address, and CSS the brand's style sheet.
	Icon string `json:"icon"`
	CSS  string `json:"css"`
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
const link = {type: 'image/svg+xml', href: '/favicon.svg'};
let css = '';
globalThis.document = {
  title: '',
  documentElement: {},
  head: {appendChild(e) { css = e.textContent; }},
  getElementById: () => null,
  createElement: () => ({}),
  querySelector: () => link,
};
require('vm').runInThisContext(require('fs').readFileSync(process.argv[2], 'utf8'));
console.log(JSON.stringify({brand: window.eigenpostBrand, title: document.title, stored: store.has('imapio-brand') ? store.get('imapio-brand') : null, icon: link.href, css}));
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
	t.Parallel()
	body := get(Handler(testConfig(t), ""), "mail.example.org", "/brand.js").Body.String()
	if !strings.Contains(body, "localStorage.getItem('imapio-brand')") || !strings.Contains(body, "if(b==null)b=window.eigenpostHostBrand;") {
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
	t.Parallel()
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
			case tc.want == "" && (res.Brand != nil || res.Title != "Eigenpost"):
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

// TestBrandScriptTabIcon: the tab shows the brand's favicon, else its app
// icon, else Eigenpost's; never the wide logo. Each mode's surfaces go under that
// mode's selector.
func TestBrandScriptTabIcon(t *testing.T) {
	t.Parallel()
	h := Handler(testConfig(t), "")
	for _, tc := range []struct {
		name, host, stored, want string
	}{
		{name: "a logo but no favicon or icon", host: "mail.example.org", want: "/favicon.svg"},
		{name: "no brand", host: "mail.example.net", want: "/favicon.svg"},
		{name: "an icon", host: "mail.example.net", stored: `{"name":"A","logoUrl":"/brand/logo/1","iconUrl":"/brand/icon/2"}`, want: "/brand/icon/2"},
		{name: "a favicon and an icon", host: "mail.example.net", stored: `{"name":"A","logoUrl":"/brand/logo/1","iconUrl":"/brand/icon/2","faviconUrl":"/brand/favicon/3"}`, want: "/brand/favicon/3"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := runBrandScript(t, h, tc.host, tc.stored).Icon; got != tc.want {
				t.Errorf("tab icon %q, want %q", got, tc.want)
			}
		})
	}
	res := runBrandScript(t, h, "mail.example.net", `{"name":"A","light":{"brand":"#0a66c2","foreground":"#ffffff","text":"#0a66c2"},"surfacesLight":{"background":"#fbfaf7","card":"#ffffff"},"surfaces":{"background":"#030303"}}`)
	light, dark, _ := strings.Cut(res.CSS, ".dark.dark{")
	if !strings.Contains(light, ":root:not(.dark){") || !strings.Contains(light, "--background:#fbfaf7;") || !strings.Contains(light, "--card:#ffffff;") || !strings.Contains(light, "--brand:#0a66c2;") {
		t.Errorf("light block: %s", light)
	}
	if !strings.Contains(dark, "--background:#030303;") || strings.Contains(dark, "#fbfaf7") {
		t.Errorf("dark block: %s", dark)
	}
	if strings.Contains(res.CSS, "--logo-background") {
		t.Errorf("a plate is drawn behind the logo with none set: %s", res.CSS)
	}
}

// TestBrandScriptLogoBackground: each mode's logo plate goes under that mode's
// selector as --logo-background, and a mode without one gets none.
func TestBrandScriptLogoBackground(t *testing.T) {
	t.Parallel()
	h := Handler(testConfig(t), "")
	for _, tc := range []struct {
		name, stored, light, dark string // the plate in each block, "" for none
	}{
		{name: "both modes", stored: `{"name":"A","surfacesLight":{"logoBackground":"#1d2b3a"},"surfaces":{"logoBackground":"#f4f1ea"}}`, light: "#1d2b3a", dark: "#f4f1ea"},
		{name: "light only, which dark falls back to", stored: `{"name":"A","surfacesLight":{"background":"#fbfaf7","logoBackground":"#1d2b3a"},"surfaces":{"background":"#030303"}}`, light: "#1d2b3a", dark: "#1d2b3a"},
		{name: "dark only", stored: `{"name":"A","surfaces":{"logoBackground":"#f4f1ea"}}`, dark: "#f4f1ea"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			css := runBrandScript(t, h, "mail.example.net", tc.stored).CSS
			before, dark, _ := strings.Cut(css, ".dark.dark{")
			_, light, _ := strings.Cut(before, ":root:not(.dark){")
			for _, block := range []struct{ name, css, want string }{{"light", light, tc.light}, {"dark", dark, tc.dark}} {
				has := strings.Contains(block.css, "--logo-background:")
				if block.want == "" && has || block.want != "" && !strings.Contains(block.css, "--logo-background:"+block.want+";") {
					t.Errorf("%s block %q, want plate %q", block.name, block.css, block.want)
				}
			}
		})
	}
}
