//go:build integration

package auth

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/imap"
)

// Sign-ins are kept per person with only a hash of the session, listed
// newest first within the window with the current one marked, pruned by
// age, and other sessions end leaving this one.
func TestSignIns_Integration(t *testing.T) {
	store := integrationStore(t)
	ctx := context.Background()
	newUser := func(t *testing.T) User {
		t.Helper()
		user, _, err := store.CreateUserWithPrimaryAccount(ctx, MailAccount{
			IMAPHost: "imap.example.com", IMAPPort: 993, IMAPTLSMode: imap.TLSModeTLS,
			IMAPUsername: fmt.Sprintf("alice-sign-ins-%d", time.Now().UnixNano()), IMAPSecretEncrypted: []byte{1},
		})
		if err != nil {
			t.Fatal(err)
		}
		return user
	}
	alice, bob := newUser(t), newUser(t)
	now := time.Now().Truncate(time.Microsecond)
	token, err := GenerateSessionToken()
	if err != nil {
		t.Fatal(err)
	}
	for _, in := range []SignIn{
		{UserID: alice.ID, At: now.Add(-40 * 24 * time.Hour), Result: SignInOK},
		{UserID: alice.ID, At: now.Add(-2 * time.Hour), Result: SignInWrongPassword, ClientAddress: "2001:db8::1", UserAgent: "curl/8.0"},
		{UserID: alice.ID, At: now.Add(-time.Hour), Result: SignInOK, ClientAddress: "192.0.2.7", UserAgent: "Firefox/133.0", SessionToken: token},
		{UserID: alice.ID, At: now, Result: SignInTwoFactorFailed},
		{UserID: bob.ID, At: now, Result: SignInOK},
	} {
		if err := store.RecordSignIn(ctx, in); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("only a hash of the session is kept", func(t *testing.T) {
		var raw int
		if err := store.pool.QueryRow(ctx, `SELECT count(*) FROM sign_ins WHERE session_token_hash = $1`, token).Scan(&raw); err != nil || raw != 0 {
			t.Fatalf("the token itself is kept: %d, %v", raw, err)
		}
	})
	t.Run("a result outside the list is refused", func(t *testing.T) {
		if err := store.RecordSignIn(ctx, SignIn{UserID: alice.ID, At: now, Result: "maybe"}); err == nil {
			t.Fatal("kept")
		}
	})
	t.Run("list", func(t *testing.T) {
		list, err := store.ListSignIns(ctx, alice.ID, token, now.Add(-SignInsKeep), MaxSignIns)
		if err != nil {
			t.Fatal(err)
		}
		if len(list) != 3 || list[0].Result != SignInTwoFactorFailed || list[1].Result != SignInOK || list[2].Result != SignInWrongPassword {
			t.Fatalf("list = %+v", list)
		}
		if list[0].Current || !list[1].Current || list[2].Current {
			t.Errorf("current = %v %v %v", list[0].Current, list[1].Current, list[2].Current)
		}
		if list[1].ClientAddress != "192.0.2.7" || list[1].UserAgent != "Firefox/133.0" || !list[1].At.Equal(now.Add(-time.Hour)) {
			t.Errorf("entry = %+v", list[1])
		}
		none, err := store.ListSignIns(ctx, alice.ID, "", now.Add(-SignInsKeep), 2)
		if err != nil || len(none) != 2 || none[0].Current || none[1].Current {
			t.Errorf("without a session, limited to 2: %+v, %v", none, err)
		}
	})
	t.Run("prune", func(t *testing.T) {
		n, err := store.PruneSignIns(ctx, now.Add(-SignInsKeep))
		if err != nil || n < 1 {
			t.Fatalf("pruned %d, %v", n, err)
		}
		var left int
		if err := store.pool.QueryRow(ctx, `SELECT count(*) FROM sign_ins WHERE user_id = $1`, alice.ID).Scan(&left); err != nil || left != 3 {
			t.Fatalf("left %d, %v", left, err)
		}
	})
	t.Run("end other sessions", func(t *testing.T) {
		other, err := GenerateSessionToken()
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range []Session{{Token: token, UserID: alice.ID}, {Token: other, UserID: alice.ID}} {
			s.ExpiresAt = now.Add(time.Hour)
			if err := store.CreateSession(ctx, s); err != nil {
				t.Fatal(err)
			}
		}
		n, err := store.DeleteOtherSessions(ctx, alice.ID, token)
		if err != nil || n != 1 {
			t.Fatalf("ended %d, %v", n, err)
		}
		if _, err := store.GetSession(ctx, token); err != nil {
			t.Errorf("this session ended: %v", err)
		}
		if _, err := store.GetSession(ctx, other); err == nil {
			t.Error("the other session is still there")
		}
	})
}
