package main

import (
	"strings"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/turnstile"
)

func TestHumanCheckBothOrNeither(t *testing.T) {
	withKey, err := config.Parse([]byte("turnstile: {siteKey: 1x00000000000000000000AA}"))
	if err != nil {
		t.Fatal(err)
	}
	without, err := config.Parse(nil)
	if err != nil {
		t.Fatal(err)
	}
	env := func(secret string) func(string) string {
		return func(name string) string {
			if name == turnstile.SecretEnv {
				return secret
			}
			return ""
		}
	}
	const secret = "1x0000000000000000000000000000000AA"
	for _, tc := range []struct {
		name   string
		cfg    *config.Config
		secret string
		on     bool
		err    string
	}{
		{name: "neither", cfg: without},
		{name: "both", cfg: withKey, secret: secret, on: true},
		{name: "site key alone", cfg: withKey, err: "EIGENPOST_TURNSTILE_SECRET is not"},
		{name: "secret alone", cfg: without, secret: secret, err: "no turnstile.siteKey"},
	} {
		v, err := humanCheck(tc.cfg, env(tc.secret))
		if tc.err != "" {
			if err == nil || !strings.Contains(err.Error(), tc.err) {
				t.Errorf("%s: error %v, want one with %q", tc.name, err, tc.err)
			}
			continue
		}
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if (v != nil) != tc.on {
			t.Errorf("%s: on = %v", tc.name, v != nil)
		}
		if v != nil && v.SiteKey() != "1x00000000000000000000AA" {
			t.Errorf("%s: site key %q", tc.name, v.SiteKey())
		}
	}
}
