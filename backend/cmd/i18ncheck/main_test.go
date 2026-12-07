package main

import (
	"os"
	"strings"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/i18n"
)

// TestShippedLanguagesPass runs the same check as the command over the
// locale files in the tree, so an incomplete or broken language fails the
// test suite and not only a manual run. The command lets a language ship
// with phrases missing; the suite doesn't, because a shipped language with
// gaps sends system mail half in English.
func TestShippedLanguagesPass(t *testing.T) {
	catalog, err := i18n.Load(os.DirFS("../../internal/i18n/locales"))
	if err != nil {
		t.Fatal(err)
	}
	english, ok := catalog.Phrases(source)
	if !ok {
		t.Fatal("no English")
	}
	sourceKeys := groupKeys(english)
	for _, code := range catalog.Codes() {
		phrases, _ := catalog.Phrases(code)
		r := check(code, phrases, sourceKeys)
		for _, e := range r.errors {
			t.Errorf("%s: %s", code, e)
		}
		for _, m := range r.missing {
			t.Errorf("%s: missing %s", code, m)
		}
		if r.present != len(sourceKeys) {
			t.Errorf("%s: %d of %d phrases", code, r.present, len(sourceKeys))
		}
	}
	// The files on disk are the ones built in.
	if got, want := strings.Join(catalog.Codes(), ","), strings.Join(i18n.Shipped(), ","); got != want {
		t.Errorf("locale files %s, built in %s", got, want)
	}
}

func TestCheck(t *testing.T) {
	english := groupKeys(map[string]string{
		"greet":     "Hello {{name}}",
		"msg_one":   "one message",
		"msg_other": "{{count}} messages",
	})
	tests := []struct {
		name        string
		code        string
		phrases     map[string]string
		errors      int
		missing     []string
		wantPresent int
	}{
		{"complete", "de", map[string]string{"greet": "Hallo {{name}}", "msg_one": "eine", "msg_other": "{{count}}"}, 0, nil, 2},
		{"missing phrase and plural form", "de", map[string]string{"msg_one": "eine"}, 0, []string{"greet", "msg_other"}, 0},
		{"unknown key", "de", map[string]string{"greet": "Hallo {{name}}", "msg_one": "a", "msg_other": "b", "extra": "x"}, 1, nil, 2},
		{"placeholder renamed", "de", map[string]string{"greet": "Hallo {{nom}}", "msg_one": "a", "msg_other": "b"}, 1, nil, 2},
		{"form the language doesn't use", "de", map[string]string{"greet": "Hallo {{name}}", "msg_one": "a", "msg_other": "b", "msg_few": "c"}, 1, nil, 2},
		{"plural written as plain", "de", map[string]string{"greet": "Hallo {{name}}", "msg": "x"}, 1, []string{"msg_one", "msg_other"}, 1},
		{"every form a language needs", "ar", map[string]string{"greet": "{{name}}", "msg_other": "x"}, 0,
			[]string{"msg_zero", "msg_one", "msg_two", "msg_few", "msg_many"}, 1},
		// The error is what matters here; with no categories the count isn't meaningful.
		{"no plural rules", "xx", map[string]string{"greet": "{{name}}"}, 1, nil, -1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := check(tt.code, tt.phrases, english)
			if len(r.errors) != tt.errors {
				t.Errorf("errors %q, want %d", r.errors, tt.errors)
			}
			if strings.Join(r.missing, ",") != strings.Join(tt.missing, ",") {
				t.Errorf("missing %q, want %q", r.missing, tt.missing)
			}
			if tt.wantPresent >= 0 && r.present != tt.wantPresent {
				t.Errorf("present %d, want %d", r.present, tt.wantPresent)
			}
		})
	}
}
