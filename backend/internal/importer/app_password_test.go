package importer

import (
	"context"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// lockedBuffer is a log destination written from any goroutine.
type lockedBuffer struct {
	mu  sync.Mutex
	buf strings.Builder
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// The import signs in to the bundled mailbox with an app password of its own,
// limited to mail, which is gone once the run ends; the mailbox keeps the
// password the import gave it, the person's.
func TestMailbox_AppPasswordForTheRun(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	var accounts []string
	f.mox.OnAppPasswordAdd(func(account, value string) {
		f.mu.Lock()
		f.made = append(f.made, value)
		accounts = append(accounts, account)
		f.mu.Unlock()
		f.target.SetPassword(value)
	})
	p, err := f.run(t, context.Background(), Hooks{})
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if p.State != StateDone || p.Copied != 5 {
		t.Fatalf("progress = %+v", p)
	}
	made := f.madeValues()
	if len(made) != 1 || !strings.HasPrefix(made[0], "epap_") {
		t.Fatalf("%d app passwords made, want 1", len(made))
	}
	// Made for the mailbox's own account, which CreateMailbox names after it.
	f.mu.Lock()
	madeFor := slices.Clone(accounts)
	f.mu.Unlock()
	if !slices.Equal(madeFor, []string{alice}) {
		t.Errorf("made for %v, want %s", madeFor, alice)
	}
	if f.target.Logins() == 0 {
		t.Error("the bundled server was never signed in to")
	}
	if names := f.mox.AppPasswordNames(alice); len(names) != 0 {
		t.Errorf("app passwords left after the run: %v", names)
	}
	password := f.store.passwords[alice]
	if password == "" || password == made[0] || !f.mox.SignsIn(alice, password) {
		t.Error("the mailbox doesn't sign in with the password the import gave it")
	}
}

// A run that stops halfway removes its app password all the same.
func TestMailbox_AppPasswordRemovedWhenTheRunStops(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	_, err := f.run(t, ctx, Hooks{Folder: func(string, string, int, int) { cancel() }})
	if err == nil {
		t.Fatal("the run went on after its context ended")
	}
	if len(f.madeValues()) != 1 {
		t.Fatalf("%d app passwords made, want 1", len(f.madeValues()))
	}
	if names := f.mox.AppPasswordNames(alice); len(names) != 0 {
		t.Errorf("app passwords left after a stopped run: %v", names)
	}
}

// One left by a run that stopped before removing it goes before a new one is
// made; the person's own app passwords stay.
func TestMailbox_LeftoverAppPasswordRemoved(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	const earlier = "Alice-import-password-1"
	if err := f.admin.CreateMailbox(context.Background(), alice, earlier); err != nil {
		t.Fatal(err)
	}
	f.store.passwords[alice] = earlier
	f.mox.AddAppPassword(alice, importAppPasswordName, "mail", time.Now())
	f.mox.AddAppPassword(alice, "Phone", "both", time.Now())

	if _, err := f.run(t, context.Background(), Hooks{}); err != nil {
		t.Fatalf("import: %v", err)
	}
	if len(f.madeValues()) != 1 {
		t.Fatalf("%d app passwords made, want 1", len(f.madeValues()))
	}
	if names := f.mox.AppPasswordNames(alice); !slices.Equal(names, []string{"Phone"}) {
		t.Errorf("app passwords after the run %v, want the person's alone", names)
	}
}

// Removing it failing is logged, never its value, and the next run removes
// what was left.
func TestMailbox_AppPasswordRemovalFails(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	logs := &lockedBuffer{}
	f.im.Logger = slog.New(slog.NewTextHandler(logs, nil))
	f.mox.RefuseNext("AppPasswordRemove", "database busy")
	if _, err := f.run(t, context.Background(), Hooks{}); err != nil {
		t.Fatalf("import: %v", err)
	}
	if names := f.mox.AppPasswordNames(alice); !slices.Equal(names, []string{importAppPasswordName}) {
		t.Fatalf("after a failed removal %v, want the import's left", names)
	}
	logged := logs.String()
	if !strings.Contains(logged, "removing the import's app password failed") {
		t.Error("the failed removal wasn't logged")
	}
	for _, v := range f.madeValues() {
		if strings.Contains(logged, v) {
			t.Fatal("an app password was logged")
		}
	}

	if _, err := f.run(t, context.Background(), Hooks{}); err != nil {
		t.Fatalf("the next import: %v", err)
	}
	if names := f.mox.AppPasswordNames(alice); len(names) != 0 {
		t.Errorf("after the next run %v, want none", names)
	}
	if len(f.madeValues()) != 2 {
		t.Errorf("%d app passwords made over two runs, want 2", len(f.madeValues()))
	}
}

// A server without app passwords is signed in to with the mailbox's password,
// as before.
func TestMailbox_NoAppPasswordsUsesTheMailboxPassword(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.mox.SetUpstream(true)
	const held = "Alice-webmail-password-1"
	f.store.held[alice] = held
	f.target.SetPassword(held)
	p, err := f.run(t, context.Background(), Hooks{})
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if p.State != StateDone || p.Copied != 5 || p.Password != PasswordKept {
		t.Fatalf("progress = %+v", p)
	}
	if len(f.madeValues()) != 0 {
		t.Error("an app password was made on a server without them")
	}
}

// With an app password, a mailbox password changed since an earlier import no
// longer stops the run: the import never signs in with it.
func TestMailbox_AppPasswordOutlivesAChangedPassword(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	if _, err := f.run(t, context.Background(), Hooks{}); err != nil {
		t.Fatal(err)
	}
	if err := f.admin.SetPassword(context.Background(), alice, "Changed-by-the-person-1"); err != nil {
		t.Fatal(err)
	}
	folders := sourceFolders()
	folders[0].Messages = append(folders[0].Messages, message(4, "d@example.org", day.Add(120*time.Hour)))
	f.source.SetFolders(folders)
	p, err := f.run(t, context.Background(), Hooks{})
	if err != nil || p.Copied != 1 || p.Password != PasswordReset {
		t.Fatalf("%+v, %v", p, err)
	}
}
