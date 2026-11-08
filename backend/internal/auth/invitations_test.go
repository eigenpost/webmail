package auth

import (
	"context"
	"errors"
	"net/netip"
	"strings"
	"sync"
	"testing"

	"github.com/imapio/imapio/backend/internal/imap"
	"github.com/imapio/imapio/backend/internal/mailadmin"
)

// fakeInviteServer is a mail server holding mailboxes, for invitations.
type fakeInviteServer struct {
	fakeMailAdmin
	mu        sync.Mutex
	mailboxes map[string]string // address -> password
	reject    string            // a password the policy refuses
}

func (f *fakeInviteServer) DomainID(_ context.Context, _ mailadmin.Credential, domain string) (string, error) {
	if domain == "example.com" {
		return "b", nil
	}
	return "", nil
}

func (f *fakeInviteServer) AccountExists(_ context.Context, _ mailadmin.Credential, localPart, _ string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, ok := f.mailboxes[localPart+"@example.com"]
	return ok, nil
}

func (f *fakeInviteServer) CreateMailbox(_ context.Context, _ mailadmin.Credential, localPart, _, password string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if password == f.reject {
		return &mailadmin.ErrRejected{Reason: "too weak"}
	}
	address := localPart + "@example.com"
	if _, ok := f.mailboxes[address]; ok {
		return mailadmin.ErrAddressTaken
	}
	f.mailboxes[address] = password
	return nil
}

func (f *fakeInviteServer) signsIn(username, password string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	stored, ok := f.mailboxes[username]
	return ok && stored == password
}

type inviteFixture struct {
	svc      *service
	store    *fakeStore
	server   *fakeInviteServer
	mailer   *fakeMailer
	adminID  string
	imapDown bool
}

// newInviteFixture has alice@example.com as an Imapio administrator.
func newInviteFixture(t *testing.T) *inviteFixture {
	t.Helper()
	f := &inviteFixture{
		server: &fakeInviteServer{mailboxes: map[string]string{"alice@example.com": "hunter2"}, reject: "weak"},
		mailer: &fakeMailer{},
	}
	f.svc, f.store = newTestService(t, func(_ context.Context, cfg imap.SessionConfig) error {
		if f.imapDown {
			return &imap.ErrUnavailable{}
		}
		if !f.server.signsIn(cfg.Username, cfg.Secret) {
			return errors.New("rejected")
		}
		return nil
	})
	f.svc.resetAddressLimit, f.svc.resetClientLimit = NewLimiter(resetAddressLimit), NewLimiter(resetClientLimit)
	f.svc.linkLimit = NewLimiter(badLinkLimit)
	WithSystemMail(f.mailer, func(string) string { return "https://mail.example.com" })(f.svc)
	WithMailAdmin(func(string) MailAdmin { return f.server })(f.svc)
	WithInvitations("key", func(domain string) MailAdmin {
		if domain == "example.com" {
			return f.server
		}
		return nil
	})(f.svc)
	login, err := f.svc.Login(context.Background(), LoginRequest{Email: "alice@example.com", Password: "hunter2"})
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	f.adminID = login.Session.UserID
	f.store.mu.Lock()
	admin := f.store.users[f.adminID]
	admin.IsAdministrator = true
	f.store.users[f.adminID] = admin
	f.store.mu.Unlock()
	return f
}

func (f *inviteFixture) invite(t *testing.T, address string) string {
	t.Helper()
	if _, err := f.svc.CreateInvitation(context.Background(), Inviter{AdminUserID: f.adminID}, address, "carol@example.net"); err != nil {
		t.Fatalf("CreateInvitation: %v", err)
	}
	return f.mailer.token(t)
}

func (f *inviteFixture) accept(token, password string) (LoginResult, error) {
	return f.svc.AcceptInvitation(context.Background(), token, password, netip.Addr{})
}

func TestInvitation_AcceptCreatesTheMailboxAndSignsIn(t *testing.T) {
	f := newInviteFixture(t)
	ctx := context.Background()
	token := f.invite(t, "Carol@Example.com")
	sent := f.mailer.all()
	if len(sent) != 1 || sent[0].to != "carol@example.net" || !strings.Contains(sent[0].body, "https://mail.example.com/invite#token=") {
		t.Fatalf("mail: %+v", sent)
	}

	result, err := f.accept(token, "Carol-pass-1")
	if err != nil {
		t.Fatalf("accept: %v", err)
	}
	if !f.server.signsIn("carol@example.com", "Carol-pass-1") {
		t.Fatal("no mailbox with the chosen password")
	}
	if result.Session.Token == "" || result.AccessToken == "" {
		t.Fatalf("not signed in: %+v", result)
	}
	if address, ok, _ := f.store.GetRecoveryAddress(ctx, result.Session.UserID); !ok || address != "carol@example.net" {
		t.Fatalf("recovery address %q %v", address, ok)
	}
	list, err := f.svc.ListInvitations(ctx, Inviter{AdminUserID: f.adminID})
	if err != nil || len(list) != 1 || list[0].State != InvitationAccepted {
		t.Fatalf("list: %+v %v", list, err)
	}
	if _, err := f.accept(token, "Carol-pass-1"); !errors.Is(err, ErrLinkInvalid) {
		t.Fatalf("second accept: %v", err)
	}
}

