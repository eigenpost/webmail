package auth

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"
)

// assistantFixture is alice with two accounts and bob with one, on the fake store.
type assistantFixture struct {
	store      *fakeStore
	assistants *Assistants
	clock      time.Time
	alice, bob string
	// aliceA and aliceB are alice's accounts, bobA bob's.
	aliceA, aliceB, bobA string
}

func newAssistantFixture(t *testing.T) *assistantFixture {
	t.Helper()
	ctx := context.Background()
	f := &assistantFixture{store: newFakeStore(), clock: time.Date(2026, 11, 2, 9, 0, 0, 0, time.UTC)}
	f.assistants = NewAssistants(f.store)
	f.assistants.now = func() time.Time { return f.clock }

	alice, aliceA, err := f.store.CreateSignedInUser(ctx, MailAccount{IMAPHost: "imap.example.com", IMAPUsername: "alice@example.com"}, "alice@example.com")
	if err != nil {
		t.Fatal(err)
	}
	aliceB, err := f.store.InsertMailAccount(ctx, MailAccount{OwnerUserID: alice.ID, IMAPHost: "imap.example.org", IMAPUsername: "alice@example.org"})
	if err != nil {
		t.Fatal(err)
	}
	bob, bobA, err := f.store.CreateSignedInUser(ctx, MailAccount{IMAPHost: "imap.example.net", IMAPUsername: "bob@example.net"}, "bob@example.net")
	if err != nil {
		t.Fatal(err)
	}
	f.alice, f.bob, f.aliceA, f.aliceB, f.bobA = alice.ID, bob.ID, aliceA.ID, aliceB.ID, bobA.ID
	return f
}

func (f *assistantFixture) create(t *testing.T, userID string, req NewAssistant) (AssistantConnection, string) {
	t.Helper()
	c, secret, err := f.assistants.Create(context.Background(), userID, req)
	if err != nil {
		t.Fatalf("Create(%+v): %v", req, err)
	}
	return c, secret
}

var assistantSecretShape = regexp.MustCompile(`^imapio_ac_[A-Za-z0-9_-]{43}$`)

