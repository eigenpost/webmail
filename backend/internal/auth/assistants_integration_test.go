//go:build integration

package auth

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/imap"
)

// assistantUser makes a user with a primary and a second account on the real
// database, and returns the user and both account IDs.
func assistantUser(t *testing.T, store *PostgresStore, name string) (userID, primary, second string) {
	t.Helper()
	ctx := context.Background()
	tag := fmt.Sprintf("%s-assistants-%d", name, time.Now().UnixNano())
	user, account, err := store.CreateSignedInUser(ctx, MailAccount{
		IMAPHost: "imap.example.com", IMAPPort: 993, IMAPTLSMode: imap.TLSModeTLS,
		IMAPUsername: tag + "@example.com", IMAPSecretEncrypted: []byte{1},
	}, tag+"@example.com")
	if err != nil {
		t.Fatal(err)
	}
	other, err := store.InsertMailAccount(ctx, MailAccount{
		OwnerUserID: user.ID, IMAPHost: "imap.example.org", IMAPPort: 993, IMAPTLSMode: imap.TLSModeTLS,
		IMAPUsername: tag + "@example.org", IMAPSecretEncrypted: []byte{1},
	})
	if err != nil {
		t.Fatal(err)
	}
	return user.ID, account.ID, other.ID
}

func TestAssistants_Integration(t *testing.T) {
	store := integrationStore(t)
	ctx := context.Background()
	a := NewAssistants(store)
	alice, aliceA, aliceB := assistantUser(t, store, "alice")
	bob, bobA, _ := assistantUser(t, store, "bob")

	c, secret, err := a.Create(ctx, alice, NewAssistant{Name: "  Claude  ", Permission: AssistantPermissionRead, AccountIDs: []string{aliceB, aliceA}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if c.Name != "Claude" || c.UserID != alice || len(c.AccountIDs) != 2 || c.Origin != AssistantOriginSecret || c.CreatedAt.IsZero() {
		t.Fatalf("created %+v", c)
	}
	if !assistantSecretShape.MatchString(secret) {
		t.Fatalf("secret %q", secret)
	}

	t.Run("only the hash is stored", func(t *testing.T) {
		var stored []byte
		if err := store.pool.QueryRow(ctx, `SELECT secret_hash FROM assistant_connections WHERE id = $1`, c.ID).Scan(&stored); err != nil {
			t.Fatal(err)
		}
		if string(stored) != string(HashAssistantSecret(secret)) {
			t.Fatalf("stored %x", stored)
		}
	})

	t.Run("someone else's account is refused and nothing is stored", func(t *testing.T) {
		before, _ := a.List(ctx, alice)
		for _, ids := range [][]string{{bobA}, {aliceA, bobA}, {"not-a-uuid"}, {"00000000-0000-4000-8000-000000000000"}} {
			if _, _, err := a.Create(ctx, alice, NewAssistant{Name: "X", Permission: AssistantPermissionRead, AccountIDs: ids}); !errors.Is(err, ErrInvalidAssistantAccounts) {
				t.Errorf("accounts %v: %v", ids, err)
			}
		}
		after, _ := a.List(ctx, alice)
		if len(after) != len(before) {
			t.Fatalf("a refused create stored a connection: %d then %d", len(before), len(after))
		}
	})

	t.Run("scoped to the owner", func(t *testing.T) {
		if _, err := a.Get(ctx, bob, c.ID); !errors.Is(err, ErrAssistantNotFound) {
			t.Fatalf("bob got alice's: %v", err)
		}
		if _, err := a.Get(ctx, alice, "not-a-uuid"); !errors.Is(err, ErrAssistantNotFound) {
			t.Fatalf("malformed id: %v", err)
		}
		name := "Mine"
		if _, err := a.Update(ctx, bob, c.ID, AssistantChange{Name: &name}); !errors.Is(err, ErrAssistantNotFound) {
			t.Fatalf("bob renamed alice's: %v", err)
		}
		if err := a.Delete(ctx, bob, c.ID); !errors.Is(err, ErrAssistantNotFound) {
			t.Fatalf("bob deleted alice's: %v", err)
		}
		if list, _ := a.List(ctx, bob); len(list) != 0 {
			t.Fatalf("bob lists %+v", list)
		}
	})

	t.Run("authenticate and last used", func(t *testing.T) {
		got, err := a.Authenticate(ctx, secret)
		if err != nil || got.ID != c.ID || got.UserID != alice || len(got.AccountIDs) != 2 || got.LastUsedAt == nil {
			t.Fatalf("Authenticate = %+v, %v", got, err)
		}
		// Read back, at the database's precision.
		stored, err := a.Get(ctx, alice, c.ID)
		if err != nil || stored.LastUsedAt == nil {
			t.Fatalf("Get = %+v, %v", stored, err)
		}
		first := *stored.LastUsedAt
		// A second instance writing within the minute leaves it.
		if err := store.TouchAssistantConnection(ctx, alice, c.ID, first.Add(30*time.Second)); err != nil {
			t.Fatal(err)
		}
		again, _ := a.Get(ctx, alice, c.ID)
		if again.LastUsedAt == nil || !again.LastUsedAt.Equal(first) {
			t.Fatalf("last used moved within the minute: %v, want %v", again.LastUsedAt, first)
		}
		later := first.Add(time.Minute)
		if err := store.TouchAssistantConnection(ctx, alice, c.ID, later); err != nil {
			t.Fatal(err)
		}
		again, _ = a.Get(ctx, alice, c.ID)
		if again.LastUsedAt == nil || !again.LastUsedAt.Equal(later) {
			t.Fatalf("last used %v after a minute, want %v", again.LastUsedAt, later)
		}
		unknown, _, err := NewAssistantSecret()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := a.Authenticate(ctx, unknown); !errors.Is(err, ErrAssistantSecretInvalid) {
			t.Fatalf("unknown secret: %v", err)
		}
	})

	t.Run("update", func(t *testing.T) {
		name, draft, one := " Desk ", AssistantPermissionDraft, []string{aliceB}
		got, err := a.Update(ctx, alice, c.ID, AssistantChange{Name: &name, Permission: &draft, AccountIDs: &one})
		if err != nil || got.Name != "Desk" || !got.CanDraft() || len(got.AccountIDs) != 1 || got.AccountIDs[0] != aliceB {
			t.Fatalf("Update = %+v, %v", got, err)
		}
		foreign := []string{bobA}
		if _, err := a.Update(ctx, alice, c.ID, AssistantChange{AccountIDs: &foreign}); !errors.Is(err, ErrInvalidAssistantAccounts) {
			t.Fatalf("foreign account: %v", err)
		}
		if got, _ := a.Get(ctx, alice, c.ID); len(got.AccountIDs) != 1 || got.AccountIDs[0] != aliceB {
			t.Fatalf("a refused grant change wrote %v", got.AccountIDs)
		}
		both := []string{aliceA, aliceB}
		if _, err := a.Update(ctx, alice, c.ID, AssistantChange{AccountIDs: &both}); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("activity pages and prunes", func(t *testing.T) {
		count := 2
		for i := range 60 {
			if err := a.Record(ctx, AssistantActivity{ConnectionID: c.ID, Tool: fmt.Sprintf("call-%d", i), AccountID: aliceA, Folder: "INBOX", Count: &count, Outcome: AssistantOK}); err != nil {
				t.Fatal(err)
			}
		}
		uid := uint32(4000000000)
		if err := a.Record(ctx, AssistantActivity{ConnectionID: c.ID, Tool: "create_draft", AccountID: "made-up", DraftUID: &uid, Outcome: AssistantRefused, Reason: "account"}); err != nil {
			t.Fatalf("an account id that isn't one: %v", err)
		}
		page, err := a.Activity(ctx, alice, c.ID, 0)
		if err != nil || len(page.Entries) != AssistantActivityPageSize || page.Next == 0 {
			t.Fatalf("first page: %d entries, next %d, %v", len(page.Entries), page.Next, err)
		}
		newest := page.Entries[0]
		if newest.Tool != "create_draft" || newest.AccountID != "" || newest.DraftUID == nil || *newest.DraftUID != uid || newest.Reason != "account" || newest.Count != nil {
			t.Fatalf("newest entry %+v", newest)
		}
		if e := page.Entries[1]; e.Tool != "call-59" || e.AccountID != aliceA || e.Folder != "INBOX" || *e.Count != 2 || e.DraftUID != nil {
			t.Fatalf("second entry %+v", e)
		}
		rest, err := a.Activity(ctx, alice, c.ID, page.Next)
		if err != nil || len(rest.Entries) != 11 || rest.Next != 0 || rest.Entries[10].Tool != "call-0" {
			t.Fatalf("second page: %+v, %v", rest, err)
		}
		if _, err := a.Activity(ctx, bob, c.ID, 0); !errors.Is(err, ErrAssistantNotFound) {
			t.Fatalf("bob read alice's activity: %v", err)
		}

		old := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
		if err := a.Record(ctx, AssistantActivity{ConnectionID: c.ID, At: old, Tool: "old", Outcome: AssistantOK}); err != nil {
			t.Fatal(err)
		}
		n, err := store.PruneAssistantActivity(ctx, old.Add(time.Hour))
		if err != nil || n < 1 {
			t.Fatalf("prune = %d, %v", n, err)
		}
		left, _ := a.Activity(ctx, alice, c.ID, 0)
		if left.Entries[0].Tool != "create_draft" {
			t.Fatalf("prune removed recent entries or kept the old one: newest %q", left.Entries[0].Tool)
		}
		for _, e := range left.Entries {
			if e.Tool == "old" {
				t.Fatal("the old entry survived the prune")
			}
		}
	})

	t.Run("draft rows", func(t *testing.T) {
		d := AssistantDraft{ConnectionID: c.ID, AccountID: aliceA, Folder: "Drafts", UIDValidity: 4000000001, UID: 4000000002, MessageID: "<one@example.com>"}
		if err := a.RecordDraft(ctx, alice, d); err != nil {
			t.Fatal(err)
		}
		// Writing the same row again replaces it.
		if err := a.RecordDraft(ctx, alice, d); err != nil {
			t.Fatalf("same row again: %v", err)
		}
		got, err := a.FindDraft(ctx, alice, aliceA, "Drafts", d.UIDValidity, d.UID)
		if err != nil || got.ConnectionName != "Desk" || got.MessageID != "<one@example.com>" || got.UID != d.UID || got.UIDValidity != d.UIDValidity {
			t.Fatalf("FindDraft = %+v, %v", got, err)
		}
		if _, err := a.FindDraft(ctx, bob, aliceA, "Drafts", d.UIDValidity, d.UID); !errors.Is(err, ErrAssistantDraftNotFound) {
			t.Fatalf("bob found alice's draft: %v", err)
		}
		if err := a.RecordDraft(ctx, alice, AssistantDraft{ConnectionID: c.ID, AccountID: bobA, Folder: "Drafts", UIDValidity: 1, UID: 1, MessageID: "<x@example.net>"}); !errors.Is(err, ErrAssistantNotFound) {
			t.Fatalf("a row on bob's account: %v", err)
		}
		if err := a.MoveDraft(ctx, alice, aliceA, "Drafts", d.UIDValidity, d.UID, 9, "<two@example.com>"); err != nil {
			t.Fatal(err)
		}
		if _, err := a.FindDraft(ctx, alice, aliceA, "Drafts", d.UIDValidity, d.UID); !errors.Is(err, ErrAssistantDraftNotFound) {
			t.Fatalf("old UID after move: %v", err)
		}
		if err := a.MoveDraft(ctx, alice, aliceA, "Drafts", d.UIDValidity, d.UID, 10, "<x@example.com>"); !errors.Is(err, ErrAssistantDraftNotFound) {
			t.Fatalf("moving a gone UID: %v", err)
		}
		list, err := a.Drafts(ctx, alice, aliceA)
		if err != nil || len(list) != 1 || list[0].UID != 9 || list[0].MessageID != "<two@example.com>" {
			t.Fatalf("Drafts = %+v, %v", list, err)
		}
		if err := a.ForgetDraft(ctx, alice, aliceA, "Drafts", d.UIDValidity, 9); err != nil {
			t.Fatal(err)
		}
		if list, _ := a.Drafts(ctx, alice, aliceA); len(list) != 0 {
			t.Fatalf("forgotten row listed: %+v", list)
		}
	})

	t.Run("revoke", func(t *testing.T) {
		revoked, err := a.Revoke(ctx, alice, c.ID)
		if err != nil || revoked.RevokedAt == nil {
			t.Fatalf("Revoke = %+v, %v", revoked, err)
		}
		again, err := a.Revoke(ctx, alice, c.ID)
		if err != nil || !again.RevokedAt.Equal(*revoked.RevokedAt) {
			t.Fatalf("second revoke moved the time: %+v, %v", again, err)
		}
		if _, err := a.Authenticate(ctx, secret); !errors.Is(err, ErrAssistantRevoked) {
			t.Fatalf("Authenticate after revoke: %v", err)
		}
		read, one := AssistantPermissionRead, []string{aliceA}
		if _, err := a.Update(ctx, alice, c.ID, AssistantChange{Permission: &read}); !errors.Is(err, ErrAssistantRevoked) {
			t.Fatalf("permission on revoked: %v", err)
		}
		if _, err := a.Update(ctx, alice, c.ID, AssistantChange{AccountIDs: &one}); !errors.Is(err, ErrAssistantRevoked) {
			t.Fatalf("accounts on revoked: %v", err)
		}
		name := "Old desk"
		if got, err := a.Update(ctx, alice, c.ID, AssistantChange{Name: &name}); err != nil || got.Name != name {
			t.Fatalf("rename revoked = %+v, %v", got, err)
		}
	})

	t.Run("revoke all", func(t *testing.T) {
		_, s1, err := a.Create(ctx, alice, NewAssistant{Name: "One", Permission: AssistantPermissionRead, AccountIDs: []string{aliceA}})
		if err != nil {
			t.Fatal(err)
		}
		_, bobSecret, err := a.Create(ctx, bob, NewAssistant{Name: "Bob's", Permission: AssistantPermissionRead, AccountIDs: []string{bobA}})
		if err != nil {
			t.Fatal(err)
		}
		if err := store.RevokeAllAssistantConnections(ctx, alice, time.Now()); err != nil {
			t.Fatal(err)
		}
		list, _ := a.List(ctx, alice)
		for _, c := range list {
			if !c.Revoked() {
				t.Fatalf("%q not revoked", c.Name)
			}
		}
		if _, err := a.Authenticate(ctx, s1); !errors.Is(err, ErrAssistantRevoked) {
			t.Fatalf("alice's new connection still works: %v", err)
		}
		if _, err := a.Authenticate(ctx, bobSecret); err != nil {
			t.Fatalf("bob's connection revoked by alice's: %v", err)
		}
	})
}

func TestAssistants_Integration_Cascades(t *testing.T) {
	store := integrationStore(t)
	ctx := context.Background()
	a := NewAssistants(store)
	alice, aliceA, aliceB := assistantUser(t, store, "alice")

	c, _, err := a.Create(ctx, alice, NewAssistant{Name: "Claude", Permission: AssistantPermissionDraft, AccountIDs: []string{aliceA, aliceB}})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.RecordDraft(ctx, alice, AssistantDraft{ConnectionID: c.ID, AccountID: aliceB, Folder: "Drafts", UIDValidity: 1, UID: 1, MessageID: "<a@example.org>"}); err != nil {
		t.Fatal(err)
	}
	if err := a.Record(ctx, AssistantActivity{ConnectionID: c.ID, Tool: "list_folders", AccountID: aliceB, Outcome: AssistantOK}); err != nil {
		t.Fatal(err)
	}
	countRows := func(t *testing.T, query string, args ...any) int {
		t.Helper()
		var n int
		if err := store.pool.QueryRow(ctx, query, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	// Removing an account removes its grants and draft rows; the connection
	// and its activity stay.
	if err := store.DeleteMailAccount(ctx, alice, aliceB); err != nil {
		t.Fatal(err)
	}
	got, err := a.Get(ctx, alice, c.ID)
	if err != nil || len(got.AccountIDs) != 1 || got.AccountIDs[0] != aliceA {
		t.Fatalf("after removing an account = %+v, %v", got, err)
	}
	if n := countRows(t, `SELECT count(*) FROM assistant_drafts WHERE account_id = $1`, aliceB); n != 0 {
		t.Fatalf("%d draft rows of a removed account", n)
	}
	if page, _ := a.Activity(ctx, alice, c.ID, 0); len(page.Entries) != 1 {
		t.Fatalf("activity after removing an account: %+v", page.Entries)
	}

	// Deleting the connection removes its grants, activity and draft rows.
	other, _, err := a.Create(ctx, alice, NewAssistant{Name: "Other", Permission: AssistantPermissionDraft, AccountIDs: []string{aliceA}})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.RecordDraft(ctx, alice, AssistantDraft{ConnectionID: other.ID, AccountID: aliceA, Folder: "Drafts", UIDValidity: 1, UID: 2, MessageID: "<b@example.com>"}); err != nil {
		t.Fatal(err)
	}
	if err := a.Record(ctx, AssistantActivity{ConnectionID: other.ID, Tool: "create_draft", Outcome: AssistantOK}); err != nil {
		t.Fatal(err)
	}
	if err := a.Delete(ctx, alice, other.ID); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"assistant_connection_accounts", "assistant_activity", "assistant_drafts"} {
		if n := countRows(t, `SELECT count(*) FROM `+table+` WHERE connection_id = $1`, other.ID); n != 0 {
			t.Fatalf("%d rows left in %s after deleting the connection", n, table)
		}
	}

	// Deleting the user removes everything of theirs.
	if _, err := store.pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, alice); err != nil {
		t.Fatal(err)
	}
	if n := countRows(t, `SELECT count(*) FROM assistant_connections WHERE user_id = $1`, alice); n != 0 {
		t.Fatalf("%d connections left after deleting the user", n)
	}
	for _, table := range []string{"assistant_connection_accounts", "assistant_activity", "assistant_drafts"} {
		if n := countRows(t, `SELECT count(*) FROM `+table+` WHERE connection_id = $1`, c.ID); n != 0 {
			t.Fatalf("%d rows left in %s after deleting the user", n, table)
		}
	}
}
