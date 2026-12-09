//go:build integration

package auth

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/imap"
)

// Sessions keep an id apart from the token, list only the person's live
// ones with the current one marked, take activity at most once a minute,
// and end by id only for their own person.
func TestSessions_Integration(t *testing.T) {
	store := integrationStore(t)
	ctx := context.Background()
	newUser := func(t *testing.T) User {
		t.Helper()
		user, _, err := store.CreateUserWithPrimaryAccount(ctx, MailAccount{
			IMAPHost: "imap.example.com", IMAPPort: 993, IMAPTLSMode: imap.TLSModeTLS,
			IMAPUsername: fmt.Sprintf("alice-sessions-%d", time.Now().UnixNano()), IMAPSecretEncrypted: []byte{1},
		})
		if err != nil {
			t.Fatal(err)
		}
		return user
	}
	alice, bob := newUser(t), newUser(t)
	now := time.Now().Truncate(time.Microsecond)
	newSession := func(t *testing.T, userID string, expires time.Time) Session {
		t.Helper()
		token, err := GenerateSessionToken()
		if err != nil {
			t.Fatal(err)
		}
		id, err := newSessionID()
		if err != nil {
			t.Fatal(err)
		}
		s := Session{Token: token, UserID: userID, ExpiresAt: expires, ID: id, LastAddress: "192.0.2.7", UserAgent: "Firefox/133.0"}
		if err := store.CreateSession(ctx, s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	first := newSession(t, alice.ID, now.Add(time.Hour))
	second := newSession(t, alice.ID, now.Add(time.Hour))
	expired := newSession(t, alice.ID, now.Add(-time.Minute))
	bobs := newSession(t, bob.ID, now.Add(time.Hour))

	t.Run("the id is neither the token nor its hash", func(t *testing.T) {
		got, err := store.GetSession(ctx, first.Token)
		if err != nil {
			t.Fatal(err)
		}
		if got.ID != first.ID || got.ID == first.Token || got.ID == HashSessionToken(first.Token) || got.LastAddress != "192.0.2.7" || got.UserAgent != "Firefox/133.0" || got.LastActiveAt.IsZero() {
			t.Errorf("session = %+v", got)
		}
	})
	t.Run("touch waits a minute and stays with its person", func(t *testing.T) {
		later := now.Add(5 * time.Minute)
		if err := store.TouchSession(ctx, alice.ID, second.Token, later, "2001:db8::1", later.Add(-SessionActivityEvery)); err != nil {
			t.Fatal(err)
		}
		if err := store.TouchSession(ctx, alice.ID, second.Token, later.Add(30*time.Second), "2001:db8::2", later.Add(30*time.Second-SessionActivityEvery)); err != nil {
			t.Fatal(err)
		}
		if err := store.TouchSession(ctx, alice.ID, bobs.Token, later, "2001:db8::3", later.Add(-SessionActivityEvery)); err != nil {
			t.Fatal(err)
		}
		got, err := store.GetSession(ctx, second.Token)
		if err != nil {
			t.Fatal(err)
		}
		if !got.LastActiveAt.Equal(later) || got.LastAddress != "2001:db8::1" {
			t.Errorf("second = %+v", got)
		}
		if got, err := store.GetSession(ctx, bobs.Token); err != nil || got.LastAddress != "192.0.2.7" {
			t.Errorf("bob's = %+v, %v", got, err)
		}
	})
	t.Run("list", func(t *testing.T) {
		list, err := store.ListSessions(ctx, alice.ID, first.Token, now)
		if err != nil {
			t.Fatal(err)
		}
		if len(list) != 2 || list[0].ID != second.ID || list[0].Current || list[1].ID != first.ID || !list[1].Current {
			t.Fatalf("list = %+v", list)
		}
	})
	t.Run("end by id", func(t *testing.T) {
		if ok, err := store.DeleteSessionByID(ctx, alice.ID, bobs.ID, now); err != nil || ok {
			t.Errorf("ended bob's as alice: %v %v", ok, err)
		}
		if ok, err := store.DeleteSessionByID(ctx, alice.ID, expired.ID, now); err != nil || ok {
			t.Errorf("ended an expired one: %v %v", ok, err)
		}
		if ok, err := store.DeleteSessionByID(ctx, alice.ID, second.ID, now); err != nil || !ok {
			t.Fatalf("end: %v %v", ok, err)
		}
		if _, err := store.GetSession(ctx, second.Token); err == nil {
			t.Error("the ended session is still there")
		}
	})
}
