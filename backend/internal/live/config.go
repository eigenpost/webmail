package live

import (
	"fmt"
	"os"
	"strings"
	"time"
)

// Config tunes the live-update Hub (data-model.md "Watch", "Configuration").
type Config struct {
	// PollInterval is how often a folder is checked for changes on a
	// server without IDLE.
	PollInterval time.Duration
	// RecoveryWindow is how long events are kept for Last-Event-ID replay.
	RecoveryWindow time.Duration
	// ProbeInterval is how often the account of an open folder is probed
	// for whether its mail server answers (specs/013 research.md R2).
	ProbeInterval time.Duration
}

// Default values (data-model.md "Configuration").
const (
	DefaultPollInterval   = 60 * time.Second
	DefaultRecoveryWindow = 10 * time.Minute
	DefaultProbeInterval  = 30 * time.Second
)

// ConfigFromEnv reads IMAPIO_LIVE_POLL_INTERVAL and
// IMAPIO_LIVE_RECOVERY_WINDOW. Unset variables keep their defaults;
// unparseable or non-positive values are an error.
func ConfigFromEnv() (Config, error) {
	return configFrom(os.Getenv)
}

func configFrom(getenv func(string) string) (Config, error) {
	cfg := Config{PollInterval: DefaultPollInterval, RecoveryWindow: DefaultRecoveryWindow, ProbeInterval: DefaultProbeInterval}
	for _, v := range []struct {
		name string
		dst  *time.Duration
	}{
		{"IMAPIO_LIVE_POLL_INTERVAL", &cfg.PollInterval},
		{"IMAPIO_LIVE_RECOVERY_WINDOW", &cfg.RecoveryWindow},
	} {
		raw := strings.TrimSpace(getenv(v.name))
		if raw == "" {
			continue
		}
		d, err := time.ParseDuration(raw)
		if err != nil {
			return Config{}, fmt.Errorf("%s: %w", v.name, err)
		}
		if d <= 0 {
			return Config{}, fmt.Errorf("%s: must be positive, got %s", v.name, d)
		}
		*v.dst = d
	}
	return cfg, nil
}