func TestAssistantCreate_TrimsTheNameAndReturnsTheSecretOnce(t *testing.T) {
	f := newAssistantFixture(t)
	ctx := context.Background()
	c, secret := f.create(t, f.alice, NewAssistant{Name: "  Claude  ", Permission: AssistantPermissionRead, AccountIDs: []string{f.aliceA}})

	if c.Name != "Claude" || c.Permission != AssistantPermissionRead || c.Origin != AssistantOriginSecret || c.UserID != f.alice {
		t.Fatalf("connection = %+v", c)
	}
	if len(c.AccountIDs) != 1 || c.AccountIDs[0] != f.aliceA || c.Revoked() || c.LastUsedAt != nil {
		t.Fatalf("connection = %+v", c)
	}
	if !assistantSecretShape.MatchString(secret) {
		t.Fatalf("secret %q doesn't match %s", secret, assistantSecretShape)
	}

	// Only the SHA-256 is kept.
	want := sha256.Sum256([]byte(secret))
	stored := f.store.assistants.connections[0].hash
	if !bytes.Equal(stored, want[:]) || bytes.Contains(stored, []byte(secret)) {
		t.Fatalf("stored hash %x, want %x", stored, want)
	}

	// Nothing read back carries the secret.
	list, err := f.assistants.List(ctx, f.alice)
	if err != nil || len(list) != 1 || list[0].ID != c.ID || list[0].Name != "Claude" {
		t.Fatalf("List = %+v, %v", list, err)
	}
	got, err := f.assistants.Get(ctx, f.alice, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if s := fmt.Sprintf("%+v %+v", list, got); strings.Contains(s, secret) || strings.Contains(s, strings.TrimPrefix(secret, AssistantSecretPrefix)) {
		t.Fatalf("a read-back connection carries the secret: %s", s)
	}
}

func TestAssistantCreate_SecretsAreNewEachTime(t *testing.T) {
	f := newAssistantFixture(t)
	seen := map[string]bool{}
	for range 20 {
		_, secret := f.create(t, f.alice, NewAssistant{Name: "Claude", Permission: AssistantPermissionDraft, AccountIDs: []string{f.aliceA}})
		if seen[secret] || !assistantSecretShape.MatchString(secret) {
			t.Fatalf("secret %q repeated or malformed", secret)
		}
		seen[secret] = true
	}
}

func TestAssistantCreate_Validation(t *testing.T) {
	f := newAssistantFixture(t)
	ok := func(r NewAssistant) NewAssistant {
		if r.Permission == "" {
			r.Permission = AssistantPermissionRead
		}
		if r.AccountIDs == nil {
			r.AccountIDs = []string{f.aliceA}
		}
		return r
	}
	for _, tc := range []struct {
		name string
		req  NewAssistant
		want error
	}{
		{"empty name", ok(NewAssistant{Name: ""}), ErrInvalidAssistantName},
		{"only spaces", ok(NewAssistant{Name: " \t\n "}), ErrInvalidAssistantName},
		{"81 characters", ok(NewAssistant{Name: strings.Repeat("a", 81)}), ErrInvalidAssistantName},
		{"81 characters after trimming", ok(NewAssistant{Name: " " + strings.Repeat("é", 81) + " "}), ErrInvalidAssistantName},
		{"no permission", NewAssistant{Name: "Claude", Permission: "", AccountIDs: []string{f.aliceA}}, ErrInvalidAssistantPermission},
		{"unknown permission", ok(NewAssistant{Name: "Claude", Permission: "write"}), ErrInvalidAssistantPermission},
		{"upper-case permission", ok(NewAssistant{Name: "Claude", Permission: "READ"}), ErrInvalidAssistantPermission},
		{"no accounts", NewAssistant{Name: "Claude", Permission: AssistantPermissionRead, AccountIDs: []string{}}, ErrInvalidAssistantAccounts},
		{"empty account id", ok(NewAssistant{Name: "Claude", AccountIDs: []string{""}}), ErrInvalidAssistantAccounts},
		{"someone else's account", ok(NewAssistant{Name: "Claude", AccountIDs: []string{f.bobA}}), ErrInvalidAssistantAccounts},
		{"own and someone else's", ok(NewAssistant{Name: "Claude", AccountIDs: []string{f.aliceA, f.bobA}}), ErrInvalidAssistantAccounts},
		{"unknown account", ok(NewAssistant{Name: "Claude", AccountIDs: []string{"not-an-account"}}), ErrInvalidAssistantAccounts},
	} {
		_, secret, err := f.assistants.Create(context.Background(), f.alice, tc.req)
		if !errors.Is(err, tc.want) || secret != "" {
			t.Errorf("%s: Create = %q, %v; want %v", tc.name, secret, err, tc.want)
		}
	}
	if list, _ := f.assistants.List(context.Background(), f.alice); len(list) != 0 {
		t.Fatalf("a refused create stored %+v", list)
	}
}

func TestAssistantCreate_NameLengthCountsCharacters(t *testing.T) {
	f := newAssistantFixture(t)
	for _, name := range []string{"a", strings.Repeat("a", 80), strings.Repeat("é", 80), "  " + strings.Repeat("日", 80) + "\t"} {
		c, _ := f.create(t, f.alice, NewAssistant{Name: name, Permission: AssistantPermissionRead, AccountIDs: []string{f.aliceA}})
		if c.Name != strings.TrimSpace(name) {
			t.Errorf("name %q stored as %q", name, c.Name)
		}
	}
}

func TestAssistantCreate_AccountsAreSortedOnce(t *testing.T) {
	f := newAssistantFixture(t)
	c, _ := f.create(t, f.alice, NewAssistant{Name: "Claude", Permission: AssistantPermissionRead, AccountIDs: []string{f.aliceB, f.aliceA, f.aliceB}})
	want := []string{f.aliceA, f.aliceB}
	if want[0] > want[1] {
		want[0], want[1] = want[1], want[0]
	}
	if len(c.AccountIDs) != 2 || c.AccountIDs[0] != want[0] || c.AccountIDs[1] != want[1] {
		t.Fatalf("accounts = %v, want %v", c.AccountIDs, want)
	}
	if !c.Granted(f.aliceA) || !c.Granted(f.aliceB) || c.Granted(f.bobA) {
		t.Fatalf("Granted wrong for %v", c.AccountIDs)
	}
}

func TestAssistantCreate_SignInOrigin(t *testing.T) {
	f := newAssistantFixture(t)
	c, _ := f.create(t, f.alice, NewAssistant{Name: "Web", Permission: AssistantPermissionRead, AccountIDs: []string{f.aliceA}, Origin: AssistantOriginSignIn, ClientID: "https://assistant.example.net/client"})
	if c.Origin != AssistantOriginSignIn || c.ClientID != "https://assistant.example.net/client" {
		t.Fatalf("connection = %+v", c)
	}
	c, _ = f.create(t, f.alice, NewAssistant{Name: "Local", Permission: AssistantPermissionRead, AccountIDs: []string{f.aliceA}, ClientID: "ignored"})
	if c.Origin != AssistantOriginSecret || c.ClientID != "" {
		t.Fatalf("a secret connection kept a client id: %+v", c)
	}
}

func TestAssistantUpdate(t *testing.T) {
	f := newAssistantFixture(t)
	ctx := context.Background()
	c, _ := f.create(t, f.alice, NewAssistant{Name: "Claude", Permission: AssistantPermissionRead, AccountIDs: []string{f.aliceA}})
	name, draft, both := "  Desk  ", AssistantPermissionDraft, []string{f.aliceA, f.aliceB}

	got, err := f.assistants.Update(ctx, f.alice, c.ID, AssistantChange{Name: &name})
	if err != nil || got.Name != "Desk" || got.Permission != AssistantPermissionRead || len(got.AccountIDs) != 1 {
		t.Fatalf("rename = %+v, %v", got, err)
	}
	got, err = f.assistants.Update(ctx, f.alice, c.ID, AssistantChange{Permission: &draft, AccountIDs: &both})
	if err != nil || got.Name != "Desk" || !got.CanDraft() || len(got.AccountIDs) != 2 {
		t.Fatalf("change = %+v, %v", got, err)
	}

	empty, long, write, foreign := " ", strings.Repeat("x", 81), AssistantPermission("write"), []string{f.bobA}
	none := []string{}
	for _, tc := range []struct {
		name   string
		change AssistantChange
		want   error
	}{
		{"empty name", AssistantChange{Name: &empty}, ErrInvalidAssistantName},
		{"long name", AssistantChange{Name: &long}, ErrInvalidAssistantName},
		{"bad permission", AssistantChange{Permission: &write}, ErrInvalidAssistantPermission},
		{"no accounts", AssistantChange{AccountIDs: &none}, ErrInvalidAssistantAccounts},
		{"someone else's account", AssistantChange{AccountIDs: &foreign}, ErrInvalidAssistantAccounts},
	} {
		if _, err := f.assistants.Update(ctx, f.alice, c.ID, tc.change); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v, want %v", tc.name, err, tc.want)
		}
	}
	if got, _ := f.assistants.Get(ctx, f.alice, c.ID); got.Name != "Desk" || !got.CanDraft() || len(got.AccountIDs) != 2 {
		t.Fatalf("a refused change changed %+v", got)
	}

	if _, err := f.assistants.Update(ctx, f.bob, c.ID, AssistantChange{Name: &name}); !errors.Is(err, ErrAssistantNotFound) {
		t.Fatalf("bob renamed alice's connection: %v", err)
	}
	if _, err := f.assistants.Update(ctx, f.alice, "missing", AssistantChange{Name: &name}); !errors.Is(err, ErrAssistantNotFound) {
		t.Fatalf("unknown id: %v", err)
	}
}

