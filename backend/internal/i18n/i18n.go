// Package i18n holds the phrases the server writes itself, such as system
// mail, in every shipped language, and the rule that picks a language.
//
// Each language is one flat JSON file under locales/, in the format the
// frontend's i18next uses: dotted keys, {{name}} placeholders and plurals as
// key_<category>. Adding a file adds the language; no list of languages is
// kept in code.
package i18n

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"math"
	"path"
	"regexp"
	"sort"
	"strings"
)

// source is the language every phrase is written in first, and the one used
// whenever a translation is missing.
const source = "en"

//go:embed locales/*.json
var embedded embed.FS

// Catalog is a set of languages loaded from locale files.
type Catalog struct {
	phrases map[string]map[string]string
	codes   []string
}

// Load reads every <code>.json file at the top of fsys. It fails on a file
// that isn't a flat object of strings, and when there's no English file,
// since every other language falls back to it.
func Load(fsys fs.FS) (*Catalog, error) {
	files, err := fs.Glob(fsys, "*.json")
	if err != nil {
		return nil, fmt.Errorf("list locale files: %w", err)
	}
	c := &Catalog{phrases: make(map[string]map[string]string, len(files))}
	for _, name := range files {
		data, err := fs.ReadFile(fsys, name)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", name, err)
		}
		var phrases map[string]string
		if err := json.Unmarshal(data, &phrases); err != nil {
			return nil, fmt.Errorf("%s: must be a flat JSON object of strings: %w", name, err)
		}
		code := strings.TrimSuffix(path.Base(name), ".json")
		c.phrases[code] = phrases
		c.codes = append(c.codes, code)
	}
	if _, ok := c.phrases[source]; !ok {
		return nil, fmt.Errorf("no %s.json", source)
	}
	sort.Strings(c.codes)
	return c, nil
}

// The embedded files are part of the build, so a broken one is a build
// mistake: stopping at start makes it impossible to ship unnoticed.
var defaultCatalog = mustLoadEmbedded()

func mustLoadEmbedded() *Catalog {
	sub, err := fs.Sub(embedded, "locales")
	if err != nil {
		panic(fmt.Sprintf("i18n: %v", err))
	}
	c, err := Load(sub)
	if err != nil {
		panic(fmt.Sprintf("i18n: embedded locales: %v", err))
	}
	return c
}

// Codes returns the language codes in the catalog, sorted.
func (c *Catalog) Codes() []string { return append([]string(nil), c.codes...) }

// Phrases returns a language's phrases as written in its file.
func (c *Catalog) Phrases(code string) (map[string]string, bool) {
	p, ok := c.phrases[code]
	return p, ok
}

// T returns the phrase for key in lang with its placeholders filled from
// values. A "count" value picks the plural form by lang's rules. A phrase the
// language lacks comes from English, so a half-done translation still reads;
// a key English lacks too comes back as the key itself.
func (c *Catalog) T(lang, key string, values map[string]any) string {
	n, whole, counted := count(values)
	for _, code := range []string{lang, source} {
		phrases, ok := c.phrases[code]
		if !ok {
			continue
		}
		if counted {
			category := Other
			if whole {
				category = PluralCategory(code, n)
			}
			if s, ok := phrases[key+"_"+category]; ok {
				return interpolate(s, values)
			}
			// A form the translation lacks reads better as its own "other" than as English,
			// and it is what the frontend does.
			if s, ok := phrases[key+"_"+Other]; ok {
				return interpolate(s, values)
			}
		}
		if s, ok := phrases[key]; ok {
			return interpolate(s, values)
		}
	}
	return key
}

// T looks a phrase up in the built-in catalog.
func T(lang, key string, values map[string]any) string {
	return defaultCatalog.T(lang, key, values)
}

// Shipped returns the built-in language codes, sorted.
func Shipped() []string { return defaultCatalog.Codes() }

// Name returns a language's name in that language, or "" when it isn't shipped.
func Name(code string) string {
	p, ok := defaultCatalog.phrases[code]
	if !ok {
		return ""
	}
	return p["language.name"]
}

// IsRTL reports whether a language is written right to left.
func IsRTL(code string) bool { return code == "ar" }

// count reads the "count" value. A negative counts by its size, as in CLDR.
// A fraction isn't whole, and its phrase takes the "other" form, which every
// language has; the rules here only cover whole numbers.
func count(values map[string]any) (n uint64, whole, present bool) {
	v, ok := values["count"]
	if !ok {
		return 0, false, false
	}
	switch n := v.(type) {
	case int:
		return abs(int64(n)), true, true
	case int8:
		return abs(int64(n)), true, true
	case int16:
		return abs(int64(n)), true, true
	case int32:
		return abs(int64(n)), true, true
	case int64:
		return abs(n), true, true
	case uint:
		return uint64(n), true, true
	case uint8:
		return uint64(n), true, true
	case uint16:
		return uint64(n), true, true
	case uint32:
		return uint64(n), true, true
	case uint64:
		return n, true, true
	case float32:
		return wholeFloat(float64(n))
	case float64:
		return wholeFloat(n)
	}
	return 0, false, true
}

func wholeFloat(f float64) (uint64, bool, bool) {
	if f != math.Trunc(f) || math.IsInf(f, 0) || math.IsNaN(f) || math.Abs(f) > math.MaxUint64 {
		return 0, false, true
	}
	return uint64(math.Abs(f)), true, true
}

func abs(n int64) uint64 {
	if n < 0 {
		return uint64(-n)
	}
	return uint64(n)
}

// placeholder matches i18next's {{name}}, allowing its "{{- name}}" unescaped
// form and a ", format" suffix, neither of which the server uses.
var placeholder = regexp.MustCompile(`\{\{-?\s*([^{},]+?)\s*(?:,[^{}]*)?\}\}`)

// Placeholders returns the placeholder names in a phrase.
func Placeholders(s string) []string {
	var names []string
	for _, m := range placeholder.FindAllStringSubmatch(s, -1) {
		names = append(names, m[1])
	}
	return names
}

// interpolate fills placeholders from values. One with no value is left as
// written, so the gap shows instead of reading as a finished sentence. The
// caller escapes the result for HTML, as it would any other text.
func interpolate(s string, values map[string]any) string {
	if len(values) == 0 || !strings.Contains(s, "{{") {
		return s
	}
	return placeholder.ReplaceAllStringFunc(s, func(m string) string {
		name := placeholder.FindStringSubmatch(m)[1]
		v, ok := values[name]
		if !ok {
			return m
		}
		return fmt.Sprint(v)
	})
}
