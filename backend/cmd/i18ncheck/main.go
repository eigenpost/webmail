// Command i18ncheck compares every language file with English. It fails on
// what would show the wrong text: keys English doesn't have, placeholders
// that differ from English's, and plural forms the language never uses. It
// lists missing phrases without failing, since a language may ship before
// it's complete and English fills the gaps.
//
// Run it from backend/; by default it reads the locale files in the working
// tree rather than the ones built into the binary, so it checks edits before
// they're compiled.
package main

import (
	"flag"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/eigenpost/webmail/backend/internal/i18n"
)

const source = "en"

func main() {
	dir := flag.String("dir", "internal/i18n/locales", "directory of <code>.json locale files")
	flag.Parse()

	catalog, err := i18n.Load(os.DirFS(*dir))
	if err != nil {
		fmt.Fprintf(os.Stderr, "i18ncheck: %s: %v\n", *dir, err)
		os.Exit(1)
	}

	english, ok := catalog.Phrases(source)
	if !ok {
		fmt.Fprintf(os.Stderr, "i18ncheck: %s: no %s.json\n", *dir, source)
		os.Exit(1)
	}
	sourceKeys := groupKeys(english)
	failed := false
	for _, code := range catalog.Codes() {
		phrases, _ := catalog.Phrases(code)
		r := check(code, phrases, sourceKeys)
		for _, e := range r.errors {
			fmt.Printf("%s: error: %s\n", code, e)
		}
		for _, m := range r.missing {
			fmt.Printf("%s: missing: %s\n", code, m)
		}
		status := "ok"
		switch {
		case len(r.errors) > 0:
			status = "FAIL"
			failed = true
		case len(r.missing) > 0:
			status = "incomplete"
		}
		fmt.Printf("%s (%s): %d/%d phrases, %d missing, %d errors: %s\n",
			code, name(phrases), r.present, len(sourceKeys), len(r.missing), len(r.errors), status)
	}
	if failed {
		os.Exit(1)
	}
}

func name(phrases map[string]string) string {
	if n := phrases["language.name"]; n != "" {
		return n
	}
	return "no language.name"
}

// phrase is one key as a reader sees it: a plain phrase, or a plural phrase
// with one form per category.
type phrase struct {
	plural bool
	forms  map[string]string // category ("" for a plain phrase) → text
}

// groupKeys gathers key_<category> forms under their base key. A suffix only
// marks a plural form when it names a CLDR category.
func groupKeys(phrases map[string]string) map[string]*phrase {
	out := make(map[string]*phrase)
	for key, text := range phrases {
		base, category := key, ""
		if i := strings.LastIndexByte(key, '_'); i > 0 && i18n.IsPluralCategory(key[i+1:]) {
			base, category = key[:i], key[i+1:]
		}
		p, ok := out[base]
		if !ok {
			p = &phrase{forms: make(map[string]string)}
			out[base] = p
		}
		if category != "" {
			p.plural = true
		}
		p.forms[category] = text
	}
	return out
}

type report struct {
	errors  []string
	missing []string
	present int
}

func check(code string, phrases map[string]string, english map[string]*phrase) report {
	var r report
	categories, hasRules := i18n.PluralCategories(code)
	if !hasRules {
		r.errors = append(r.errors, "no plural rules for this code")
	}
	uses := make(map[string]bool, len(categories))
	for _, c := range categories {
		uses[c] = true
	}

	own := groupKeys(phrases)
	for _, base := range sortedKeys(own) {
		p := own[base]
		en, known := english[base]
		if !known {
			r.errors = append(r.errors, fmt.Sprintf("%s: not an English key", base))
			continue
		}
		if p.plural != en.plural {
			r.errors = append(r.errors, fmt.Sprintf("%s: plural in one language and not the other", base))
			continue
		}
		if p.plural && hasRules {
			for _, c := range sortedKeys(p.forms) {
				if !uses[c] {
					r.errors = append(r.errors, fmt.Sprintf("%s_%s: %s doesn't use the %q form", base, c, code, c))
				}
			}
		}
		if got, want := placeholderSet(p), placeholderSet(en); got != want {
			r.errors = append(r.errors, fmt.Sprintf("%s: placeholders {%s}, English has {%s}", base, got, want))
		}
	}

	for _, base := range sortedKeys(english) {
		en := english[base]
		p, ok := own[base]
		if !en.plural {
			if ok {
				r.present++
			} else {
				r.missing = append(r.missing, base)
			}
			continue
		}
		complete := true
		for _, c := range categories {
			if !ok || !hasForm(p, c) {
				r.missing = append(r.missing, base+"_"+c)
				complete = false
			}
		}
		if complete {
			r.present++
		}
	}
	return r
}

// placeholderSet joins the names a phrase uses across all its forms. A
// plural form may leave out {{count}} ("one message"), so count
// is always counted as present.
func placeholderSet(p *phrase) string {
	set := make(map[string]bool)
	if p.plural {
		set["count"] = true
	}
	for _, text := range p.forms {
		for _, n := range i18n.Placeholders(text) {
			set[n] = true
		}
	}
	return strings.Join(sortedKeys(set), ", ")
}

func hasForm(p *phrase, category string) bool {
	_, has := p.forms[category]
	return has
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
