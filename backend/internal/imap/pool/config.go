package pool

import (
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/imapio/imapio/backend/internal/imap"
)

// Config tunes a Pool (data-model.md "Pool", "Configuration").
type Config struct {
	// Enabled is false when IMAPIO_IMAP_POOL=off: callers then keep the
	// connection-per-request path and disable live events.
	Enabled bool
	// PerAccount is the most sessions one account may hold at once, normal
	// and watching together.
	PerAccount int
	// MaxTotal is the most sessions across all accounts.
	MaxTotal int
	// IdleTimeout closes a session that has been idle this long.
	IdleTimeout time.Duration
	// LivenessAfter makes a lease NOOP-check a session idle longer than
	// this before handing it out.
	LivenessAfter time.Duration
	// ReapInterval is how often idle sessions are checked against
	// IdleTimeout.
	ReapInterval time.Duration
	// MaxBackoff caps the wait between connect attempts for an account
	// whose server keeps failing (spec edge case "provider throttles").
	MaxBackoff time.Duration
	// UnreachableRecheck is how long after the last sign that an account's
	// server is not answering a lease is let through to try it again, so
	// an account no prober checks (nobody has its mailbox open) recovers
	// on its own. It is short because the frontend retries the folder
	// list every 10 s while the server is down, and for an unwatched
	// account that trial is the only way back. An account probed within
	// ProbedRecently gets no trial: its prober is how it recovers, and its
	// requests keep failing fast (specs/013 FR-003, research.md R1).
	UnreachableRecheck time.Duration
	// ProbedRecently is how long after a probe of an account ends the
	// account counts as watched by a prober, which rules out trial leases
	// (UnreachableRecheck). It covers the live prober's period plus
	// ProbeTimeout with a margin (30 s + 10 s + 5 s), so a watched account
	// never gets one; once its prober stops, trials resume.
	ProbedRecently time.Duration
	// ProbeTimeout bounds one Probe, its connect included: a server that
	// has not answered the probe's NOOP by then is not answering (specs/013
	// research.md R2).
	ProbeTimeout time.Duration
	// StallAfter is how long a command on a leased session may go without
	// any progress before the pool probes its account on another
	// connection (the early probe, specs/013 research.md R2).
	StallAfter time.Duration

	// StartLogin, if set, is called before every fresh connect+login the
	// pool performs (for a lease, a watch, a probe or a replacement), with
	// the credentials it is about to use. A non-nil error is returned in
	// place of connecting, so credentials the caller knows the server
	// refuses are not sent again. Otherwise done, when not nil, is called
	// with the login's error (nil on success) unless the caller gave up
	// first, so the caller can keep the account's credential status
	// current. Neither may block for long.
	StartLogin func(userID string, cfg imap.SessionConfig) (done func(err error), err error)
	// Logger receives the pool's Debug lifecycle events, its health
	// transitions (one Warn down, one Info up) and its sessions' lines;
	// nil means slog.Default().
	Logger *slog.Logger
}

// Default values (data-model.md "Configuration").
const (
	DefaultPerAccount    = 4
	DefaultMaxTotal      = 200
	DefaultIdleTimeout   = 5 * time.Minute
	DefaultLivenessAfter = 60 * time.Second
	DefaultReapInterval  = 30 * time.Second
	DefaultMaxBackoff    = 30 * time.Second
	// DefaultUnreachableRecheck lets one trial lease per unwatched account
	// through every 15 s, so with the frontend's 10 s retries it recovers
	// within about 25 s.
	DefaultUnreachableRecheck = 15 * time.Second
	// DefaultProbedRecently is the live prober's 30 s period plus the
	// 10 s DefaultProbeTimeout plus a 5 s margin.
	DefaultProbedRecently = 45 * time.Second
	// DefaultProbeTimeout and DefaultStallAfter make the first request to
	// a dead server fail within about 15 s (specs/013 SC-003).
	DefaultProbeTimeout = 10 * time.Second
	DefaultStallAfter   = 5 * time.Second
)