func TestAssistantRevoked_CanBeRenamedNotRegranted(t *testing.T) {
	f := newAssistantFixture(t)
	ctx := context.Background()
	c, secret := f.create(t, f.alice, NewAssistant{Name: "Claude", Permission: AssistantPermissionRead, AccountIDs: []string{f.aliceA}})

	revoked, err := f.assistants.Revoke(ctx, f.alice, c.ID)
	if err != nil || revoked.RevokedAt == nil || !revoked.RevokedAt.Equal(f.clock) {
		t.Fatalf("Revoke = %+v, %v", revoked, err)
	}
	first := *revoked.RevokedAt
	f.clock = f.clock.Add(time.Hour)
	again, err := f.assistants.Revoke(ctx, f.alice, c.ID)
	if err != nil || !again.RevokedAt.Equal(first) {
		t.Fatalf("second Revoke = %+v, %v; want the first time kept", again, err)
	}
	if _, err := f.assistants.Authenticate(ctx, secret); !errors.Is(err, ErrAssistantRevoked) {
		t.Fatalf("Authenticate after revoke: %v", err)
	}

	name, draft, read, both, same := "Old Claude", AssistantPermissionDraft, AssistantPermissionRead, []string{f.aliceA, f.aliceB}, []string{f.aliceA}
	if got, err := f.assistants.Update(ctx, f.alice, c.ID, AssistantChange{Name: &name}); err != nil || got.Name != "Old Claude" || !got.Revoked() {
		t.Fatalf("rename revoked = %+v, %v", got, err)
	}
	if _, err := f.assistants.Update(ctx, f.alice, c.ID, AssistantChange{Permission: &draft}); !errors.Is(err, ErrAssistantRevoked) {
		t.Fatalf("permission on revoked: %v", err)
	}
	if _, err := f.assistants.Update(ctx, f.alice, c.ID, AssistantChange{AccountIDs: &both}); !errors.Is(err, ErrAssistantRevoked) {
		t.Fatalf("accounts on revoked: %v", err)
	}
	if _, err := f.assistants.Update(ctx, f.alice, c.ID, AssistantChange{Name: &name, Permission: &draft}); !errors.Is(err, ErrAssistantRevoked) {
		t.Fatalf("rename with permission on revoked: %v", err)
	}
	// Sending the values it already has is not a change.
	if _, err := f.assistants.Update(ctx, f.alice, c.ID, AssistantChange{Name: &name, Permission: &read, AccountIDs: &same}); err != nil {
		t.Fatalf("unchanged fields on revoked: %v", err)
	}
	if _, err := f.assistants.Revoke(ctx, f.bob, c.ID); !errors.Is(err, ErrAssistantNotFound) {
		t.Fatalf("bob revoked alice's connection: %v", err)
	}
}

