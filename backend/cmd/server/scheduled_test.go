package main

import (
	"context"
	"errors"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/config"
)

func TestScheduleAccounts(t *testing.T) {
	account := auth.MailAccount{ID: "acct-1", CredentialStatus: auth.CredentialStatusNeedsUpdate}
	var asked []string
	accounts := scheduleAccounts{getAccount: func(ctx context.Context, userID, accountID string) (auth.MailAccount, error) {
		asked = append(asked, userID+"/"+accountID)
		return account, nil
	}}

	if _, err := accounts.Mailbox(context.Background(), "alice", "acct-1"); !errors.Is(err, errStoredPasswordRefused) {
		t.Errorf("Mailbox with a refused password: %v, want it not tried again", err)
	}
	if _, err := accounts.Outgoing(context.Background(), "alice", "acct-1"); !errors.Is(err, config.ErrSMTPNotConfigured) {
		t.Errorf("Outgoing without SMTP: %v, want ErrSMTPNotConfigured", err)
	}
	if len(asked) != 2 || asked[0] != "alice/acct-1" {
		t.Errorf("accounts read %v, want the row's owner and account each time", asked)
	}
}
