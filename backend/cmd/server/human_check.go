package main

import (
	"fmt"

	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/turnstile"
)

// humanCheck returns the human check for sign-in and the forgotten-password
// form, nil when it is off. It needs the operator file's site key and the
// secret in the environment together: either one alone would leave the
// operator thinking the check is on when it isn't, so it stops the start.
func humanCheck(cfg *config.Config, getenv func(string) string) (*turnstile.Verifier, error) {
	siteKey, secret := cfg.TurnstileSiteKey(), getenv(turnstile.SecretEnv)
	switch {
	case siteKey == "" && secret == "":
		return nil, nil
	case secret == "":
		return nil, fmt.Errorf("turnstile.siteKey is set but %s is not: set both, or neither to turn the human check off", turnstile.SecretEnv)
	case siteKey == "":
		return nil, fmt.Errorf("%s is set but the operator file has no turnstile.siteKey: set both, or neither to turn the human check off", turnstile.SecretEnv)
	}
	return turnstile.New(siteKey, secret), nil
}