func TestAssistantDelete(t *testing.T) {
	f := newAssistantFixture(t)
	ctx := context.Background()
	c, secret := f.create(t, f.alice, NewAssistant{Name: "Claude", Permission: AssistantPermissionDraft, AccountIDs: []string{f.aliceA}})
	if err := f.assistants.Record(ctx, AssistantActivity{ConnectionID: c.ID, Tool: "list_accounts", Outcome: AssistantOK}); err != nil {
		t.Fatal(err)
	}
	if err := f.assistants.RecordDraft(ctx, f.alice, AssistantDraft{ConnectionID: c.ID, AccountID: f.aliceA, Folder: "Drafts", UIDValidity: 1, UID: 7, MessageID: "<a@example.com>"}); err != nil {
		t.Fatal(err)
	}

	if err := f.assistants.Delete(ctx, f.bob, c.ID); !errors.Is(err, ErrAssistantNotFound) {
		t.Fatalf("bob deleted alice's connection: %v", err)
	}
	if err := f.assistants.Delete(ctx, f.alice, c.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.assistants.Get(ctx, f.alice, c.ID); !errors.Is(err, ErrAssistantNotFound) {
		t.Fatalf("Get after delete: %v", err)
	}
	if _, err := f.assistants.Authenticate(ctx, secret); !errors.Is(err, ErrAssistantSecretInvalid) {
		t.Fatalf("Authenticate after delete: %v", err)
	}
	if len(f.store.assistants.activity) != 0 || len(f.store.assistants.drafts) != 0 {
		t.Fatalf("delete left activity %v and drafts %v", f.store.assistants.activity, f.store.assistants.drafts)
	}
	if err := f.assistants.Delete(ctx, f.alice, c.ID); !errors.Is(err, ErrAssistantNotFound) {
		t.Fatalf("second delete: %v", err)
	}
}

func TestAssistantAuthenticate(t *testing.T) {
	f := newAssistantFixture(t)
	ctx := context.Background()
	c, secret := f.create(t, f.alice, NewAssistant{Name: "Claude", Permission: AssistantPermissionRead, AccountIDs: []string{f.aliceA, f.aliceB}})

	got, err := f.assistants.Authenticate(ctx, secret)
	if err != nil || got.ID != c.ID || got.UserID != f.alice || len(got.AccountIDs) != 2 || got.Permission != AssistantPermissionRead {
		t.Fatalf("Authenticate = %+v, %v", got, err)
	}

	other, _, err := NewAssistantSecret()
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"", "imapio_ac_", secret[:len(secret)-1], secret + "a", strings.ToUpper(secret[:10]) + secret[10:],
		strings.TrimPrefix(secret, AssistantSecretPrefix), "Bearer " + secret, secret[:20] + "+" + secret[21:], other} {
		if _, err := f.assistants.Authenticate(ctx, s); !errors.Is(err, ErrAssistantSecretInvalid) {
			t.Errorf("Authenticate(%q) = %v, want ErrAssistantSecretInvalid", s, err)
		}
	}
}

