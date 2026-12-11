package sieve

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"log/slog"
	"strconv"
	"sync"
	"time"
)

// DefaultIdle is how long Pool keeps a connection nobody uses.
const DefaultIdle = 60 * time.Second

// errPoolClosed is the answer once the pool has been closed, at shutdown.
var errPoolClosed = errors.New("sieve: the connection pool is closed")

// Pool is the Manager that keeps one signed-in connection per account, so the several calls
// one page makes (the filters, the auto-reply, their scripts) sign in once rather than once
// each: every sign-in is a login the server counts and logs. Callers take the connection in
// turns. It is closed after Idle unused, after an answer that leaves it unusable (a dropped
// connection, BYE, a cancelled command), and when the account's credentials change. A
// connection that turns out to have been dropped while it waited is reopened once and the call
// made again. Safe for concurrent use; Close at shutdown.
type Pool struct {
	// Logger receives the pool's and the commands' log events; nil means slog.Default(). No
	// secret or script content is logged.
	Logger *slog.Logger
	// Idle is how long a connection stays open unused; zero means DefaultIdle.
	Idle time.Duration

	mu      sync.Mutex
	entries map[string]*poolEntry
	closed  bool
}

var _ Manager = (*Pool)(nil)

// poolEntry is one account's connection. Its fields other than key are only touched by the
// holder of turn.
type poolEntry struct {
	key string
	// turn is a one-slot lock that a waiting caller can give up on when its context ends.
	turn chan struct{}

	creds    [sha256.Size]byte // what the connection signed in with
	cn       *conn             // nil when closed
	caps     map[string]bool
	ext      Extensions
	lastUsed time.Time
	timer    *time.Timer // closes cn after Idle unused
	// gone is set once the entry has left the pool; a caller that was waiting for it looks again.
	gone bool
}

func (p *Pool) logger() *slog.Logger {
	if p.Logger != nil {
		return p.Logger
	}
	return slog.Default()
}

func (p *Pool) idle() time.Duration {
	if p.Idle > 0 {
		return p.Idle
	}
	return DefaultIdle
}

// credentials fingerprints what a connection signs in with and where, so a change to any of
// them opens a new connection. Only the digest is kept.
func credentials(cfg SieveConfig) [sha256.Size]byte {
	h := sha256.New()
	// A token changes on every renewal, so only signing in with one counts.
	signIn := "password"
	if cfg.Token != nil {
		signIn = "token"
	}
	for _, field := range []string{cfg.Host, strconv.Itoa(cfg.Port), string(cfg.TLSMode), cfg.Username, cfg.Secret, cfg.AuthzID, signIn} {
		var n [8]byte
		binary.BigEndian.PutUint64(n[:], uint64(len(field)))
		h.Write(n[:])
		h.Write([]byte(field))
	}
	var out [sha256.Size]byte
	copy(out[:], h.Sum(nil))
	return out
}

// entryKey is the account, or for a config without one the credentials themselves, so
// connections are never shared across credentials.
func entryKey(cfg SieveConfig, creds [sha256.Size]byte) string {
	if cfg.AccountID != "" {
		return "account:" + cfg.AccountID
	}
	return "credentials:" + hex.EncodeToString(creds[:])
}

