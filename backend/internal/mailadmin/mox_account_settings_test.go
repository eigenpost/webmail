package mailadmin_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/mailadmin"
	"github.com/eigenpost/webmail/backend/internal/mailadmin/moxtest"
)

func TestMoxJunkAndRejects(t *testing.T) {
	fake := moxtest.New(t)
	m := newMox(t, fake.URL, moxtest.Password)
	ctx := context.Background()
	must(t, "add domain", m.DomainAdd(ctx, "example.org", "postmaster@example.org", "postmaster"))
	must(t, "add mailbox", m.CreateMailbox(ctx, "alice@example.org", "Alice-password-1"))
	const alice = "alice@example.org"

	account, err := m.Account(ctx, alice)
	must(t, "account", err)
	if account.JunkThreshold != 0.95 || account.RejectsMailbox != "" || account.KeepRejects {
		t.Errorf("a new account = %+v, want no copies of refused mail", account)
	}

	must(t, "strict", m.SetJunkThreshold(ctx, alice, 0.8))
	must(t, "keep refused", m.SetKeepRefused(ctx, alice, true))
	must(t, "keep rejects", m.SetKeepRejects(ctx, alice, true))
	account, err = m.Account(ctx, alice)
	must(t, "account", err)
	if account.JunkThreshold != 0.8 || account.RejectsMailbox != "Rejects" || !account.KeepRejects {
		t.Errorf("after the change = %+v", account)
	}
	// Turning copies off and on again keeps what was chosen for them.
	must(t, "no copies", m.SetKeepRefused(ctx, alice, false))
	if settings, _ := fake.Settings(alice); settings.RejectsMailbox != "" || settings.KeepRejects {
		t.Errorf("copies off = %+v", settings)
	}
	must(t, "keep rejects", m.SetKeepRejects(ctx, alice, false))
	fake.SetRejectsMailbox(alice, "")
	must(t, "copies again", m.SetKeepRefused(ctx, alice, true))
	if settings, _ := fake.Settings(alice); settings.RejectsMailbox != "Rejects" || settings.KeepRejects {
		t.Errorf("copies on = %+v, want Rejects without keeping", settings)
	}
	must(t, "keep rejects", m.SetKeepRejects(ctx, alice, true))
	settings, _ := fake.Settings(alice)
	if settings.JunkFilter["TopWords"] != float64(10) || settings.JunkFilter["Onegrams"] != true {
		t.Errorf("the filter's other settings changed: %v", settings.JunkFilter)
	}

	must(t, "off", m.SetJunkThreshold(ctx, alice, 0))
	account, err = m.Account(ctx, alice)
	must(t, "account", err)
	if account.JunkThreshold != 0 {
		t.Errorf("filter still on: %+v", account)
	}
	// Turned on again, it gets the settings of a new account.
	must(t, "normal", m.SetJunkThreshold(ctx, alice, 0.95))
	settings, _ = fake.Settings(alice)
	if settings.JunkFilter["Threshold"] != 0.95 || settings.JunkFilter["MaxPower"] != 0.01 || settings.JunkFilter["RareWords"] != float64(2) {
		t.Errorf("filter turned on = %v", settings.JunkFilter)
	}

	if err := m.SetJunkThreshold(ctx, alice, 1.5); !isRejectedErr(err) {
		t.Errorf("threshold above 1: %v", err)
	}
	if err := m.SetKeepRejects(ctx, "nobody@example.org", true); !errors.Is(err, mailadmin.ErrNotFound) {
		t.Errorf("an account the server lacks: %v", err)
	}
}

func TestMoxKeepRetiredMessages(t *testing.T) {
	fake := moxtest.New(t)
	m := newMox(t, fake.URL, moxtest.Password)
	ctx := context.Background()
	must(t, "add domain", m.DomainAdd(ctx, "example.org", "postmaster@example.org", "postmaster"))
	must(t, "add mailbox", m.CreateMailbox(ctx, "alice@example.org", "Alice-password-1"))
	fake.SetKeepRetiredWebhooks("alice@example.org", time.Hour)

	must(t, "keep 30 days", m.SetKeepRetiredMessages(ctx, "alice@example.org", 30*24*time.Hour))
	account, err := m.Account(ctx, "alice@example.org")
	must(t, "account", err)
	if account.KeepRetiredMessages != 30*24*time.Hour {
		t.Errorf("kept for %v", account.KeepRetiredMessages)
	}
	if settings, _ := fake.Settings("alice@example.org"); settings.KeepRetiredWebhooks != time.Hour {
		t.Errorf("webhooks kept for %v, want unchanged", settings.KeepRetiredWebhooks)
	}
	if err := m.SetKeepRetiredMessages(ctx, "alice@example.org", -time.Hour); !isRejectedErr(err) {
		t.Errorf("negative period: %v", err)
	}
}

func TestMoxSuppressions(t *testing.T) {
	fake := moxtest.New(t)
	m := newMox(t, fake.URL, moxtest.Password)
	ctx := context.Background()
	must(t, "add domain", m.DomainAdd(ctx, "example.org", "postmaster@example.org", "postmaster"))
	must(t, "add mailbox", m.CreateMailbox(ctx, "alice@example.org", "Alice-password-1"))
	at := time.Now().UTC().Truncate(time.Second)
	fake.Suppress("alice@example.org", moxtest.Suppression{Address: "bob@example.net", Reason: "550 no such user\nmore detail", Created: at})
	fake.Suppress("alice@example.org", moxtest.Suppression{Address: "carol@example.net", Manual: true})

	got, err := m.Suppressions(ctx, "alice@example.org")
	must(t, "list", err)
	if len(got) != 2 || got[0] != (mailadmin.MoxSuppression{Address: "bob@example.net", Reason: "550 no such user", At: at}) || !got[1].Manual {
		t.Errorf("suppressions = %+v", got)
	}

	must(t, "remove", m.SuppressionRemove(ctx, "alice@example.org", "bob@example.net"))
	must(t, "remove again", m.SuppressionRemove(ctx, "alice@example.org", "bob@example.net"))
	got, err = m.Suppressions(ctx, "alice@example.org")
	must(t, "list", err)
	if len(got) != 1 || got[0].Address != "carol@example.net" {
		t.Errorf("after removal = %+v", got)
	}
	if err := m.SuppressionRemove(ctx, "nobody@example.org", "bob@example.net"); !errors.Is(err, mailadmin.ErrNotFound) {
		t.Errorf("an account the server lacks: %v", err)
	}
	if _, err := m.Suppressions(ctx, "nobody@example.org"); !errors.Is(err, mailadmin.ErrNotFound) {
		t.Errorf("list of an account the server lacks: %v", err)
	}
}
