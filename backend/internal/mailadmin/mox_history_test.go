package mailadmin_test

import (
	"context"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/mailadmin"
	"github.com/eigenpost/webmail/backend/internal/mailadmin/moxtest"
)

func TestMoxKeepHistory(t *testing.T) {
	fake := moxtest.New(t)
	m := newMox(t, fake.URL, moxtest.Password)
	ctx := context.Background()
	kept := func(name string) time.Duration {
		t.Helper()
		settings, ok := fake.Settings(name)
		if !ok {
			t.Fatalf("no account %s", name)
		}
		return settings.KeepRetiredMessages
	}
	// The domain's postmaster comes with the domain and keeps nothing.
	must(t, "add domain", m.DomainAdd(ctx, "example.org", "postmaster@example.org", "postmaster"))
	must(t, "add alice", m.CreateMailbox(ctx, "alice@example.org", "Alice-password-1"))
	if got := kept("alice@example.org"); got != mailadmin.HistoryKept {
		t.Errorf("a new mailbox keeps its history %v, want %v", got, mailadmin.HistoryKept)
	}
	must(t, "add bob", m.CreateMailbox(ctx, "bob@example.org", "Bob-password-1"))
	must(t, "bob's own period", m.SetKeepRetiredMessages(ctx, "bob@example.org", 7*24*time.Hour))
	must(t, "add carol", m.CreateMailbox(ctx, "carol@example.org", "Carol-password-1"))
	must(t, "carol keeps none", m.SetKeepRetiredMessages(ctx, "carol@example.org", 0))
	if got := kept("postmaster@example.org"); got != 0 {
		t.Fatalf("postmaster keeps %v before", got)
	}

	must(t, "everywhere", m.KeepHistoryEverywhere(ctx))
	for name, want := range map[string]time.Duration{
		"postmaster@example.org": mailadmin.HistoryKept, "alice@example.org": mailadmin.HistoryKept,
		"bob@example.org": 7 * 24 * time.Hour, "carol@example.org": mailadmin.HistoryKept,
	} {
		if got := kept(name); got != want {
			t.Errorf("%s keeps its history %v, want %v", name, got, want)
		}
	}

	fake.SetDown(true)
	if err := m.KeepHistoryEverywhere(ctx); err == nil {
		t.Error("a server that doesn't answer gave no error")
	}
}