// take waits for the account's turn and returns its entry, held.
func (p *Pool) take(ctx context.Context, cfg SieveConfig, creds [sha256.Size]byte) (*poolEntry, error) {
	key := entryKey(cfg, creds)
	for {
		p.mu.Lock()
		if p.closed {
			p.mu.Unlock()
			return nil, &ErrUnavailable{Err: errPoolClosed}
		}
		if p.entries == nil {
			p.entries = map[string]*poolEntry{}
		}
		e := p.entries[key]
		if e == nil {
			e = &poolEntry{key: key, turn: make(chan struct{}, 1)}
			p.entries[key] = e
		}
		p.mu.Unlock()

		select {
		case e.turn <- struct{}{}:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		if !e.gone {
			return e, nil
		}
		<-e.turn
	}
}

// release ends the holder's turn: a usable connection waits for the next call, until Idle;
// an entry without one leaves the pool.
func (p *Pool) release(e *poolEntry) {
	if p.isClosed() {
		p.discard(e)
	}
	if e.cn != nil {
		e.lastUsed = time.Now()
		if e.timer == nil {
			e.timer = time.AfterFunc(p.idle(), func() { p.expire(e) })
		} else {
			e.timer.Reset(p.idle())
		}
	} else {
		p.drop(e)
	}
	<-e.turn
}

// drop takes e, held and without a connection, out of the pool.
func (p *Pool) drop(e *poolEntry) {
	if e.timer != nil {
		e.timer.Stop()
		e.timer = nil
	}
	e.gone = true
	p.mu.Lock()
	if p.entries[e.key] == e {
		delete(p.entries, e.key)
	}
	p.mu.Unlock()
}

// expire closes e's connection once it has gone Idle unused. A caller holding it now restarts
// the wait when it is done, so it is left alone.
func (p *Pool) expire(e *poolEntry) {
	select {
	case e.turn <- struct{}{}:
	default:
		return
	}
	defer func() { <-e.turn }()
	if e.gone || e.cn == nil {
		return
	}
	if wait := p.idle() - time.Since(e.lastUsed); wait > 0 {
		// Used again just as the timer fired; it was reset for the new wait.
		return
	}
	p.logger().Debug("sieve: closing an idle connection")
	p.discard(e)
	p.drop(e)
}

// discard closes e's connection; the next call opens a new one.
func (p *Pool) discard(e *poolEntry) {
	if e.cn == nil {
		return
	}
	closeConn(p.logger(), e.cn, "sieve: pool: close")
	e.cn, e.caps, e.ext = nil, nil, nil
}

// ready gives e a connection signed in with cfg, opening one when it has none or its
// credentials changed. reused reports that the connection was already open, so a failure on
// it may only mean the server dropped it meanwhile.
func (p *Pool) ready(ctx context.Context, e *poolEntry, cfg SieveConfig, creds [sha256.Size]byte) (reused bool, err error) {
	if e.cn != nil && (e.creds != creds || e.cn.broken.Load()) {
		p.discard(e)
	}
	if e.cn != nil {
		return true, nil
	}
	cn, caps, ext, err := connectWithExtensions(ctx, cfg)
	if err != nil {
		p.logger().Error("sieve: connect failed", "accountID", cfg.AccountID, "host", cfg.Host, "port", cfg.Port, "error", err)
		return false, err
	}
	e.cn, e.caps, e.ext, e.creds = cn, caps, ext, creds
	return false, nil
}

// do runs op on the account's connection, in turn with the account's other calls.
func (p *Pool) do(ctx context.Context, cfg SieveConfig, op func(cn *conn) error) error {
	creds := credentials(cfg)
	e, err := p.take(ctx, cfg, creds)
	if err != nil {
		return err
	}
	defer p.release(e)

	reused, err := p.ready(ctx, e, cfg, creds)
	if err != nil {
		return err
	}
	err = op(e.cn)
	if err != nil && reused && dropped(ctx, err) {
		p.logger().Info("sieve: kept connection was dropped; reconnecting once", "accountID", cfg.AccountID, "error", err)
		p.discard(e)
		if _, err := p.ready(ctx, e, cfg, creds); err != nil {
			return err
		}
		err = op(e.cn)
	}
	if e.cn != nil && (e.cn.broken.Load() || (err != nil && !rejected(err))) {
		p.discard(e)
	}
	return err
}

// dropped reports whether err says the connection was gone, so the call is worth making once
// more on a new one: not the caller giving up, and not a server too slow to answer, which a
// second try would only wait for again.
func dropped(ctx context.Context, err error) bool {
	var unavailable *ErrUnavailable
	return ctx.Err() == nil && errors.As(err, &unavailable) && !isTimeout(err)
}

// rejected reports whether err is the server declining the request, which leaves the
// connection as good as before.
func rejected(err error) bool {
	var r *ScriptRejected
	return errors.As(err, &r)
}

// ListScripts implements Manager.
func (p *Pool) ListScripts(ctx context.Context, cfg SieveConfig) ([]ScriptSummary, error) {
	var out []ScriptSummary
	err := p.do(ctx, cfg, func(cn *conn) error {
		var err error
		out, err = listScripts(ctx, p.logger(), cn, cfg)
		return err
	})
	return out, err
}

// GetScript implements Manager.
func (p *Pool) GetScript(ctx context.Context, cfg SieveConfig, name string) (SieveScript, error) {
	var out SieveScript
	err := p.do(ctx, cfg, func(cn *conn) error {
		var err error
		out, err = getScript(ctx, p.logger(), cn, cfg, name)
		return err
	})
	return out, err
}

// PutScript implements Manager. Sending it again after a drop is safe: it replaces the script.
func (p *Pool) PutScript(ctx context.Context, cfg SieveConfig, name, content string) error {
	return p.do(ctx, cfg, func(cn *conn) error {
		return putScript(ctx, p.logger(), cn, cfg, name, content)
	})
}

// DeleteScript implements Manager.
func (p *Pool) DeleteScript(ctx context.Context, cfg SieveConfig, name string) error {
	return p.do(ctx, cfg, func(cn *conn) error {
		return deleteScript(ctx, p.logger(), cn, cfg, name)
	})
}

// SetActive implements Manager.
func (p *Pool) SetActive(ctx context.Context, cfg SieveConfig, name string) error {
	return p.do(ctx, cfg, func(cn *conn) error {
		return setActive(ctx, p.logger(), cn, cfg, name)
	})
}

// Capabilities implements Manager: the capabilities the server listed when the account's
// connection was opened.
func (p *Pool) Capabilities(ctx context.Context, cfg SieveConfig) (map[string]bool, error) {
	var out map[string]bool
	err := p.withEntry(ctx, cfg, func(e *poolEntry) { out = e.caps })
	return out, err
}

// Extensions returns the Sieve extensions the server listed when the account's connection was
// opened.
func (p *Pool) Extensions(ctx context.Context, cfg SieveConfig) (Extensions, error) {
	var out Extensions
	err := p.withEntry(ctx, cfg, func(e *poolEntry) { out = e.ext })
	return out, err
}

// withEntry reads what the account's connection learned when it opened, opening it if needed.
func (p *Pool) withEntry(ctx context.Context, cfg SieveConfig, read func(e *poolEntry)) error {
	creds := credentials(cfg)
	e, err := p.take(ctx, cfg, creds)
	if err != nil {
		return err
	}
	defer p.release(e)
	if _, err := p.ready(ctx, e, cfg, creds); err != nil {
		return err
	}
	read(e)
	return nil
}

// CloseAccount closes the account's connection, waiting for a call using it to finish: its
// credentials changed or it was removed. It is the auth service's connection closer.
func (p *Pool) CloseAccount(ctx context.Context, accountID string) error {
	p.mu.Lock()
	e := p.entries["account:"+accountID]
	p.mu.Unlock()
	if e == nil {
		return nil
	}
	select {
	case e.turn <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	if !e.gone {
		p.discard(e)
		p.drop(e)
	}
	<-e.turn
	return nil
}

// CloseUser does nothing: connections aren't kept per person, and a signed-out person's close
// within Idle.
func (p *Pool) CloseUser(context.Context, string) error { return nil }

// Close closes every connection and refuses later calls. Calls in progress finish first, each
// bounded by its own deadlines; when ctx ends sooner, Close returns and those connections close
// as their calls end.
func (p *Pool) Close(ctx context.Context) error {
	p.mu.Lock()
	p.closed = true
	entries := make([]*poolEntry, 0, len(p.entries))
	for _, e := range p.entries {
		entries = append(entries, e)
	}
	p.mu.Unlock()

	for _, e := range entries {
		select {
		case e.turn <- struct{}{}:
		case <-ctx.Done():
			return ctx.Err()
		}
		if !e.gone {
			p.discard(e)
			p.drop(e)
		}
		<-e.turn
	}
	return nil
}

func (p *Pool) isClosed() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.closed
}
