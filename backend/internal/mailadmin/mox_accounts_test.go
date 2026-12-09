package mailadmin_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/mailadmin"
	"github.com/eigenpost/webmail/backend/internal/mailadmin/moxtest"
)

func moxWithDomain(t *testing.T) (*moxtest.Server, *mailadmin.Mox) {
	t.Helper()
	fake := moxtest.New(t)
	m := newMox(t, fake.URL, moxtest.Password)
	must(t, "add domain", m.DomainAdd(context.Background(), "example.org", "postmaster", "postmaster"))
	return fake, m
}

func TestMoxCreateMailbox(t *testing.T) {
	fake, m := moxWithDomain(t)
	ctx := context.Background()
	const address, password = "alice@example.org", "Alice-password-1"

	if taken, err := m.MailboxExists(ctx, address); err != nil || taken {
		t.Fatalf("before: taken %v, %v", taken, err)
	}
	must(t, "create", m.CreateMailbox(ctx, address, password))
	if !fake.SignsIn(address, password) {
		t.Error("the new mailbox doesn't sign in")
	}
	if !fake.OwnPassword(address) {
		t.Error("the new mailbox can't change its own password")
	}
	if taken, err := m.MailboxExists(ctx, "Alice@Example.org"); err != nil || !taken {
		t.Errorf("after: taken %v, %v", taken, err)
	}
	if err := m.CreateMailbox(ctx, address, password); !errors.Is(err, mailadmin.ErrAddressTaken) {
		t.Errorf("again: %v", err)
	}
	if err := m.CreateMailbox(ctx, "bob@example.com", password); !errors.Is(err, mailadmin.ErrNotFound) {
		t.Errorf("unknown domain: %v", err)
	}
	if _, err := m.MailboxExists(ctx, "bob@example.com"); !errors.Is(err, mailadmin.ErrNotFound) {
		t.Errorf("exists in an unknown domain: %v", err)
	}
	must(t, "alias", m.AliasAdd(ctx, "team", "example.org", mailadmin.MoxAlias{Addresses: []string{address}}))
	if taken, err := m.MailboxExists(ctx, "team@example.org"); err != nil || !taken {
		t.Errorf("alias: taken %v, %v", taken, err)
	}
}

// mox keeps copies of refused mail for every account it adds; the mailboxes
// Eigenpost adds start without them, the domain's own included, and an existing
// account given a domain keeps its choice.
func TestMoxNewMailboxesKeepNoRefusedCopies(t *testing.T) {
	fake, m := moxWithDomain(t)
	ctx := context.Background()
	must(t, "create", m.CreateMailbox(ctx, "alice@example.org", "Alice-password-1"))
	for _, name := range []string{"postmaster", "alice@example.org"} {
		if settings, _ := fake.Settings(name); settings.RejectsMailbox != "" || settings.KeepRejects {
			t.Errorf("%s = %+v, want no Rejects mailbox", name, settings)
		}
	}
	must(t, "copies", m.SetKeepRefused(ctx, "alice@example.org", true))
	must(t, "another domain", m.DomainAdd(ctx, "example.net", "alice@example.org", ""))
	if settings, _ := fake.Settings("alice@example.org"); settings.RejectsMailbox != "Rejects" {
		t.Errorf("an existing account given a domain = %+v, want its copies kept", settings)
	}

	// The domain is made even when its mailbox's setting can't be saved.
	fake.RefuseNext("AccountRejectsSave", "saving rejects: no")
	must(t, "a third domain", m.DomainAdd(ctx, "example.com", "postmaster@example.com", "postmaster"))
	if _, err := m.Domain(ctx, "example.com"); err != nil {
		t.Errorf("domain: %v", err)
	}
	// A mailbox whose setting can't be saved is undone, so a retry works.
	fake.RefuseNext("AccountRejectsSave", "saving rejects: no")
	if err := m.CreateMailbox(ctx, "bob@example.org", "Bob-password-1"); err == nil {
		t.Fatal("create with the setting refused: no error")
	}
	if taken, err := m.MailboxExists(ctx, "bob@example.org"); err != nil || taken {
		t.Errorf("after a refused setting: taken %v, %v", taken, err)
	}
}

// A password the server refuses leaves no mailbox behind, so trying again
// with a better one works.
func TestMoxCreateMailboxUndoes(t *testing.T) {
	_, m := moxWithDomain(t)
	ctx := context.Background()
	var rejected *mailadmin.ErrRejected
	if err := m.CreateMailbox(ctx, "bob@example.org", "short"); !errors.As(err, &rejected) {
		t.Fatalf("short password: %v", err)
	}
	if taken, err := m.MailboxExists(ctx, "bob@example.org"); err != nil || taken {
		t.Errorf("after a refused password: taken %v, %v", taken, err)
	}
	must(t, "again", m.CreateMailbox(ctx, "bob@example.org", "Bob-password-1"))
}

