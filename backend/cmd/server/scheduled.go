package main

import (
	"context"

	"github.com/imapio/webmail/backend/internal/auth"
	"github.com/imapio/webmail/backend/internal/imap/pool"
	"github.com/imapio/webmail/backend/internal/schedule"
	"github.com/imapio/webmail/backend/internal/secrets"
	"github.com/imapio/webmail/backend/internal/smtp"
)

// scheduleAccounts reaches an account's servers for the scheduler, which
// runs outside any request: the account is read fresh from the store each
// time, so a changed password or a removed account applies to the next send.
type scheduleAccounts struct {
	getAccount func(ctx context.Context, userID, accountID string) (auth.MailAccount, error)
	keyring    *secrets.Keyring
	dialFor    auth.DialPolicy
	pool       *pool.Pool
}

func (a scheduleAccounts) Mailbox(ctx context.Context, userID, accountID string) (schedule.Mailbox, error) {
	account, err := a.getAccount(ctx, userID, accountID)
	if err != nil {
		return nil, err
	}
	// A password the server refused isn't sent again, as for requests.
	if account.CredentialStatus == auth.CredentialStatusNeedsUpdate {
		return nil, errStoredPasswordRefused
	}
	cfg, err := imapSessionConfig(a.keyring, a.dialFor, account)
	if err != nil {
		return nil, err
	}
	lease, err := a.pool.Lease(ctx, userID, cfg)
	if err != nil {
		return nil, err
	}
	return lease, nil
}

func (a scheduleAccounts) Outgoing(ctx context.Context, userID, accountID string) (smtp.SMTPConfig, error) {
	account, err := a.getAccount(ctx, userID, accountID)
	if err != nil {
		return smtp.SMTPConfig{}, err
	}
	return smtpConfigFor(a.keyring, a.dialFor, account)
}
