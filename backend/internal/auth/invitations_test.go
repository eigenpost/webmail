package auth

import (
	"context"
	"errors"
	"net/netip"
	"strings"
	"sync"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/eigenpost/webmail/backend/internal/mailadmin"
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

// newInviteFixture has alice@example.com as an Eigenpost administrator.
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

func TestInvitation_FromAnyAddress(t *testing.T) {
	f := newInviteFixture(t)
	ctx := context.Background()
	WithSignInAddresses(func(domain string) string {
		if domain == "example.com" {
			return "https://mail.example.com"
		}
		return ""
	})(f.svc)

	// A domain with its own address is invited for like any other: the
	// administrator's address doesn't matter.
	if _, err := f.svc.CreateInvitation(ctx, Inviter{AdminUserID: f.adminID}, "carol@example.com", "carol@example.net"); err != nil {
		t.Fatalf("administrator: %v", err)
	}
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

// acceptedMail returns the "Invitation accepted" mails sent.
func (m *fakeMailer) acceptedMail() []sentMail {
	var out []sentMail
	for _, s := range m.all() {
		if s.subject == "Invitation accepted" {
			out = append(out, s)
		}
	}
	return out
}

func (f *inviteFixture) setAdmin(t *testing.T, update func(*User)) {
	t.Helper()
	f.store.mu.Lock()
	defer f.store.mu.Unlock()
	u := f.store.users[f.adminID]
	update(&u)
	f.store.users[f.adminID] = u
}

func TestInvitation_AcceptanceTellsTheInviter(t *testing.T) {
	f := newInviteFixture(t)
	token := f.invite(t, "carol@example.com")
	if _, err := f.accept(token, "Carol-pass-1"); err != nil {
		t.Fatalf("accept: %v", err)
	}
	sent := f.mailer.acceptedMail()
	if len(sent) != 1 {
		t.Fatalf("acceptance mails: %+v", f.mailer.all())
	}
	// To the address the administrator signs in with, not the new mailbox's
	// recovery address.
	if sent[0].to != "alice@example.com" {
		t.Errorf("to %q, want the inviter's sign-in address", sent[0].to)
	}
	if !strings.Contains(sent[0].body, "carol@example.com accepted your invitation and is ready to use.") {
		t.Errorf("body doesn't name the mailbox: %q", sent[0].body)
	}
	if strings.Contains(sent[0].body, "http") {
		t.Errorf("body has a link: %q", sent[0].body)
	}
}

// The acceptance mail only informs: it has no button to press.
func TestInvitation_AcceptedMessage(t *testing.T) {
	msg := invitationAcceptedMessage("en", "carol@example.com")
	if msg.Subject != "Invitation accepted" || msg.Lead != "carol@example.com accepted your invitation and is ready to use." {
		t.Fatalf("message: %+v", msg)
	}
	if msg.Button != "" || msg.URL != "" {
		t.Fatalf("message has a button: %+v", msg)
	}
}

func TestInvitation_AcceptanceNotMailed(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, f *inviteFixture) string // returns the token
	}{
		{name: "invited by the operator's command", setup: func(t *testing.T, f *inviteFixture) string {
			if _, err := f.svc.CreateInvitation(context.Background(), Inviter{Operator: true}, "carol@example.com", "carol@example.net"); err != nil {
				t.Fatalf("CreateInvitation: %v", err)
			}
			return f.mailer.token(t)
		}},
		{name: "inviter is no longer an administrator", setup: func(t *testing.T, f *inviteFixture) string {
			token := f.invite(t, "carol@example.com")
			f.setAdmin(t, func(u *User) { u.IsAdministrator = false })
			return token
		}},
		{name: "inviter has no sign-in address", setup: func(t *testing.T, f *inviteFixture) string {
			token := f.invite(t, "carol@example.com")
			f.setAdmin(t, func(u *User) { u.SignInAddress = nil })
			return token
		}},
		{name: "inviter is gone", setup: func(t *testing.T, f *inviteFixture) string {
			token := f.invite(t, "carol@example.com")
			f.store.mu.Lock()
			delete(f.store.users, f.adminID)
			f.store.mu.Unlock()
			return token
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newInviteFixture(t)
			token := tc.setup(t, f)
			if _, err := f.accept(token, "Carol-pass-1"); err != nil {
				t.Fatalf("accept: %v", err)
			}
			if sent := f.mailer.acceptedMail(); len(sent) != 0 {
				t.Fatalf("sent %+v", sent)
			}
		})
	}
}

// acceptFailMailer fails only the acceptance mail.
type acceptFailMailer struct {
	fakeMailer
	tried int
}

func (m *acceptFailMailer) SendSystemMail(ctx context.Context, to string, msg SystemMessage) error {
	if msg.Subject == "Invitation accepted" {
		m.mu.Lock()
		m.tried++
		m.mu.Unlock()
		return errors.New("smtp: 451 try again later")
	}
	return m.fakeMailer.SendSystemMail(ctx, to, msg)
}

func TestInvitation_AcceptanceStandsWhenTheMailFails(t *testing.T) {
	f := newInviteFixture(t)
	mailer := &acceptFailMailer{}
	WithSystemMail(mailer, func(string) string { return "https://mail.example.com" })(f.svc)
	if _, err := f.svc.CreateInvitation(context.Background(), Inviter{AdminUserID: f.adminID}, "carol@example.com", "carol@example.net"); err != nil {
		t.Fatalf("CreateInvitation: %v", err)
	}
	token := mailer.token(t)

	result, err := f.accept(token, "Carol-pass-1")
	if err != nil {
		t.Fatalf("accept: %v", err)
	}
	if result.Session.Token == "" || !f.server.signsIn("carol@example.com", "Carol-pass-1") {
		t.Fatalf("not accepted: %+v", result)
	}
	mailer.mu.Lock()
	tried := mailer.tried
	mailer.mu.Unlock()
	if tried != 1 {
		t.Fatalf("acceptance mail tried %d times, want 1", tried)
	}
	list, err := f.svc.ListInvitations(context.Background(), Inviter{AdminUserID: f.adminID})
	if err != nil || len(list) != 1 || list[0].State != InvitationAccepted {
		t.Fatalf("list: %+v %v", list, err)
	}
	if _, err := f.accept(token, "Carol-pass-1"); !errors.Is(err, ErrLinkInvalid) {
		t.Fatalf("second accept: %v", err)
	}
}
