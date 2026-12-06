package auth

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/eigenpost/webmail/backend/internal/mailadmin"
	"github.com/eigenpost/webmail/backend/internal/mailadmin/moxtest"
)

// bundledFixture is the invitations fixture with example.org on a fake mox
// as the bundled server; the test resolver gives it imap.example.org.
type bundledFixture struct {
	*inviteFixture
	mox  *moxtest.Server
	moxc *mailadmin.Mox
}

func newBundledFixture(t *testing.T) *bundledFixture {
	t.Helper()
	f := &bundledFixture{inviteFixture: newInviteFixture(t), mox: moxtest.New(t)}
	client, err := mailadmin.NewMox(f.mox.URL, moxtest.Password)
	if err != nil {
		t.Fatal(err)
	}
	f.moxc = client
	if err := client.DomainAdd(context.Background(), "example.org", "postmaster", "postmaster"); err != nil {
		t.Fatal(err)
	}
	others := f.svc.connectIMAP
	f.svc.connectIMAP = func(ctx context.Context, cfg imap.SessionConfig) error {
		if strings.HasSuffix(cfg.Username, "@example.org") {
			if !f.mox.SignsIn(cfg.Username, cfg.Secret) {
				return errors.New("rejected")
			}
			return nil
		}
		return others(ctx, cfg)
	}
	WithBundled("IMAP.example.org.", false, func(domain string) BundledServer {
		if domain == "example.org" {
			return client
		}
		return nil
	})(f.svc)
	return f
}