// DefaultConfig returns an enabled Config with every default applied.
func DefaultConfig() Config {
	return Config{
		Enabled:       true,
		PerAccount:    DefaultPerAccount,
		MaxTotal:      DefaultMaxTotal,
		IdleTimeout:   DefaultIdleTimeout,
		LivenessAfter: DefaultLivenessAfter,
		ReapInterval:  DefaultReapInterval,
		MaxBackoff:    DefaultMaxBackoff,

		UnreachableRecheck: DefaultUnreachableRecheck,
		ProbedRecently:     DefaultProbedRecently,
		ProbeTimeout:       DefaultProbeTimeout,
		StallAfter:         DefaultStallAfter,
	}
}

// ConfigFromEnv reads IMAPIO_IMAP_POOL, IMAPIO_IMAP_POOL_PER_ACCOUNT,
// IMAPIO_IMAP_POOL_MAX and IMAPIO_IMAP_POOL_IDLE. Unset variables keep their
// defaults; unparseable or out-of-range values are an error.
func ConfigFromEnv() (Config, error) {
	return configFrom(os.Getenv)
}

func configFrom(getenv func(string) string) (Config, error) {
	cfg := DefaultConfig()

	switch v := strings.ToLower(strings.TrimSpace(getenv("IMAPIO_IMAP_POOL"))); v {
	case "", "on", "true", "1":
	case "off", "false", "0":
		cfg.Enabled = false
	default:
		return Config{}, fmt.Errorf("IMAPIO_IMAP_POOL: want on or off, got %q", v)
	}

	if v := strings.TrimSpace(getenv("IMAPIO_IMAP_POOL_PER_ACCOUNT")); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			return Config{}, fmt.Errorf("IMAPIO_IMAP_POOL_PER_ACCOUNT: %w", err)
		}
		// Watches may take PerAccount-2 sessions (at least one, Pool.
		// MaxWatches), so a request always has one more.
		if n < 2 {
			return Config{}, fmt.Errorf("IMAPIO_IMAP_POOL_PER_ACCOUNT: must be at least 2, got %d", n)
		}
		cfg.PerAccount = n
	}

	if v := strings.TrimSpace(getenv("IMAPIO_IMAP_POOL_MAX")); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			return Config{}, fmt.Errorf("IMAPIO_IMAP_POOL_MAX: %w", err)
		}
		if n < cfg.PerAccount {
			return Config{}, fmt.Errorf("IMAPIO_IMAP_POOL_MAX: must be at least the per-account limit (%d), got %d", cfg.PerAccount, n)
		}
		cfg.MaxTotal = n
	}

	if v := strings.TrimSpace(getenv("IMAPIO_IMAP_POOL_IDLE")); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil {
			return Config{}, fmt.Errorf("IMAPIO_IMAP_POOL_IDLE: %w", err)
		}
		if d <= 0 {
			return Config{}, fmt.Errorf("IMAPIO_IMAP_POOL_IDLE: must be positive, got %s", d)
		}
		cfg.IdleTimeout = d
	}

	return cfg, nil
}

// withDefaults fills zero fields of a hand-built Config.
func (c Config) withDefaults() Config {
	d := DefaultConfig()
	if c.PerAccount <= 0 {
		c.PerAccount = d.PerAccount
	}
	if c.MaxTotal <= 0 {
		c.MaxTotal = d.MaxTotal
	}
	if c.IdleTimeout <= 0 {
		c.IdleTimeout = d.IdleTimeout
	}
	if c.LivenessAfter < 0 {
		c.LivenessAfter = 0
	}
	if c.ReapInterval <= 0 {
		c.ReapInterval = d.ReapInterval
	}
	if c.MaxBackoff <= 0 {
		c.MaxBackoff = d.MaxBackoff
	}
	if c.UnreachableRecheck <= 0 {
		c.UnreachableRecheck = d.UnreachableRecheck
	}
	if c.ProbedRecently <= 0 {
		c.ProbedRecently = d.ProbedRecently
	}
	if c.ProbeTimeout <= 0 {
		c.ProbeTimeout = d.ProbeTimeout
	}
	if c.StallAfter <= 0 {
		c.StallAfter = d.StallAfter
	}
	if c.Logger == nil {
		c.Logger = slog.Default()
	}
	return c
}