func TestAssistantAuthenticate_LastUsedAtMostOnceAMinute(t *testing.T) {
	f := newAssistantFixture(t)
	ctx := context.Background()
	c, secret := f.create(t, f.alice, NewAssistant{Name: "Claude", Permission: AssistantPermissionRead, AccountIDs: []string{f.aliceA}})
	lastUsed := func() time.Time {
		t.Helper()
		got, err := f.assistants.Get(ctx, f.alice, c.ID)
		if err != nil || got.LastUsedAt == nil {
			t.Fatalf("last used: %+v, %v", got, err)
		}
		return *got.LastUsedAt
	}

	start := f.clock
	if got, err := f.assistants.Authenticate(ctx, secret); err != nil || got.LastUsedAt == nil || !got.LastUsedAt.Equal(start) {
		t.Fatalf("first use = %+v, %v", got, err)
	}
	f.clock = start.Add(59 * time.Second)
	if _, err := f.assistants.Authenticate(ctx, secret); err != nil {
		t.Fatal(err)
	}
	if got := lastUsed(); !got.Equal(start) {
		t.Fatalf("last used moved to %v within the minute", got)
	}
	// The store holds the same rule, for two instances writing at once.
	if err := f.store.TouchAssistantConnection(ctx, f.alice, c.ID, start.Add(30*time.Second)); err != nil {
		t.Fatal(err)
	}
	if got := lastUsed(); !got.Equal(start) {
		t.Fatalf("the store moved last used to %v within the minute", got)
	}
	f.clock = start.Add(time.Minute)
	if _, err := f.assistants.Authenticate(ctx, secret); err != nil {
		t.Fatal(err)
	}
	if got := lastUsed(); !got.Equal(f.clock) {
		t.Fatalf("last used = %v after a minute, want %v", got, f.clock)
	}
}

func TestAssistantActivity_PagesNewestFirst(t *testing.T) {
	f := newAssistantFixture(t)
	ctx := context.Background()
	c, _ := f.create(t, f.alice, NewAssistant{Name: "Claude", Permission: AssistantPermissionRead, AccountIDs: []string{f.aliceA}})
	other, _ := f.create(t, f.alice, NewAssistant{Name: "Other", Permission: AssistantPermissionRead, AccountIDs: []string{f.aliceA}})
	count, uid := 3, uint32(42)
	for i := range 120 {
		if err := f.assistants.Record(ctx, AssistantActivity{ConnectionID: c.ID, Tool: fmt.Sprintf("call-%d", i), AccountID: f.aliceA, Folder: "INBOX", Count: &count, DraftUID: &uid, Outcome: AssistantOK}); err != nil {
			t.Fatal(err)
		}
		if err := f.assistants.Record(ctx, AssistantActivity{ConnectionID: other.ID, Tool: "other", Outcome: AssistantRefused, Reason: "rate"}); err != nil {
			t.Fatal(err)
		}
	}

	var tools []string
	var before int64
	pages := 0
	for {
		page, err := f.assistants.Activity(ctx, f.alice, c.ID, before)
		if err != nil {
			t.Fatal(err)
		}
		pages++
		if len(page.Entries) > AssistantActivityPageSize {
			t.Fatalf("page of %d", len(page.Entries))
		}
		for _, e := range page.Entries {
			if e.ConnectionID != c.ID || e.At.IsZero() || *e.Count != 3 || *e.DraftUID != 42 || e.Folder != "INBOX" {
				t.Fatalf("entry %+v", e)
			}
			tools = append(tools, e.Tool)
		}
		if page.Next == 0 {
			break
		}
		if page.Next != page.Entries[len(page.Entries)-1].ID {
			t.Fatalf("next %d is not the last entry's id", page.Next)
		}
		before = page.Next
	}
	if pages != 3 || len(tools) != 120 || tools[0] != "call-119" || tools[119] != "call-0" {
		t.Fatalf("%d pages, %d entries, first %q, last %q", pages, len(tools), tools[0], tools[len(tools)-1])
	}

	if _, err := f.assistants.Activity(ctx, f.bob, c.ID, 0); !errors.Is(err, ErrAssistantNotFound) {
		t.Fatalf("bob read alice's activity: %v", err)
	}
}

