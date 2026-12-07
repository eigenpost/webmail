//go:build integration

package auth

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/imap"
)

// A handoff is kept as a hash, found once even by two requests at once, and
// expired ones are cleared as new ones are made.
func TestHandoffs_Integration(t *testing.T) {
	store := integrationStore(t)
	ctx := context.Background()
	user, _, err := store.CreateUserWithPrimaryAccount(ctx, MailAccount{
		IMAPHost: "imap.example.com", IMAPPort: 993, IMAPTLSMode: imap.TLSModeTLS,
		IMAPUsername: fmt.Sprintf("alice-handoff-%d", time.Now().UnixNano()), IMAPSecretEncrypted: []byte{1},
	})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().Truncate(time.Microsecond)
	create := func(t *testing.T, expires time.Time) string {
		t.Helper()
		token, err := newLinkToken()
		if err != nil {
			t.Fatal(err)
		}
		if err := store.CreateHandoff(ctx, HashSessionToken(token), Handoff{UserID: user.ID, TwoFactor: true, ExpiresAt: expires}, now); err != nil {
			t.Fatal(err)
		}
		return token
	}

	t.Run("works once", func(t *testing.T) {
		token := create(t, now.Add(HandoffLifetime))
		var kept int
		if err := store.pool.QueryRow(ctx, `SELECT count(*) FROM session_handoffs WHERE token_hash = $1`, token).Scan(&kept); err != nil || kept != 0 {
			t.Fatalf("the token itself is kept: %d, %v", kept, err)
		}
		h, err := store.UseHandoff(ctx, HashSessionToken(token))
		if err != nil || h.UserID != user.ID || !h.TwoFactor || !h.ExpiresAt.Equal(now.Add(HandoffLifetime)) {
			t.Fatalf("use = %+v, %v", h, err)
		}
		if _, err := store.UseHandoff(ctx, HashSessionToken(token)); !errors.Is(err, ErrLinkInvalid) {
			t.Fatalf("second use: %v", err)
		}
	})
	t.Run("one of two at once", func(t *testing.T) {
		token := create(t, now.Add(HandoffLifetime))
		var used atomic.Int32
		var wg sync.WaitGroup
		for range 8 {
			wg.Go(func() {
				if _, err := store.UseHandoff(ctx, HashSessionToken(token)); err == nil {
					used.Add(1)
				} else if !errors.Is(err, ErrLinkInvalid) {
					t.Errorf("use: %v", err)
				}
			})
		}
		wg.Wait()
		if used.Load() != 1 {
			t.Errorf("used %d times", used.Load())
		}
	})
	t.Run("expired ones are cleared", func(t *testing.T) {
		old := create(t, now.Add(-time.Second))
		create(t, now.Add(HandoffLifetime))
		if _, err := store.UseHandoff(ctx, HashSessionToken(old)); !errors.Is(err, ErrLinkInvalid) {
			t.Fatalf("an expired one: %v", err)
		}
	})
}