func TestBundledInvitation_CreatesTheMailboxOnTheServer(t *testing.T) {
	f := newBundledFixture(t)
	token := f.invite(t, "carol@example.org")

	var rejected *mailadmin.ErrRejected
	if _, err := f.accept(token, "short"); !errors.As(err, &rejected) {
		t.Fatalf("short password: %v", err)
	}
	result, err := f.accept(token, "Carol-password-1")
	if err != nil {
		t.Fatalf("accept: %v", err)
	}
	if result.Session.Token == "" || !f.mox.SignsIn("carol@example.org", "Carol-password-1") {
		t.Fatalf("no mailbox or session: %+v", result)
	}
	if !f.mox.OwnPassword("carol@example.org") {
		t.Error("the new mailbox can't change its own password")
	}

	accounts, err := f.svc.ListAccounts(context.Background(), result.Session.UserID)
	if err != nil || len(accounts) != 1 || !accounts[0].NoServerSieve {
		t.Errorf("accounts = %+v, %v; want one with no server sieve", accounts, err)
	}
	// A bundled server with ManageSieve gives its accounts filters and auto-reply.
	f.svc.bundledSieve = true
	accounts, err = f.svc.ListAccounts(context.Background(), result.Session.UserID)
	if err != nil || len(accounts) != 1 || accounts[0].NoServerSieve {
		t.Errorf("with sieve: accounts = %+v, %v; want server sieve", accounts, err)
	}
	f.svc.bundledSieve = false

	// The mailbox exists now, so the address can't be invited again.
	if _, err := f.svc.CreateInvitation(context.Background(), Inviter{AdminUserID: f.adminID}, "dave@example.org", "carol@example.net"); err != nil {
		t.Fatalf("another address: %v", err)
	}
	if err := f.moxc.AliasAdd(context.Background(), "team", "example.org", mailadmin.MoxAlias{Addresses: []string{"carol@example.org"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.CreateInvitation(context.Background(), Inviter{AdminUserID: f.adminID}, "team@example.org", "carol@example.net"); !errors.Is(err, ErrAddressTaken) {
		t.Errorf("an alias's address: %v", err)
	}
}

// Without an invitations key, invitations still work on the bundled server's
// domains, and only there.
func TestBundledInvitation_NeedsNoKey(t *testing.T) {
	f := newBundledFixture(t)
	f.svc.inviteKey, f.svc.findInvite = "", nil
	if ok, err := f.svc.InvitationsAvailable(context.Background(), Inviter{AdminUserID: f.adminID}); err != nil || !ok {
		t.Fatalf("available = %v, %v", ok, err)
	}
	f.invite(t, "carol@example.org")
	if _, err := f.svc.CreateInvitation(context.Background(), Inviter{AdminUserID: f.adminID}, "carol@example.com", "carol@example.net"); !errors.Is(err, ErrDomainNotAllowed) {
		t.Errorf("a domain without a key: %v", err)
	}
}

func TestBundledPasswordChange(t *testing.T) {
	f := newBundledFixture(t)
	ctx := context.Background()
	if err := f.moxc.CreateMailbox(ctx, "bob@example.org", "Bob-password-1"); err != nil {
		t.Fatal(err)
	}
	login, err := f.svc.Login(ctx, LoginRequest{Email: "bob@example.org", Password: "Bob-password-1"})
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	userID := login.Session.UserID
	if ok, err := f.svc.PasswordChangeSupported(ctx, userID); err != nil || !ok {
		t.Fatalf("supported = %v, %v", ok, err)
	}
	change := func(current, next string) error {
		grant, err := f.svc.Verify(ctx, userID, VerifyRequest{Action: ActionChangePassword, Method: MethodPassword, Secret: current})
		if err != nil {
			return err
		}
		return f.svc.ChangePassword(ctx, userID, login.Session.Token, PasswordChange{Grant: grant, New: next})
	}
	var rejected *mailadmin.ErrRejected
	if err := change("Bob-password-1", "short"); !errors.As(err, &rejected) {
		t.Errorf("short new password: %v", err)
	}
	if err := change("Bob-password-1", "Bob-password-2"); err != nil {
		t.Fatalf("change: %v", err)
	}
	if f.mox.SignsIn("bob@example.org", "Bob-password-1") || !f.mox.SignsIn("bob@example.org", "Bob-password-2") {
		t.Error("the server's password didn't change")
	}
	// Checked by the server as the person, never with the administrator's session.
	if f.mox.Calls("SetPassword") != 1 || f.mox.Calls("account.SetPassword") != 2 {
		t.Errorf("admin SetPassword %d, account SetPassword %d", f.mox.Calls("SetPassword"), f.mox.Calls("account.SetPassword"))
	}
}

func TestLastAdministratorMailbox(t *testing.T) {
	f := newInviteFixture(t)
	ctx := context.Background()
	if err := f.svc.RequireAdministrator(ctx, f.adminID); err != nil {
		t.Fatalf("administrator refused: %v", err)
	}
	if last, err := f.svc.LastAdministratorMailbox(ctx, f.adminID, "Alice@example.com"); err != nil || !last {
		t.Errorf("own mailbox, only administrator: %v, %v", last, err)
	}
	if last, err := f.svc.LastAdministratorMailbox(ctx, f.adminID, "bob@example.com"); err != nil || last {
		t.Errorf("someone else's mailbox: %v, %v", last, err)
	}

	f.server.mu.Lock()
	f.server.mailboxes["bob@example.com"] = "bob-password"
	f.server.mu.Unlock()
	bob, err := f.svc.Login(ctx, LoginRequest{Email: "bob@example.com", Password: "bob-password"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.svc.RequireAdministrator(ctx, bob.Session.UserID); !errors.Is(err, ErrNotAdministrator) {
		t.Errorf("a non-administrator: %v", err)
	}
	if _, err := f.svc.LastAdministratorMailbox(ctx, bob.Session.UserID, "bob@example.com"); !errors.Is(err, ErrNotAdministrator) {
		t.Errorf("asked by a non-administrator: %v", err)
	}
	if _, err := f.store.PromoteAdministratorByAddress(ctx, "bob@example.com"); err != nil {
		t.Fatal(err)
	}
	if last, err := f.svc.LastAdministratorMailbox(ctx, f.adminID, "alice@example.com"); err != nil || last {
		t.Errorf("own mailbox with another administrator: %v, %v", last, err)
	}
}

// The bootstrap address becomes an administrator as it first signs in, with
// the role in that very access token; nobody else does.
func TestBootstrapAdminPromotedAtSignIn(t *testing.T) {
	svc, store := newTestService(t, func(context.Context, imap.SessionConfig) error { return nil })
	WithBootstrapAdmin(" Alice@Example.com ")(svc)
	ctx := context.Background()

	first, err := svc.Login(ctx, LoginRequest{Email: "alice@example.com", Password: "hunter2"})
	if err != nil {
		t.Fatal(err)
	}
	claims, err := svc.tokens.VerifyAccessToken(first.AccessToken, time.Now())
	if err != nil || !claims.IsAdministrator {
		t.Fatalf("first sign-in token: administrator %v, %v", claims.IsAdministrator, err)
	}
	if user, err := store.GetUserByID(ctx, first.Session.UserID); err != nil || !user.IsAdministrator {
		t.Errorf("stored user: %+v, %v", user, err)
	}

	other, err := svc.Login(ctx, LoginRequest{Email: "bob@example.com", Password: "hunter2"})
	if err != nil {
		t.Fatal(err)
	}
	if claims, err := svc.tokens.VerifyAccessToken(other.AccessToken, time.Now()); err != nil || claims.IsAdministrator {
		t.Errorf("another address: administrator %v, %v", claims.IsAdministrator, err)
	}
}
