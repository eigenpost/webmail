package auth

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log/slog"
	"sort"
	"sync"
	"time"
)

// SessionActivityEvery is how often at most a session's last activity is
// written: the list shows it to the minute, and a write per request would
// cost a database write for every click.
const SessionActivityEvery = time.Minute

// ErrSessionNotFound means the session doesn't exist, has ended, or isn't
// the person's (the API answers 404 for all three).
var ErrSessionNotFound = fmt.Errorf("auth: session not found")

// ErrCurrentSession means the session to end is the one asking: signing out
// does that.
var ErrCurrentSession = fmt.Errorf("auth: the session in use can't be ended by id")

// newSessionID returns a random session id. It is independent of the
// token, so a list of sessions carries nothing that opens one.
func newSessionID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("auth: session id: %w", err)
	}
	return hex.EncodeToString(b), nil
}

// sessionActivity remembers when each session's activity was last written,
// so most requests skip the database. Kept by token hash, never the token.
// The zero value is ready to use.
type sessionActivity struct {
	mu      sync.Mutex
	written map[string]time.Time
	swept   time.Time
}

// due reports whether the session hashed to key should be written at now,
// and if so counts it as written. Entries older than SessionActivityEvery
// no longer hold anything back, so they are dropped once a minute and the
// map holds only the sessions active in the last minute.
func (a *sessionActivity) due(key string, now time.Time) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.written == nil {
		a.written = make(map[string]time.Time)
	}
	if now.Sub(a.swept) >= SessionActivityEvery {
		for k, at := range a.written {
			if now.Sub(at) >= SessionActivityEvery {
				delete(a.written, k)
			}
		}
		a.swept = now
	}
	if at, ok := a.written[key]; ok && now.Sub(at) < SessionActivityEvery {
		return false
	}
	a.written[key] = now
	return true
}

// TouchSession implements Service.TouchSession.
func (s *service) TouchSession(ctx context.Context, userID, token string) {
	if token == "" || ctx.Err() != nil {
		return
	}
	now := s.now()
	if !s.activity.due(HashSessionToken(token), now) {
		return
	}
	address := SignInClientFrom(ctx).addressString()
	if err := s.store.TouchSession(ctx, userID, token, now, address, now.Add(-SessionActivityEvery)); err != nil {
		slog.Default().WarnContext(ctx, "auth: keeping a session's last activity failed", "userID", userID, "error", err)
	}
}

// ListSessions implements Service.ListSessions.
func (s *service) ListSessions(ctx context.Context, userID, currentSession string) ([]LiveSession, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	list, err := s.store.ListSessions(ctx, userID, currentSession, s.now())
	if err != nil {
		return nil, fmt.Errorf("auth: list sessions: %w", err)
	}
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].Current != list[j].Current {
			return list[i].Current
		}
		return list[i].LastActiveAt.After(list[j].LastActiveAt)
	})
	return list, nil
}

// EndSession implements Service.EndSession. Like EndOtherSessions it leaves
// the kept-open mail connections: they belong to the person, whose other
// sessions still use them.
func (s *service) EndSession(ctx context.Context, userID, sessionID, currentSession string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	now := s.now()
	// The person's own list tells an unknown id from the one in use.
	list, err := s.store.ListSessions(ctx, userID, currentSession, now)
	if err != nil {
		return fmt.Errorf("auth: end session: %w", err)
	}
	found := false
	for _, ls := range list {
		if ls.ID != sessionID {
			continue
		}
		if ls.Current {
			return ErrCurrentSession
		}
		found = true
	}
	if !found {
		return ErrSessionNotFound
	}
	ended, err := s.store.DeleteSessionByID(ctx, userID, sessionID, now)
	if err != nil {
		return fmt.Errorf("auth: end session: %w", err)
	}
	if !ended {
		return ErrSessionNotFound
	}
	slog.Default().InfoContext(ctx, "auth: session ended", "userID", userID)
	return nil
}
