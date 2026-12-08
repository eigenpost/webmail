package config

import (
	"strings"
	"testing"
)

func TestTurnstile(t *testing.T) {
	for _, tc := range []struct {
		name, yaml, want, err string
	}{
		{name: "absent is off", yaml: ``, want: ""},
		{name: "site key", yaml: "turnstile:\n  siteKey: 1x00000000000000000000AA", want: "1x00000000000000000000AA"},
		{name: "section without a key", yaml: "turnstile: {}", err: "turnstile.siteKey: required"},
		{name: "empty key", yaml: `turnstile: {siteKey: ""}`, err: "turnstile.siteKey: required"},
		{name: "not a key", yaml: `turnstile: {siteKey: "<script>"}`, err: "is not a Turnstile site key"},
		{name: "unknown key", yaml: "turnstile: {siteKey: 1x00000000000000000000AA, secret: x}", err: "field secret not found"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := Parse([]byte(tc.yaml))
			if tc.err != "" {
				if err == nil || !strings.Contains(err.Error(), tc.err) {
					t.Fatalf("error %v, want one with %q", err, tc.err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := cfg.TurnstileSiteKey(); got != tc.want {
				t.Errorf("site key %q, want %q", got, tc.want)
			}
		})
	}
}
