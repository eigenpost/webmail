package config

import "regexp"

type rawTurnstile struct {
	SiteKey yString `yaml:"siteKey"`
}

// siteKeyPattern is what Cloudflare's site keys are made of. The key is
// written into the page as it is, so nothing else is let through.
var siteKeyPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,100}$`)

// buildTurnstile reads the human check's site key. A turnstile section
// without one is a mistake, not a way to turn the check off: leaving the
// section out does that.
func buildTurnstile(r *rawTurnstile) (string, error) {
	if r == nil {
		return "", nil
	}
	if !r.SiteKey.set || r.SiteKey.val == "" {
		return "", fieldErr("turnstile.siteKey", 0, "required (leave turnstile out to turn the human check off)")
	}
	if !siteKeyPattern.MatchString(r.SiteKey.val) {
		return "", fieldErr("turnstile.siteKey", r.SiteKey.line, "%q is not a Turnstile site key", r.SiteKey.val)
	}
	return r.SiteKey.val, nil
}

// TurnstileSiteKey returns the human check's site key, "" when the operator
// file sets none. The check is on only with its secret too, which is in the
// environment and checked at start.
func (c *Config) TurnstileSiteKey() string {
	if c == nil {
		return ""
	}
	return c.turnstileSiteKey
}