func TestAssistantActivity_ExactlyOnePage(t *testing.T) {
	f := newAssistantFixture(t)
	ctx := context.Background()
	c, _ := f.create(t, f.alice, NewAssistant{Name: "Claude", Permission: AssistantPermissionRead, AccountIDs: []string{f.aliceA}})
	for range AssistantActivityPageSize {
		if err := f.assistants.Record(ctx, AssistantActivity{ConnectionID: c.ID, Tool: "list_folders", Outcome: AssistantOK}); err != nil {
			t.Fatal(err)
		}
	}
	page, err := f.assistants.Activity(ctx, f.alice, c.ID, 0)
	if err != nil || len(page.Entries) != AssistantActivityPageSize || page.Next != 0 {
		t.Fatalf("page = %d entries, next %d, %v", len(page.Entries), page.Next, err)
	}
	empty, _ := f.create(t, f.alice, NewAssistant{Name: "New", Permission: AssistantPermissionRead, AccountIDs: []string{f.aliceA}})
	if page, err := f.assistants.Activity(ctx, f.alice, empty.ID, 0); err != nil || len(page.Entries) != 0 || page.Next != 0 {
		t.Fatalf("empty page = %+v, %v", page, err)
	}
}

func TestAssistantActivity_Prune(t *testing.T) {
	f := newAssistantFixture(t)
	ctx := context.Background()
	c, _ := f.create(t, f.alice, NewAssistant{Name: "Claude", Permission: AssistantPermissionRead, AccountIDs: []string{f.aliceA}})
	now := f.clock
	for _, age := range []time.Duration{31 * 24 * time.Hour, 721 * time.Hour, 719 * time.Hour, time.Minute} {
		if err := f.assistants.Record(ctx, AssistantActivity{ConnectionID: c.ID, At: now.Add(-age), Tool: "search_messages", Outcome: AssistantOK}); err != nil {
			t.Fatal(err)
		}
	}
	n, err := f.assistants.PruneActivity(ctx, 720*time.Hour)
	if err != nil || n != 2 {
		t.Fatalf("PruneActivity = %d, %v; want 2", n, err)
	}
	page, _ := f.assistants.Activity(ctx, f.alice, c.ID, 0)
	if len(page.Entries) != 2 {
		t.Fatalf("%d entries left, want 2", len(page.Entries))
	}
}

