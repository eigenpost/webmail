package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/auth"
)

type fakeInvites struct {
	by             auth.Inviter
	address, email string
	id             string
	err            error
}

func (f *fakeInvites) CreateInvitation(_ context.Context, by auth.Inviter, address, email string) (auth.Invitation, error) {
	f.by, f.address, f.email = by, address, email
	return auth.Invitation{Address: address, RecoveryAddress: email, ExpiresAt: time.Now()}, f.err
}

func (f *fakeInvites) ListInvitations(_ context.Context, by auth.Inviter) ([]auth.Invitation, error) {
	f.by = by
	return []auth.Invitation{{ID: "i1", Address: "a@example.org", RecoveryAddress: "b@example.net", State: auth.InvitationPending}}, f.err
}

func (f *fakeInvites) ResendInvitation(_ context.Context, by auth.Inviter, id string) error {
	f.by, f.id = by, id
	return f.err
}

func (f *fakeInvites) CancelInvitation(_ context.Context, by auth.Inviter, id string) error {
	f.by, f.id = by, id
	return f.err
}

func TestInviteCommand(t *testing.T) {
	for _, tc := range []struct {
		name     string
		args     []string
		err      error
		wantCode int
		wantOut  string
		wantErr  string
	}{
		{name: "invite", args: []string{"invite", "info@example.org", "client@example.net"}, wantOut: "invitation for info@example.org sent to client@example.net"},
		{name: "list", args: []string{"invites"}, wantOut: "a@example.org -> b@example.net"},
		{name: "resend", args: []string{"invite-resend", "i1"}, wantOut: "sent again"},
		{name: "cancel", args: []string{"invite-cancel", "i1"}, wantOut: "cancelled"},
		{name: "missing arguments", args: []string{"invite", "info@example.org"}, wantCode: 2, wantErr: "usage"},
		{name: "taken", args: []string{"invite", "info@example.org", "client@example.net"}, err: auth.ErrAddressTaken, wantCode: 1, wantErr: "already exists"},
		{name: "not set up", args: []string{"invites"}, err: auth.ErrInvitationsOff, wantCode: 1, wantErr: "aren't set up"},
		{name: "unknown", args: []string{"invite-cancel", "nope"}, err: errors.Join(auth.ErrLinkInvalid), wantCode: 1, wantErr: "no such invitation"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := &fakeInvites{err: tc.err}
			var out, errOut bytes.Buffer
			if code := inviteCommand(context.Background(), fake, tc.args, &out, &errOut); code != tc.wantCode {
				t.Fatalf("exit %d, stderr %s", code, errOut.String())
			}
			if !strings.Contains(out.String(), tc.wantOut) || !strings.Contains(errOut.String(), tc.wantErr) {
				t.Fatalf("stdout %q, stderr %q", out.String(), errOut.String())
			}
			if tc.wantCode != 2 && !fake.by.Operator {
				t.Fatal("not run as the operator")
			}
		})
	}
}
