package i18n

import "strings"

// Choose picks the language for something the server writes on its own,
// like system mail, where there's no browser to ask: the person's preference
// if it's shipped, else the address's brand language if shipped, else
// English. Either may be empty.
func Choose(preference, host string) string {
	for _, tag := range []string{preference, host} {
		if code, ok := Match(tag); ok {
			return code
		}
	}
	return source
}

// Match finds the shipped language for a language tag, ignoring case: the
// exact code, else the code for its first subtag ("de-AT" is German).
// Portuguese of any region reads Brazilian Portuguese. Chinese reads
// Simplified Chinese only where that's the script in use (mainland China,
// Singapore, or a tag that names it); Taiwan and Hong Kong use Traditional
// characters, which aren't shipped, so they don't match.
func Match(tag string) (string, bool) {
	return defaultCatalog.Match(tag)
}

// Match is the package Match over this catalog's languages.
func (c *Catalog) Match(tag string) (string, bool) {
	tag = strings.ToLower(strings.TrimSpace(strings.ReplaceAll(tag, "_", "-")))
	if tag == "" {
		return "", false
	}
	if code, ok := c.shippedFold(tag); ok {
		return code, true
	}
	primary, _, _ := strings.Cut(tag, "-")
	switch {
	case primary == "zh":
		if tag == "zh" || tag == "zh-cn" || tag == "zh-sg" || strings.HasPrefix(tag, "zh-hans-") {
			return c.shippedFold("zh-hans")
		}
		return "", false
	case primary == "pt":
		return c.shippedFold("pt-br")
	}
	return c.shippedFold(primary)
}

func (c *Catalog) shippedFold(lower string) (string, bool) {
	for _, code := range c.codes {
		if strings.ToLower(code) == lower {
			return code, true
		}
	}
	return "", false
}
