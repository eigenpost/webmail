package config

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestBrandLanguage(t *testing.T) {
	for _, tc := range []struct {
		name, language string
		want           string // stored code, "" for none
		warns          bool
	}{
		{name: "shipped", language: "ar", want: "ar"},
		{name: "a region of a shipped language", language: "de-AT", want: "de"},
		{name: "any case", language: "PT-br", want: "pt-BR"},
		{name: "an alias", language: "zh-CN", want: "zh-Hans"},
		// Ignored rather than refused, so removing a language never stops a
		// server whose configuration still names it.
		{name: "not shipped", language: "xx", warns: true},
		{name: "a script that isn't shipped", language: "zh-TW", warns: true},
		{name: "unset", language: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			brand := `    brand: {name: "Example Co"`
			if tc.language != "" {
				brand += `, language: "` + tc.language + `"`
			}
			cfg, err := Parse([]byte(brandConfig(brand + "}")))
			if err != nil {
				t.Fatal(err)
			}
			b := cfg.BrandFor("example.org")
			if b == nil {
				t.Fatal("no brand")
			}
			if b.Language != tc.want {
				t.Errorf("Language = %q, want %q", b.Language, tc.want)
			}
			var warned []string
			for _, w := range cfg.Warnings() {
				if strings.Contains(w, "brand.language") {
					warned = append(warned, w)
				}
			}
			switch {
			case tc.warns && (len(warned) != 1 || !strings.Contains(warned[0], tc.language) || !strings.Contains(warned[0], "servers[0]")):
				t.Errorf("warnings %q, want one naming servers[0] and %q", cfg.Warnings(), tc.language)
			case !tc.warns && len(warned) != 0:
				t.Errorf("warnings %q, want none", warned)
			}
		})
	}
}

// The page learns the language from its own line in the brand script, so the
// brand's JSON doesn't carry it twice.
func TestBrandLanguageNotInBrandJSON(t *testing.T) {
	cfg, err := Parse([]byte(brandConfig(`    brand: {name: "Example Co", language: "ar"}`)))
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(cfg.BrandFor("example.org"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "language") || strings.Contains(string(data), `"ar"`) {
		t.Errorf("brand JSON %s carries the language", data)
	}
}
