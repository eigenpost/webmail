package imap

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync"

	"github.com/emersion/go-imap/v2/imapclient"
)

// Session represents one authenticated IMAP connection for one user, per
// data-model.md "Session". It implements the connect/close/capability
// discovery portion of the Engine interface (contracts/engine.go.md); the
// command-serialization and cancellation wrapper described in research.md
// §2-3 is layered on top of this in a follow-up change (tasks.md T006).
type Session struct {
	AccountID string
	Host      string
	Port      int
	TLSMode   TLSMode
	Username  string

	secret string

	mu             sync.Mutex
	conn           *imapclient.Client
	capabilities   map[string]bool
	selectedFolder string
}

// Connect establishes (or re-establishes) the IMAP connection and performs
// authentication + capability discovery. It is idempotent: safe to call
// again after a prior failure (or to reconnect) with fresh credentials,
// closing any existing half-open connection first.
func (s *Session) Connect(ctx context.Context, cfg SessionConfig) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	// Close any existing (possibly half-open) connection before retrying,
	// so Connect is safe to call repeatedly.
	if s.conn != nil {
		_ = s.conn.Close()
		s.conn = nil
	}
	s.capabilities = nil
	s.selectedFolder = ""

	s.AccountID = cfg.AccountID
	s.Host = cfg.Host
	s.Port = cfg.Port
	s.TLSMode = cfg.TLSMode
	s.Username = cfg.Username
	s.secret = cfg.Secret

	addr := net.JoinHostPort(cfg.Host, fmt.Sprintf("%d", cfg.Port))

	var client *imapclient.Client
	var err error
	switch cfg.TLSMode {
	case TLSModeTLS:
		client, err = imapclient.DialTLS(addr, nil)
	case TLSModeStartTLS:
		client, err = imapclient.DialStartTLS(addr, nil)
	case TLSModeNone:
		client, err = imapclient.DialInsecure(addr, nil)
	default:
		return fmt.Errorf("imap: connect: unknown TLS mode %q", cfg.TLSMode)
	}
	if err != nil {
		return fmt.Errorf("imap: connect: %w", &ErrUnavailable{Err: err})
	}

	if err := client.Login(cfg.Username, cfg.Secret).Wait(); err != nil {
		_ = client.Close()
		return fmt.Errorf("imap: connect: login: %w", &ErrReauthRequired{Err: err})
	}

	capSet, err := client.Capability().Wait()
	if err != nil {
		_ = client.Close()
		return fmt.Errorf("imap: connect: capability: %w", &ErrUnavailable{Err: err})
	}

	caps := make(map[string]bool, len(capSet))
	for c := range capSet {
		caps[string(c)] = true
	}

	s.conn = client
	s.capabilities = caps

	return nil
}

// Close releases the underlying connection. Safe to call on an
// already-closed or never-connected Session.
func (s *Session) Close(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.conn == nil {
		return nil
	}

	err := s.conn.Close()
	s.conn = nil
	s.capabilities = nil
	s.selectedFolder = ""

	if err != nil && !errors.Is(err, net.ErrClosed) {
		return err
	}
	return nil
}

// Capabilities returns the cached capability set from the last successful
// Connect, for API-layer diagnostics / feature-gating decisions.
func (s *Session) Capabilities(ctx context.Context) (map[string]bool, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.conn == nil || s.capabilities == nil {
		return nil, fmt.Errorf("imap: capabilities: %w", &ErrUnavailable{Err: errors.New("session not connected")})
	}

	// Return a copy so callers can't mutate the cached set.
	caps := make(map[string]bool, len(s.capabilities))
	for k, v := range s.capabilities {
		caps[k] = v
	}
	return caps, nil
}
