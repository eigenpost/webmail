package i18n

import (
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

// choose is the whole choosing rule, browser list included, as the page runs
// it. The server never has a browser list, so Choose stops after the
// preference and the address; the rest is Match over the browser's tags, in
// order. Building it here from the two lets one table hold every row.
func choose(preference, host string, browser []string) string {
	for _, tag := range []string{preference, host} {
		if _, ok := Match(tag); ok {
			return Choose(preference, host)
		}
	}
	for _, tag := range browser {
		if code, ok := Match(tag); ok {
			return code
		}
	}
	return Choose(preference, host)
}

func TestChoose(t *testing.T) {
	tests := []struct {
		preference, host string
		browser          []string
		want             string
	}{
		{"de", "ar", []string{"fr"}, "de"},
		{"", "ar", []string{"de-DE"}, "ar"},
		{"", "", []string{"de-AT", "en"}, "de"},
		{"", "", []string{"pt-PT"}, "pt-BR"},
		{"", "", []string{"zh-TW", "ja"}, "ja"},
		{"", "", []string{"zh-CN"}, "zh-Hans"},
		{"", "", []string{"nl", "sv"}, "en"},
		{"xx", "", []string{"es-MX"}, "es"},
		{"", "xx", nil, "en"},
		{"", "", []string{"AR-eg"}, "ar"},
	}
	for _, tt := range tests {
		if got := choose(tt.preference, tt.host, tt.browser); got != tt.want {
			t.Errorf("choose(%q, %q, %q) = %q, want %q", tt.preference, tt.host, tt.browser, got, tt.want)
		}
	}
}

// TestChoose_NoBrowser is the rule as system mail runs it, with nothing to
// learn from a browser.
func TestChoose_NoBrowser(t *testing.T) {
	tests := []struct{ preference, host, want string }{
		{"de", "ar", "de"},
		{"", "ar", "ar"},
		{"", "xx", "en"},
		{"xx", "", "en"},
		{"xx", "ar", "ar"},
		{"", "", "en"},
		{"xx", "yy", "en"},
		{"de-AT", "", "de"},
		{"", "pt-PT", "pt-BR"},
		{"zh-TW", "ja", "ja"},
		{"EN", "ar", "en"},
	}
	for _, tt := range tests {
		if got := Choose(tt.preference, tt.host); got != tt.want {
			t.Errorf("Choose(%q, %q) = %q, want %q", tt.preference, tt.host, got, tt.want)
		}
	}
}

func TestMatch(t *testing.T) {
	tests := []struct {
		tag  string
		want string // "" for no match
	}{
		// Exact, in any case and with _ for -.
		{"de", "de"},
		{"DE", "de"},
		{"pt-BR", "pt-BR"},
		{"pt-br", "pt-BR"},
		{"PT_br", "pt-BR"},
		{"zh-Hans", "zh-Hans"},
		{"ZH_HANS", "zh-Hans"},
		{" ar ", "ar"},
		// By the first subtag.
		{"de-AT", "de"},
		{"de_CH", "de"},
		{"en-GB", "en"},
		{"AR-eg", "ar"},
		{"es-MX", "es"},
		{"fr-CA", "fr"},
		// Portuguese of any region.
		{"pt", "pt-BR"},
		{"pt-PT", "pt-BR"},
		{"pt_AO", "pt-BR"},
		// Chinese only where Simplified is the script.
		{"zh", "zh-Hans"},
		{"zh-CN", "zh-Hans"},
		{"zh_cn", "zh-Hans"},
		{"zh-SG", "zh-Hans"},
		{"zh-Hans-CN", "zh-Hans"},
		{"zh-hans-sg", "zh-Hans"},
		{"zh-TW", ""},
		{"zh-HK", ""},
		{"zh-Hant", ""},
		{"zh-Hant-TW", ""},
		{"zh-MO", ""},
		// Not shipped.
		{"nl", ""},
		{"nl-NL", ""},
		{"sv", ""},
		{"xx", ""},
		{"", ""},
		{"  ", ""},
		{"-", ""},
	}
	for _, tt := range tests {
		got, ok := Match(tt.tag)
		if ok != (tt.want != "") || got != tt.want {
			t.Errorf("Match(%q) = %q, %v; want %q", tt.tag, got, ok, tt.want)
		}
	}
}

func TestPluralCategory(t *testing.T) {
	tests := []struct {
		codes []string
		n     uint64
		want  string
	}{
		{[]string{"en", "de", "es", "it"}, 1, One},
		{[]string{"en", "de", "es", "it"}, 0, Other},
		{[]string{"en", "de", "es", "it"}, 2, Other},
		{[]string{"en", "de", "es", "it"}, 5, Other},
		{[]string{"fr", "pt-BR"}, 0, One},
		{[]string{"fr", "pt-BR"}, 1, One},
		{[]string{"fr", "pt-BR"}, 2, Other},
		{[]string{"fr", "es", "it", "pt-BR"}, 1000000, Many},
		{[]string{"ar"}, 0, Zero},
		{[]string{"ar"}, 1, One},
		{[]string{"ar"}, 2, Two},
		{[]string{"ar"}, 3, Few},
		{[]string{"ar"}, 10, Few},
		{[]string{"ar"}, 11, Many},
		{[]string{"ar"}, 99, Many},
		{[]string{"ar"}, 100, Other},
		{[]string{"ar"}, 102, Other},
		{[]string{"ru"}, 1, One},
		{[]string{"ru"}, 21, One},
		{[]string{"ru"}, 2, Few},
		{[]string{"ru"}, 4, Few},
		{[]string{"ru"}, 22, Few},
		{[]string{"ru"}, 5, Many},
		{[]string{"ru"}, 11, Many},
		{[]string{"ru"}, 12, Many},
		{[]string{"pl"}, 1, One},
		{[]string{"pl"}, 2, Few},
		{[]string{"pl"}, 4, Few},
		{[]string{"pl"}, 22, Few},
		{[]string{"pl"}, 5, Many},
		{[]string{"pl"}, 12, Many},
		{[]string{"pl"}, 21, Many},
		{[]string{"tr"}, 1, One},
		{[]string{"tr"}, 2, Other},
		{[]string{"zh-Hans", "ja", "ko"}, 0, Other},
		{[]string{"zh-Hans", "ja", "ko"}, 1, Other},
		{[]string{"zh-Hans", "ja", "ko"}, 2, Other},
	}
	for _, tt := range tests {
		for _, code := range tt.codes {
			got := PluralCategory(code, tt.n)
			if got != tt.want {
				t.Errorf("PluralCategory(%q, %d) = %q, want %q", code, tt.n, got, tt.want)
			}
			// A category a language picks must be one its translators are
			// told to write, or the phrase would never be found.
			categories, ok := PluralCategories(code)
			if !ok || !slices.Contains(categories, got) {
				t.Errorf("PluralCategories(%q) = %v, %v; lacks %q", code, categories, ok, got)
			}
		}
	}
}

// Every shipped language needs plural rules, or its plural phrases would be
// read by English's.
func TestPluralCategories_EveryShippedCode(t *testing.T) {
	for _, code := range Shipped() {
		categories, ok := PluralCategories(code)
		if !ok || !slices.Contains(categories, Other) {
			t.Errorf("PluralCategories(%q) = %v, %v; want rules with other", code, categories, ok)
		}
	}
	if _, ok := PluralCategories("xx"); ok {
		t.Error("PluralCategories(xx) has rules")
	}
	if got := PluralCategory("xx", 1); got != One {
		t.Errorf("PluralCategory(xx, 1) = %q, want English's %q", got, One)
	}
}

func testCatalog(t *testing.T) *Catalog {
	t.Helper()
	c, err := Load(fstest.MapFS{
		"en.json": {Data: []byte(`{
			"greet": "Hello {{name}}",
			"two": "{{a}} and {{b}}",
			"only": "English only",
			"msg_one": "{{count}} message",
			"msg_other": "{{count}} messages",
			"plain": "{{count}} items"
		}`)},
		"de.json": {Data: []byte(`{
			"greet": "Hallo {{name}}",
			"msg_one": "{{count}} Nachricht",
			"msg_other": "{{count}} Nachrichten"
		}`)},
		"ar.json": {Data: []byte(`{
			"msg_zero": "zero {{count}}",
			"msg_other": "other {{count}}"
		}`)},
	})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestT(t *testing.T) {
	c := testCatalog(t)
	tests := []struct {
		name, lang, key string
		values          map[string]any
		want            string
	}{
		{"own phrase", "de", "greet", map[string]any{"name": "Alice"}, "Hallo Alice"},
		{"phrase the language lacks reads English", "de", "only", nil, "English only"},
		{"unshipped language reads English", "xx", "greet", map[string]any{"name": "Bob"}, "Hello Bob"},
		{"empty language reads English", "", "only", nil, "English only"},
		{"key nowhere comes back as itself", "de", "missing.key", nil, "missing.key"},
		{"missing value left as written", "de", "greet", nil, "Hallo {{name}}"},
		{"one of two values missing", "en", "two", map[string]any{"a": "x"}, "x and {{b}}"},
		{"values of any type", "en", "two", map[string]any{"a": 1, "b": true}, "1 and true"},

		{"plural one", "de", "msg", map[string]any{"count": 1}, "1 Nachricht"},
		{"plural other", "de", "msg", map[string]any{"count": 5}, "5 Nachrichten"},
		{"plural zero by the language's rules", "ar", "msg", map[string]any{"count": 0}, "zero 0"},
		{"negative counts by its size", "de", "msg", map[string]any{"count": -1}, "-1 Nachricht"},
		{"whole float counts", "de", "msg", map[string]any{"count": 1.0}, "1 Nachricht"},
		{"fraction takes other", "en", "msg", map[string]any{"count": 1.5}, "1.5 messages"},
		{"count of another type takes other", "en", "msg", map[string]any{"count": "1"}, "1 messages"},
		{"unsigned count", "en", "msg", map[string]any{"count": uint8(1)}, "1 message"},
		{"plural in a language that lacks it reads English", "xx", "msg", map[string]any{"count": 1}, "1 message"},
		{"count on a phrase without plural forms", "de", "plain", map[string]any{"count": 1}, "1 items"},
		// A language missing the form its rules pick still has its own
		// "other", which reads better than switching to English mid-screen.
		{"missing form falls back to the language's other", "ar", "msg", map[string]any{"count": 3}, "other 3"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := c.T(tt.lang, tt.key, tt.values); got != tt.want {
				t.Errorf("T(%q, %q, %v) = %q, want %q", tt.lang, tt.key, tt.values, got, tt.want)
			}
		})
	}
}

func TestLoad_Refuses(t *testing.T) {
	tests := []struct {
		name string
		fsys fstest.MapFS
	}{
		{"no English", fstest.MapFS{"de.json": {Data: []byte(`{}`)}}},
		{"not an object", fstest.MapFS{"en.json": {Data: []byte(`[]`)}}},
		{"nested", fstest.MapFS{"en.json": {Data: []byte(`{"a":{"b":"c"}}`)}}},
		{"not a string", fstest.MapFS{"en.json": {Data: []byte(`{"a":1}`)}}},
		{"broken", fstest.MapFS{"en.json": {Data: []byte(`{`)}}},
	}
	for _, tt := range tests {
		if _, err := Load(tt.fsys); err == nil {
			t.Errorf("%s: loaded", tt.name)
		}
	}
}

func TestPlaceholders(t *testing.T) {
	tests := []struct {
		s    string
		want []string
	}{
		{"no placeholders", nil},
		{"{{a}} and {{ b }}", []string{"a", "b"}},
		{"{{- raw}}", []string{"raw"}},
		{"{{n, number}}", []string{"n"}},
	}
	for _, tt := range tests {
		if got := Placeholders(tt.s); !slices.Equal(got, tt.want) {
			t.Errorf("Placeholders(%q) = %q, want %q", tt.s, got, tt.want)
		}
	}
}

func TestShipped(t *testing.T) {
	want := []string{"ar", "de", "en", "es", "fr", "it", "ja", "ko", "pl", "pt-BR", "ru", "tr", "zh-Hans"}
	if got := Shipped(); !slices.Equal(got, want) {
		t.Fatalf("Shipped() = %q, want %q", got, want)
	}
	for _, code := range want {
		if Name(code) == "" {
			t.Errorf("Name(%q) is empty", code)
		}
		if got, want := IsRTL(code), code == "ar"; got != want {
			t.Errorf("IsRTL(%q) = %v, want %v", code, got, want)
		}
	}
	if got := Name("en"); got != "English" {
		t.Errorf("Name(en) = %q", got)
	}
	if got := Name("xx"); got != "" {
		t.Errorf("Name(xx) = %q, want none", got)
	}
	if IsRTL("xx") {
		t.Error("IsRTL(xx)")
	}
}

// The built-in phrases are what system mail reads; every language must have
// every English phrase, with the same placeholders, so no mail goes out half
// in English or with a gap. Plural forms differ by language and are checked
// by cmd/i18ncheck's own test, which knows each language's categories.
func TestShippedCatalogsComplete(t *testing.T) {
	english, ok := defaultCatalog.Phrases(source)
	if !ok {
		t.Fatal("no English")
	}
	for _, code := range Shipped() {
		phrases, _ := defaultCatalog.Phrases(code)
		for key, en := range english {
			if isPluralForm(key) {
				continue
			}
			text, ok := phrases[key]
			if !ok {
				t.Errorf("%s: missing %s", code, key)
				continue
			}
			got, want := Placeholders(text), Placeholders(en)
			slices.Sort(got)
			slices.Sort(want)
			if !slices.Equal(got, want) {
				t.Errorf("%s: %s has placeholders %q, English has %q", code, key, got, want)
			}
		}
		for key := range phrases {
			if _, ok := english[key]; !ok && !isPluralForm(key) {
				t.Errorf("%s: %s is not an English key", code, key)
			}
		}
	}
}

func isPluralForm(key string) bool {
	i := strings.LastIndexByte(key, '_')
	return i > 0 && IsPluralCategory(key[i+1:])
}