func TestMoxChangePassword(t *testing.T) {
	fake, m := moxWithDomain(t)
	ctx := context.Background()
	const address, first, second = "alice@example.org", "Alice-password-1", "Alice-password-2"
	must(t, "create", m.CreateMailbox(ctx, address, first))

	if err := m.ChangePassword(ctx, address, "not-the-password", second); !errors.Is(err, mailadmin.ErrWrongPassword) {
		t.Errorf("wrong current password: %v", err)
	}
	var rejected *mailadmin.ErrRejected
	if err := m.ChangePassword(ctx, address, first, "short"); !errors.As(err, &rejected) || rejected.Reason == "" {
		t.Errorf("short new password: %v", err)
	}
	if !fake.SignsIn(address, first) {
		t.Fatal("a refused change changed the password")
	}
	must(t, "change", m.ChangePassword(ctx, "Alice@example.org", first, second))
	if fake.SignsIn(address, first) || !fake.SignsIn(address, second) {
		t.Error("the change didn't replace the password")
	}
	if fake.Logins() != 1 {
		t.Errorf("the administrator logged in %d times, want once: a person's change is their own session", fake.Logins())
	}

	// A mailbox made elsewhere, which mox doesn't let choose its own password.
	must(t, "add", m.AccountAdd(ctx, "bob", "bob@example.org"))
	must(t, "password", m.SetPassword(ctx, "bob", "Bob-password-1"))
	if err := m.ChangePassword(ctx, "bob@example.org", "Bob-password-1", "Bob-password-2"); !errors.As(err, &rejected) {
		t.Errorf("own password not allowed: %v", err)
	}

	fake.SetDown(true)
	var unavailable *mailadmin.ErrUnavailable
	if err := m.ChangePassword(ctx, address, second, first); !errors.As(err, &unavailable) {
		t.Errorf("server down: %v", err)
	}
}

// Whatever the account interface says back, neither password reaches the error.
func TestMoxChangePasswordKeepsPasswordsOutOfErrors(t *testing.T) {
	const current, next = "Current-secret-password-5", "Next-secret-password-6"
	for _, failing := range []string{"Login", "SetPassword"} {
		for _, code := range []string{"user:error", "server:error", "sherpa:badParams"} {
			t.Run(failing+" "+code, func(t *testing.T) {
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					function := strings.TrimPrefix(r.URL.Path, "/account/api/")
					data, err := io.ReadAll(r.Body)
					if err != nil {
						t.Error(err)
					}
					var out string
					switch {
					case function == failing:
						echo, err := json.Marshal(fmt.Sprintf("refused %s", data))
						if err != nil {
							t.Fatal(err)
						}
						out = fmt.Sprintf(`{"error":{"code":%q,"message":%s}}`, code, echo)
					case function == "LoginPrep":
						http.SetCookie(w, &http.Cookie{Name: "webaccountlogin", Value: "t", Path: "/account/"})
						out = `{"result":"t"}`
					default:
						out = `{"result":"csrf"}`
					}
					if _, err := io.WriteString(w, out); err != nil {
						t.Error(err)
					}
				}))
				t.Cleanup(srv.Close)
				err := newMox(t, srv.URL+"/admin/", moxtest.Password).ChangePassword(context.Background(), "alice@example.org", current, next)
				if err == nil {
					t.Fatal("no error")
				}
				if msg := fmt.Sprintf("%v %+v %#v", err, err, err); strings.Contains(msg, current) || strings.Contains(msg, next) {
					t.Errorf("the error shows a password: %s", msg)
				}
			})
		}
	}
}

// The administrator makes an app password with its value answered once; a
// name taken, a scope mox doesn't know and an unknown account are refused,
// and an upstream mox doesn't know the call.
func TestMoxAppPasswordAdd(t *testing.T) {
	fake, m := moxWithDomain(t)
	ctx := context.Background()
	const address = "alice@example.org"
	must(t, "create", m.CreateMailbox(ctx, address, "Alice-password-1"))

	made, err := m.AppPasswordAdd(ctx, address, "Eigenpost import", "mail")
	if err != nil {
		t.Fatalf("add: %v", err)
	}
	if made.ID == 0 || !strings.HasPrefix(made.Value, "epap_") {
		t.Fatalf("add: id %d, value with the prefix %v", made.ID, strings.HasPrefix(made.Value, "epap_"))
	}
	list, err := m.AppPasswords(ctx, address)
	if err != nil || len(list) != 1 || list[0].ID != made.ID || list[0].Name != "Eigenpost import" || list[0].Scope != "mail" {
		t.Fatalf("list after the add: %+v, %v", list, err)
	}
	if _, err := m.AppPasswordAdd(ctx, address, "Eigenpost import", "mail"); err == nil {
		t.Error("a name taken was accepted")
	}
	var rejected *mailadmin.ErrRejected
	if _, err := m.AppPasswordAdd(ctx, address, "Other", "everything"); !errors.As(err, &rejected) {
		t.Errorf("an unknown scope: %v", err)
	}
	if _, err := m.AppPasswordAdd(ctx, "nobody@example.org", "Other", "mail"); !errors.Is(err, mailadmin.ErrNotFound) {
		t.Errorf("an unknown account: %v", err)
	}
	must(t, "remove", m.RemoveAppPassword(ctx, address, made.ID))

	fake.SetUpstream(true)
	if _, err := m.AppPasswordAdd(ctx, address, "Eigenpost import", "mail"); !errors.Is(err, mailadmin.ErrNotSupported) {
		t.Errorf("on an upstream mox: %v", err)
	}
}
