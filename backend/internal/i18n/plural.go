package i18n

// The CLDR plural categories, in CLDR's own order.
const (
	Zero  = "zero"
	One   = "one"
	Two   = "two"
	Few   = "few"
	Many  = "many"
	Other = "other"
)

// pluralRule picks a category for a whole number n >= 0. Only whole numbers
// are counted in Eigenpost (messages, people, days), so the rules below are the
// CLDR rules with the fraction operands fixed at zero.
type pluralRule struct {
	categories []string
	pick       func(n uint64) string
}

func onlyOther(uint64) string { return Other }

func oneOther(n uint64) string {
	if n == 1 {
		return One
	}
	return Other
}

// Spanish, Italian and Portuguese say "de" before a noun after an exact
// number of millions ("un millón de mensajes"), which is CLDR's "many".
func millions(n uint64) bool { return n != 0 && n%1000000 == 0 }

func romanceOneManyOther(isOne func(uint64) bool) func(uint64) string {
	return func(n uint64) string {
		switch {
		case isOne(n):
			return One
		case millions(n):
			return Many
		default:
			return Other
		}
	}
}

func slavicFew(n uint64) bool {
	mod10, mod100 := n%10, n%100
	return mod10 >= 2 && mod10 <= 4 && (mod100 < 12 || mod100 > 14)
}

var pluralRules = map[string]pluralRule{
	"en":      {[]string{One, Other}, oneOther},
	"de":      {[]string{One, Other}, oneOther},
	"tr":      {[]string{One, Other}, oneOther},
	"es":      {[]string{One, Many, Other}, romanceOneManyOther(func(n uint64) bool { return n == 1 })},
	"it":      {[]string{One, Many, Other}, romanceOneManyOther(func(n uint64) bool { return n == 1 })},
	"fr":      {[]string{One, Many, Other}, romanceOneManyOther(func(n uint64) bool { return n <= 1 })},
	"pt-BR":   {[]string{One, Many, Other}, romanceOneManyOther(func(n uint64) bool { return n <= 1 })},
	"zh-Hans": {[]string{Other}, onlyOther},
	"ja":      {[]string{Other}, onlyOther},
	"ko":      {[]string{Other}, onlyOther},
	"ar": {[]string{Zero, One, Two, Few, Many, Other}, func(n uint64) string {
		mod100 := n % 100
		switch {
		case n == 0:
			return Zero
		case n == 1:
			return One
		case n == 2:
			return Two
		case mod100 >= 3 && mod100 <= 10:
			return Few
		case mod100 >= 11:
			return Many
		default:
			return Other
		}
	}},
	// Russian and Polish never reach "other" with a whole number; it exists
	// for fractions, so a translation may still carry it.
	"ru": {[]string{One, Few, Many, Other}, func(n uint64) string {
		switch {
		case n%10 == 1 && n%100 != 11:
			return One
		case slavicFew(n):
			return Few
		default:
			return Many
		}
	}},
	"pl": {[]string{One, Few, Many, Other}, func(n uint64) string {
		switch {
		case n == 1:
			return One
		case slavicFew(n):
			return Few
		default:
			return Many
		}
	}},
}

// PluralCategories lists the categories a language uses, or false when there
// are no rules for the code.
func PluralCategories(code string) ([]string, bool) {
	r, ok := pluralRules[code]
	if !ok {
		return nil, false
	}
	return append([]string(nil), r.categories...), true
}

// PluralCategory picks the category of n in a language. A code without rules
// falls back to English's.
func PluralCategory(code string, n uint64) string {
	r, ok := pluralRules[code]
	if !ok {
		r = pluralRules[source]
	}
	return r.pick(n)
}

// IsPluralCategory reports whether s names a CLDR category.
func IsPluralCategory(s string) bool {
	switch s {
	case Zero, One, Two, Few, Many, Other:
		return true
	}
	return false
}