func TestAssistantDrafts(t *testing.T) {
	f := newAssistantFixture(t)
	ctx := context.Background()
	c, _ := f.create(t, f.alice, NewAssistant{Name: "Claude", Permission: AssistantPermissionDraft, AccountIDs: []string{f.aliceA}})
	bobs, _ := f.create(t, f.bob, NewAssistant{Name: "Bob's", Permission: AssistantPermissionDraft, AccountIDs: []string{f.bobA}})
	d := AssistantDraft{ConnectionID: c.ID, AccountID: f.aliceA, Folder: "Drafts", UIDValidity: 5, UID: 10, MessageID: "<one@example.com>"}

	if err := f.assistants.RecordDraft(ctx, f.alice, d); err != nil {
		t.Fatal(err)
	}
	got, err := f.assistants.FindDraft(ctx, f.alice, f.aliceA, "Drafts", 5, 10)
	if err != nil || got.ConnectionID != c.ID || got.ConnectionName != "Claude" || got.MessageID != "<one@example.com>" {
		t.Fatalf("FindDraft = %+v, %v", got, err)
	}
	for _, tc := range []struct {
		name                string
		user, account, fold string
		validity, uid       uint32
	}{
		{"another UID", f.alice, f.aliceA, "Drafts", 5, 11},
		{"another UIDVALIDITY", f.alice, f.aliceA, "Drafts", 6, 10},
		{"another folder", f.alice, f.aliceA, "Entwürfe", 5, 10},
		{"another user", f.bob, f.aliceA, "Drafts", 5, 10},
	} {
		if _, err := f.assistants.FindDraft(ctx, tc.user, tc.account, tc.fold, tc.validity, tc.uid); !errors.Is(err, ErrAssistantDraftNotFound) {
			t.Errorf("%s: %v, want ErrAssistantDraftNotFound", tc.name, err)
		}
	}

	// Neither someone else's connection nor someone else's account takes a row.
	if err := f.assistants.RecordDraft(ctx, f.alice, AssistantDraft{ConnectionID: bobs.ID, AccountID: f.aliceA, Folder: "Drafts", UIDValidity: 5, UID: 12}); !errors.Is(err, ErrAssistantNotFound) {
		t.Fatalf("bob's connection: %v", err)
	}
	if err := f.assistants.RecordDraft(ctx, f.alice, AssistantDraft{ConnectionID: c.ID, AccountID: f.bobA, Folder: "Drafts", UIDValidity: 5, UID: 12}); !errors.Is(err, ErrAssistantNotFound) {
		t.Fatalf("bob's account: %v", err)
	}

	if err := f.assistants.MoveDraft(ctx, f.alice, f.aliceA, "Drafts", 5, 10, 13, "<two@example.com>"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.assistants.FindDraft(ctx, f.alice, f.aliceA, "Drafts", 5, 10); !errors.Is(err, ErrAssistantDraftNotFound) {
		t.Fatalf("old UID after move: %v", err)
	}
	if got, err := f.assistants.FindDraft(ctx, f.alice, f.aliceA, "Drafts", 5, 13); err != nil || got.MessageID != "<two@example.com>" {
		t.Fatalf("new UID after move = %+v, %v", got, err)
	}
	if err := f.assistants.MoveDraft(ctx, f.alice, f.aliceA, "Drafts", 5, 10, 14, "<x@example.com>"); !errors.Is(err, ErrAssistantDraftNotFound) {
		t.Fatalf("moving a gone UID: %v", err)
	}
	if err := f.assistants.MoveDraft(ctx, f.bob, f.aliceA, "Drafts", 5, 13, 14, "<x@example.com>"); !errors.Is(err, ErrAssistantDraftNotFound) {
		t.Fatalf("bob moved alice's draft row: %v", err)
	}

	list, err := f.assistants.Drafts(ctx, f.alice, f.aliceA)
	if err != nil || len(list) != 1 || list[0].UID != 13 || list[0].ConnectionName != "Claude" {
		t.Fatalf("Drafts = %+v, %v", list, err)
	}
	if list, _ := f.assistants.Drafts(ctx, f.bob, f.aliceA); len(list) != 0 {
		t.Fatalf("bob listed alice's drafts: %+v", list)
	}

	if err := f.assistants.ForgetDraft(ctx, f.bob, f.aliceA, "Drafts", 5, 13); err != nil {
		t.Fatal(err)
	}
	if _, err := f.assistants.FindDraft(ctx, f.alice, f.aliceA, "Drafts", 5, 13); err != nil {
		t.Fatalf("bob's forget removed alice's row: %v", err)
	}
	if err := f.assistants.ForgetDraft(ctx, f.alice, f.aliceA, "Drafts", 5, 13); err != nil {
		t.Fatal(err)
	}
	if list, _ := f.assistants.Drafts(ctx, f.alice, f.aliceA); len(list) != 0 {
		t.Fatalf("forgotten draft still listed: %+v", list)
	}
	if err := f.assistants.ForgetDraft(ctx, f.alice, f.aliceA, "Drafts", 5, 13); err != nil {
		t.Fatalf("forgetting twice: %v", err)
	}
}

func TestAssistantAccountRemoved_DropsItsGrantsAndDrafts(t *testing.T) {
	f := newAssistantFixture(t)
	ctx := context.Background()
	c, _ := f.create(t, f.alice, NewAssistant{Name: "Claude", Permission: AssistantPermissionDraft, AccountIDs: []string{f.aliceA, f.aliceB}})
	if err := f.assistants.RecordDraft(ctx, f.alice, AssistantDraft{ConnectionID: c.ID, AccountID: f.aliceB, Folder: "Drafts", UIDValidity: 1, UID: 1, MessageID: "<a@example.org>"}); err != nil {
		t.Fatal(err)
	}
	if err := f.store.DeleteMailAccount(ctx, f.alice, f.aliceB); err != nil {
		t.Fatal(err)
	}
	got, err := f.assistants.Get(ctx, f.alice, c.ID)
	if err != nil || got.Granted(f.aliceB) || !got.Granted(f.aliceA) {
		t.Fatalf("after removing the account = %+v, %v", got, err)
	}
	if list, _ := f.assistants.Drafts(ctx, f.alice, f.aliceB); len(list) != 0 {
		t.Fatalf("drafts of a removed account: %+v", list)
	}
}

// assistantsOf makes connections for userID on the change fixture's store.
func assistantsOf(t *testing.T, store *fakeStore, userID string, n int) *Assistants {
	t.Helper()
	ctx := context.Background()
	a := NewAssistants(store)
	user, err := store.GetUserByID(ctx, userID)
	if err != nil {
		t.Fatal(err)
	}
	for i := range n {
		if _, _, err := a.Create(ctx, userID, NewAssistant{Name: fmt.Sprintf("Assistant %d", i), Permission: AssistantPermissionRead, AccountIDs: []string{user.PrimaryAccountID}}); err != nil {
			t.Fatal(err)
		}
	}
	return a
}

func allRevoked(t *testing.T, a *Assistants, userID string) (revoked, total int) {
	t.Helper()
	list, err := a.List(context.Background(), userID)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range list {
		if c.Revoked() {
			revoked++
		}
	}
	return revoked, len(list)
}

func TestChangePassword_RevokesEveryAssistantConnection(t *testing.T) {
	f := newChangeFixture(t)
	a := assistantsOf(t, f.store, f.userID, 3)
	// Someone else's connection is not touched.
	bob, bobAccount, err := f.store.CreateSignedInUser(context.Background(), MailAccount{IMAPHost: "imap.example.net", IMAPUsername: "bob@example.net"}, "bob@example.net")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := a.Create(context.Background(), bob.ID, NewAssistant{Name: "Bob's", Permission: AssistantPermissionRead, AccountIDs: []string{bobAccount.ID}}); err != nil {
		t.Fatal(err)
	}

	if err := f.change("not-the-password", "new-password-1"); err == nil {
		t.Fatal("a wrong password changed the password")
	}
	if revoked, _ := allRevoked(t, a, f.userID); revoked != 0 {
		t.Fatalf("a refused change revoked %d connections", revoked)
	}

	if err := f.change("hunter2", "new-password-1"); err != nil {
		t.Fatalf("ChangePassword: %v", err)
	}
	if revoked, total := allRevoked(t, a, f.userID); revoked != 3 || total != 3 {
		t.Fatalf("%d of %d connections revoked, want all 3", revoked, total)
	}
	if revoked, _ := allRevoked(t, a, bob.ID); revoked != 0 {
		t.Fatal("bob's connection was revoked by alice's password change")
	}
}

func TestReset_RevokesEveryAssistantConnection(t *testing.T) {
	f := newResetFixture(t)
	a := assistantsOf(t, f.store, f.userID, 2)
	f.requestLink()
	if err := f.reset(f.mailer.token(t), "new-password-1", ""); err != nil {
		t.Fatalf("reset: %v", err)
	}
	if revoked, total := allRevoked(t, a, f.userID); revoked != 2 || total != 2 {
		t.Fatalf("%d of %d connections revoked, want both", revoked, total)
	}
}
