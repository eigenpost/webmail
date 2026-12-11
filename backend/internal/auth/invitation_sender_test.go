package auth

import (
	"context"
	"errors"
	"testing"
)

// twoSenderMailer records account mail and invitation mail apart, as a mailer
// with an invitation sender of its own sends them.
type twoSenderMailer struct {
	fakeMailer
	invitations fakeMailer
	// inviteErr fails every invitation.
	inviteErr error
}

func (m *twoSenderMailer) SendInvitationMail(ctx context.Context, to string, msg SystemMessage) error {
	if m.inviteErr != nil {
		return m.inviteErr
	}
	return m.invitations.SendSystemMail(ctx, to, msg)
}

func useTwoSenders(f *inviteFixture, m *twoSenderMailer) {
	WithSystemMail(m, func(string) string { return "https://mail.example.com" })(f.svc)
}

// An invitation, new and sent again, goes out from the invitation sender;
// the inviter's "accepted" mail is account mail and stays on the system one.
func TestInvitationSender_InvitationsOnly(t *testing.T) {
	f := newInviteFixture(t)
	mailer := &twoSenderMailer{}
	useTwoSenders(f, mailer)
	ctx := context.Background()
	if _, err := f.svc.CreateInvitation(ctx, Inviter{AdminUserID: f.adminID}, "carol@example.com", "carol@example.net"); err != nil {
		t.Fatalf("CreateInvitation: %v", err)
	}
	list, err := f.svc.ListInvitations(ctx, Inviter{AdminUserID: f.adminID})
	if err != nil || len(list) != 1 {
		t.Fatalf("list: %+v, %v", list, err)
	}
	if err := f.svc.ResendInvitation(ctx, Inviter{AdminUserID: f.adminID}, list[0].ID); err != nil {
		t.Fatalf("ResendInvitation: %v", err)
	}
	invites := mailer.invitations.all()
	if len(invites) != 2 || invites[0].to != "carol@example.net" || invites[1].to != "carol@example.net" {
		t.Fatalf("invitations sent = %+v", invites)
	}
	if sent := mailer.all(); len(sent) != 0 {
		t.Fatalf("the system sender sent %+v", sent)
	}

	if _, err := f.accept(mailer.invitations.token(t), "Carol-pass-1"); err != nil {
		t.Fatalf("accept: %v", err)
	}
	if got := mailer.acceptedMail(); len(got) != 1 || got[0].to != "alice@example.com" {
		t.Errorf("accepted mail from the system sender = %+v", got)
	}
	if n := len(mailer.invitations.all()); n != 2 {
		t.Errorf("the invitation sender sent %d mails, want the 2 invitations", n)
	}
}

// A failure from the invitation sender is the invitation's failure: nothing
// goes out from the system sender instead.
func TestInvitationSender_FailureNotRetried(t *testing.T) {
	f := newInviteFixture(t)
	refused := errors.New("smtp: 535 authentication failed")
	mailer := &twoSenderMailer{inviteErr: refused}
	useTwoSenders(f, mailer)
	ctx := context.Background()
	_, err := f.svc.CreateInvitation(ctx, Inviter{AdminUserID: f.adminID}, "carol@example.com", "carol@example.net")
	if !errors.Is(err, refused) {
		t.Fatalf("CreateInvitation = %v, want the sender's failure", err)
	}
	if sent := mailer.all(); len(sent) != 0 {
		t.Fatalf("retried from the system sender: %+v", sent)
	}
}
