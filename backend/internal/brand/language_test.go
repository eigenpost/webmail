package brand

import (
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/config"
)

// languageConfig has an address with a brand language (example.org, Arabic),
// one with a brand but no language (example.net), and example.com with no
// brand at all.
func languageConfig(t *testing.T) *config.Config {
	t.Helper()
	path := filepath.Join(t.TempDir(), "eigenpost.yaml")
	yaml := `
servers:
  - domains: ["example.org"]
    webmail: "https://mail.example.org"
    imap: {host: imap.example.org, port: 993, tls: tls}
    smtp: {host: smtp.example.org, port: 465, tls: tls}
    brand: {name: "Example Org", language: "ar"}
  - domains: ["example.net"]
    webmail: "https://mail.example.net"
    imap: {host: imap.example.net, port: 993, tls: tls}
    smtp: {host: smtp.example.net, port: 465, tls: tls}
    brand: {name: "Example Net"}
  - domains: ["example.com"]
    webmail: "https://mail.example.com"
    imap: {host: imap.example.com, port: 993, tls: tls}
    smtp: {host: smtp.example.com, port: 465, tls: tls}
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

func TestBrandScriptHostLanguage(t *testing.T) {
	t.Parallel()
	h := Handler(languageConfig(t), "")
	for _, tc := range []struct{ host, want string }{
		{"mail.example.org", `window.eigenpostHostLanguage="ar";`},
		{"mail.example.net", "window.eigenpostHostLanguage=null;"},
		{"mail.example.com", "window.eigenpostHostLanguage=null;"},
		{"unknown.example.com", "window.eigenpostHostLanguage=null;"},
	} {
		body := get(h, tc.host, "/brand.js").Body.String()
		// The language line comes first, so the page's language is set
		// before the brand script runs.
		if !strings.HasPrefix(body, tc.want+"\n") {
			t.Errorf("%s: script starts %.80q, want %q", tc.host, body, tc.want)
		}
	}
}

// languageHarness gives the script a browser's language list and a copy of
// the preferences, then prints the language and direction it set.
const languageHarness = `
const prefs = process.env.PREFS;
const store = new Map(prefs === undefined ? [] : [['imapio-preferences', prefs]]);
globalThis.window = globalThis;
Object.defineProperty(globalThis, 'navigator', {value: {languages: JSON.parse(process.env.LANGS)}, configurable: true});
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
console.log(JSON.stringify({lang: document.documentElement.lang, dir: document.documentElement.dir}));
`

type languageResult struct {
	Lang string `json:"lang"`
	Dir  string `json:"dir"`
}

// runLanguageScript runs the script served at host in Node, with prefs as
// this device's copy of the preferences ("" for none) and browser as the
// browser's language list.
func runLanguageScript(t *testing.T, h http.Handler, host, prefs string, browser []string) languageResult {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	dir := t.TempDir()
	script := filepath.Join(dir, "brand.js")
	if err := os.WriteFile(script, get(h, host, "/brand.js").Body.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	run := filepath.Join(dir, "run.js")
	if err := os.WriteFile(run, []byte(languageHarness), 0o600); err != nil {
		t.Fatal(err)
	}
	if browser == nil {
		browser = []string{}
	}
	langs, err := json.Marshal(browser)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), node, run, script)
	cmd.Env = append(os.Environ(), "LANGS="+string(langs))
	if prefs != "" {
		cmd.Env = append(cmd.Env, "PREFS="+prefs)
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	var res languageResult
	if err := json.Unmarshal(out, &res); err != nil {
		t.Fatalf("output %q: %v", out, err)
	}
	return res
}

// TestBrandScriptLanguageVectors: the page's first language is this device's
// copy of the person's choice (unsaved over saved), then the address's, then
// the browser's list by the same aliases as the server, then English.
func TestBrandScriptLanguageVectors(t *testing.T) {
	t.Parallel()
	h := Handler(languageConfig(t), "")
	const arabic, plain = "mail.example.org", "mail.example.com"
	for _, tc := range []struct {
		name, host, prefs string
		browser           []string
		want              string
	}{
		{name: "saved choice over the address", host: arabic, prefs: `{"prefs":{"language":"de"}}`, browser: []string{"fr"}, want: "de"},
		{name: "unsaved choice over the saved one", host: arabic, prefs: `{"prefs":{"language":"de"},"pending":{"language":"fr"}}`, want: "fr"},
		{name: "unsaved removal over the saved choice", host: arabic, prefs: `{"prefs":{"language":"de"},"pending":{"language":null}}`, want: "ar"},
		{name: "a choice that isn't shipped", host: arabic, prefs: `{"prefs":{"language":"xx"}}`, browser: []string{"de"}, want: "ar"},
		{name: "unreadable preferences", host: arabic, prefs: `{not json`, browser: []string{"de"}, want: "ar"},
		{name: "the address over the browser", host: arabic, browser: []string{"de-DE"}, want: "ar"},
		{name: "a brand without a language", host: "mail.example.net", browser: []string{"de-DE"}, want: "de"},
		{name: "the first browser language that matches", host: plain, browser: []string{"de-AT", "en"}, want: "de"},
		{name: "Portuguese of any region", host: plain, browser: []string{"pt-PT"}, want: "pt-BR"},
		{name: "Traditional Chinese is skipped", host: plain, browser: []string{"zh-TW", "ja"}, want: "ja"},
		{name: "Simplified Chinese", host: plain, browser: []string{"zh-CN"}, want: "zh-Hans"},
		{name: "Simplified Chinese by script", host: plain, browser: []string{"zh-Hans-SG"}, want: "zh-Hans"},
		{name: "underscore for dash", host: plain, browser: []string{"de_CH"}, want: "de"},
		{name: "any case", host: plain, browser: []string{"AR-eg"}, want: "ar"},
		{name: "nothing shipped", host: plain, browser: []string{"nl", "sv"}, want: "en"},
		{name: "no browser list", host: plain, want: "en"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := runLanguageScript(t, h, tc.host, tc.prefs, tc.browser)
			wantDir := "ltr"
			if tc.want == "ar" {
				wantDir = "rtl"
			}
			if res.Lang != tc.want || res.Dir != wantDir {
				t.Errorf("lang %q dir %q, want %q %q", res.Lang, res.Dir, tc.want, wantDir)
			}
		})
	}
}
