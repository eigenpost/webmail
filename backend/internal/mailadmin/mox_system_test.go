package mailadmin_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/mailadmin"
	"github.com/eigenpost/webmail/backend/internal/mailadmin/moxtest"
)

func TestMoxSystemMailbox(t *testing.T) {
	fake, m := moxWithDomain(t)
	ctx := context.Background()
	const address, password = "no-reply@example.org", "No-reply-password-1"
	must(t, "create", m.CreateMailbox(ctx, address, password))

	a, err := m.Account(ctx, address)
	if err != nil || a.System {
		t.Fatalf("new mailbox: system %v, %v", a.System, err)
	}
	must(t, "system on", m.SetSystem(ctx, address, true))
	if a, err := m.Account(ctx, address); err != nil || !a.System {
		t.Fatalf("after on: system %v, %v", a.System, err)
	}
	if fake.SignsIn(address, password) {
		t.Error("a system mailbox signs in with its password")
	}
	must(t, "system off", m.SetSystem(ctx, address, false))
	if !fake.SignsIn(address, password) {
		t.Error("the password doesn't work again once system is off")
	}
	if err := m.SetSystem(ctx, "nobody@example.org", true); !errors.Is(err, mailadmin.ErrNotFound) {
		t.Errorf("unknown account: %v", err)
	}
}

func TestMoxSendKeys(t *testing.T) {
	fake, m := moxWithDomain(t)
	ctx := context.Background()
	const address = "no-reply@example.org"
	must(t, "create", m.CreateMailbox(ctx, address, "No-reply-password-1"))
	must(t, "system on", m.SetSystem(ctx, address, true))

	key, first, err := m.CreateSendKey(ctx, address, "website")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if !regexp.MustCompile(`^epsk_[A-Za-z0-9_-]{43}$`).MatchString(key) {
		t.Errorf("key %q isn't epsk_ and 43 characters", key)
	}
	if first.ID == 0 || first.Name != "website" || first.Created.IsZero() || !first.LastUsed.IsZero() {
		t.Errorf("first = %+v", first)
	}
	if !fake.SendsWith(address, key) {
		t.Error("the new key doesn't send")
	}
	// Named before the first, made after it: the list is oldest first, not by name.
	_, second, err := m.CreateSendKey(ctx, address, "alerts")
	if err != nil {
		t.Fatalf("create second: %v", err)
	}
	keys, err := m.SendKeys(ctx, address)
	if err != nil || len(keys) != 2 || keys[0].ID != first.ID || keys[1].ID != second.ID {
		t.Fatalf("list = %+v, %v; want website then alerts", keys, err)
	}

	if _, _, err := m.CreateSendKey(ctx, address, "website"); !errors.Is(err, mailadmin.ErrAddressTaken) {
		t.Errorf("same name: %v", err)
	}
	var rejected *mailadmin.ErrRejected
	if _, _, err := m.CreateSendKey(ctx, address, strings.Repeat("x", 65)); !errors.As(err, &rejected) {
		t.Errorf("long name: %v", err)
	}

	must(t, "remove", m.RemoveSendKey(ctx, address, first.ID))
	if fake.SendsWith(address, key) {
		t.Error("a removed key still sends")
	}
	if err := m.RemoveSendKey(ctx, address, first.ID); !errors.Is(err, mailadmin.ErrNotFound) {
		t.Errorf("removed twice: %v", err)
	}
	if _, err := m.SendKeys(ctx, "nobody@example.org"); !errors.Is(err, mailadmin.ErrNotFound) {
		t.Errorf("unknown account: %v", err)
	}
}

// An upstream mox has no system mailboxes or send keys: the calls answer
// ErrNotSupported, and every mailbox reads as not a system one.
func TestMoxSystemOnUpstream(t *testing.T) {
	fake, m := moxWithDomain(t)
	ctx := context.Background()
	const address = "alice@example.org"
	must(t, "create", m.CreateMailbox(ctx, address, "Alice-password-1"))
	fake.SetUpstream(true)

	if err := m.SetSystem(ctx, address, true); !errors.Is(err, mailadmin.ErrNotSupported) {
		t.Errorf("SetSystem: %v", err)
	}
	if _, _, err := m.CreateSendKey(ctx, address, "website"); !errors.Is(err, mailadmin.ErrNotSupported) {
		t.Errorf("CreateSendKey: %v", err)
	}
	if _, err := m.SendKeys(ctx, address); !errors.Is(err, mailadmin.ErrNotSupported) {
		t.Errorf("SendKeys: %v", err)
	}
	if err := m.RemoveSendKey(ctx, address, 1); !errors.Is(err, mailadmin.ErrNotSupported) {
		t.Errorf("RemoveSendKey: %v", err)
	}
	if a, err := m.Account(ctx, address); err != nil || a.System {
		t.Errorf("account: system %v, %v", a.System, err)
	}
}

// A 404 that isn't mox's own unknown-function answer is a wrong address, not
// an older mox.
func TestMoxOther404IsUnavailable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)
	m := newMox(t, srv.URL+"/admin/", moxtest.Password)
	var unavailable *mailadmin.ErrUnavailable
	if err := m.SetSystem(context.Background(), "alice@example.org", true); !errors.As(err, &unavailable) || errors.Is(err, mailadmin.ErrNotSupported) {
		t.Errorf("got %v, want unavailable", err)
	}
}

func TestMoxSetMailboxPassword(t *testing.T) {
	fake, m := moxWithDomain(t)
	ctx := context.Background()
	must(t, "create", m.CreateMailbox(ctx, "alice@example.org", "Alice-password-1"))
	must(t, "extra address", m.AddressAdd(ctx, "hello@example.org", "alice@example.org"))

	must(t, "by own address", m.SetMailboxPassword(ctx, "Alice@Example.org", "Alice-password-2"))
	if !fake.SignsIn("alice@example.org", "Alice-password-2") {
		t.Error("the new password doesn't sign in")
	}
	must(t, "by extra address", m.SetMailboxPassword(ctx, "hello@example.org", "Alice-password-3"))
	if !fake.SignsIn("alice@example.org", "Alice-password-3") {
		t.Error("the password set through the extra address doesn't sign in")
	}
	var rejected *mailadmin.ErrRejected
	if err := m.SetMailboxPassword(ctx, "alice@example.org", "epsk_looks-like-a-send-key"); !errors.As(err, &rejected) {
		t.Errorf("send key as password: %v", err)
	}
	if err := m.SetMailboxPassword(ctx, "nobody@example.org", "Nobody-password-1"); !errors.Is(err, mailadmin.ErrNotFound) {
		t.Errorf("unknown mailbox: %v", err)
	}
	if err := m.SetMailboxPassword(ctx, "not-an-address", "Nobody-password-1"); !errors.Is(err, mailadmin.ErrNotFound) {
		t.Errorf("not an address: %v", err)
	}
}