func TestInvitation_Refused(t *testing.T) {
	f := newInviteFixture(t)
	ctx := context.Background()
	for _, tc := range []struct {
		name, address, recovery string
		admin                   bool
		want                    error
	}{
		{"not an administrator", "carol@example.com", "carol@example.net", false, ErrNotAdministrator},
		{"existing mailbox", "alice@example.com", "carol@example.net", true, ErrAddressTaken},
		{"domain the server doesn't host", "carol@example.org", "carol@example.net", true, ErrDomainNotAllowed},
		{"recovery address is the mailbox", "carol@example.com", "carol@example.com", true, ErrInvalidAddress},
		{"malformed", "carol", "carol@example.net", true, ErrInvalidAddress},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caller := f.adminID
			if !tc.admin {
				caller = "someone-else"
			}
			if _, err := f.svc.CreateInvitation(ctx, Inviter{AdminUserID: caller}, tc.address, tc.recovery); !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}
	if sent := f.mailer.all(); len(sent) != 0 {
		t.Fatalf("sent %+v", sent)
	}
}

// Anything the person can fix leaves the link working.
func TestInvitation_FailedAcceptKeepsTheLink(t *testing.T) {
	f := newInviteFixture(t)
	token := f.invite(t, "carol@example.com")

	var rejected *mailadmin.ErrRejected
	if _, err := f.accept(token, "weak"); !errors.As(err, &rejected) {
		t.Fatalf("weak password: %v", err)
	}
	// Created, then signing in found the mail server down.
	f.imapDown = true
	var unavailable *imap.ErrUnavailable
	if _, err := f.accept(token, "Carol-pass-1"); !errors.As(err, &unavailable) {
		t.Fatalf("mail server down: %v", err)
	}
	f.imapDown = false
	if _, err := f.accept(token, "Someone-else-1"); !errors.Is(err, ErrAddressTaken) {
		t.Fatalf("retry with another password: %v", err)
	}
	if _, err := f.accept(token, "Carol-pass-1"); err != nil {
		t.Fatalf("retry: %v", err)
	}
}

func TestInvitation_KeyThatCanResetIsNeverUsed(t *testing.T) {
	f := newInviteFixture(t)
	token := f.invite(t, "carol@example.com")
	f.server.power = true
	if _, err := f.accept(token, "Carol-pass-1"); !errors.Is(err, ErrMailAdminKeyTooPowerful) {
		t.Fatalf("got %v", err)
	}
	if f.server.signsIn("carol@example.com", "Carol-pass-1") {
		t.Fatal("a mailbox was created")
	}
}

func TestInvitation_ResendAndCancel(t *testing.T) {
	f := newInviteFixture(t)
	ctx := context.Background()
	old := f.invite(t, "carol@example.com")
	list, _ := f.svc.ListInvitations(ctx, Inviter{AdminUserID: f.adminID})
	if err := f.svc.ResendInvitation(ctx, Inviter{AdminUserID: f.adminID}, list[0].ID); err != nil {
		t.Fatalf("resend: %v", err)
	}
	fresh := f.mailer.token(t)
	if _, err := f.accept(old, "Carol-pass-1"); !errors.Is(err, ErrLinkInvalid) {
		t.Fatalf("old link: %v", err)
	}
	list, _ = f.svc.ListInvitations(ctx, Inviter{AdminUserID: f.adminID})
	if len(list) != 1 {
		t.Fatalf("list after resend: %+v", list)
	}
	if err := f.svc.CancelInvitation(ctx, Inviter{AdminUserID: f.adminID}, list[0].ID); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	if _, err := f.accept(fresh, "Carol-pass-1"); !errors.Is(err, ErrLinkInvalid) {
		t.Fatalf("cancelled link: %v", err)
	}
}

func TestInvitation_OnlyFromTheDomainsOwnAddress(t *testing.T) {
	f := newInviteFixture(t)
	ctx := context.Background()
	WithSignInAddresses(func(domain string) string {
		if domain == "example.com" {
			return "https://mail.example.com"
		}
		return ""
	})(f.svc)

	var wrong *ErrWrongAddress
	_, err := f.svc.CreateInvitation(ctx, Inviter{AdminUserID: f.adminID, Host: "mail.example.net"}, "carol@example.com", "carol@example.net")
	if !errors.As(err, &wrong) || wrong.SignInAt != "https://mail.example.com" {
		t.Fatalf("from elsewhere: %v", err)
	}
	if _, err := f.svc.CreateInvitation(ctx, Inviter{AdminUserID: f.adminID, Host: "mail.example.com"}, "carol@example.com", "carol@example.net"); err != nil {
		t.Fatalf("from its own address: %v", err)
	}
	// The operator isn't at any address.
	if _, err := f.svc.CreateInvitation(ctx, Inviter{Operator: true}, "dave@example.com", "dave@example.net"); err != nil {
		t.Fatalf("operator: %v", err)
	}
}

func TestInvitation_LinksUseTheDomainsAddress(t *testing.T) {
	f := newInviteFixture(t)
	WithSystemMail(f.mailer, func(domain string) string { return "https://mail." + domain })(f.svc)
	f.invite(t, "carol@example.com")
	sent := f.mailer.all()
	if !strings.Contains(sent[len(sent)-1].body, "https://mail.example.com/invite#token=") {
		t.Fatalf("mail: %s", sent[len(sent)-1].body)
	}
}
