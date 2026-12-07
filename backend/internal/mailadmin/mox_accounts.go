package mailadmin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
)

// The mailbox operations Eigenpost's own flows need on the bundled server:
// invitations create mailboxes, and people change their own passwords.

// MoxPasswordMinLength is the shortest password mox takes: it refuses one
// under 8 bytes once normalised, so 8 characters always pass.
const MoxPasswordMinLength = 8

// AllowOwnPassword lets the account choose its own password, which mox turns
// off for every account it creates. Its other settings stay as they are.
func (m *Mox) AllowOwnPassword(ctx context.Context, name string) error {
	return m.saveSettings(ctx, name, func(*accountSettings) {})
}

// SetLimits replaces the account's limits; its other settings stay as they
// are, and it may still choose its own password.
func (m *Mox) SetLimits(ctx context.Context, name string, limits MoxLimits) error {
	if limits.Storage < 0 || limits.Send < 0 || limits.NewRecipients < 0 {
		return &ErrRejected{Reason: "a limit can't be negative"}
	}
	return m.saveSettings(ctx, name, func(a *accountSettings) {
		a.QuotaMessageSize = limits.Storage
		a.MaxOutgoingMessagesPerDay = limits.Send
		a.MaxFirstTimeRecipientsPerDay = limits.NewRecipients
	})
}

// accountSettings are the settings mox's AccountSettingsSave replaces at once.
type accountSettings struct {
	MaxOutgoingMessagesPerDay    int32
	MaxFirstTimeRecipientsPerDay int32
	QuotaMessageSize             int64
	NoFirstTimeSenderDelay       bool
}

// saveSettings reads the account's settings, applies change and saves them
// all, since mox takes them only together. It always lets the account
// choose its own password, as every mailbox here may.
func (m *Mox) saveSettings(ctx context.Context, name string, change func(*accountSettings)) error {
	var answer [2]json.RawMessage
	if err := m.call(ctx, "Account", []any{name}, &answer); err != nil {
		return err
	}
	var a accountSettings
	if err := decodeNullable(answer[0], &a); err != nil {
		return err
	}
	change(&a)
	return m.call(ctx, "AccountSettingsSave", []any{name, a.MaxOutgoingMessagesPerDay, a.MaxFirstTimeRecipientsPerDay, a.QuotaMessageSize, !a.NoFirstTimeSenderDelay, false}, nil)
}

// MailboxExists reports whether address is taken on the server: a mailbox's
// address or an alias. ErrNotFound means the server doesn't serve its domain.
func (m *Mox) MailboxExists(ctx context.Context, address string) (bool, error) {
	localPart, domain, ok := strings.Cut(strings.ToLower(address), "@")
	if !ok {
		return false, &ErrRejected{Reason: "not an address"}
	}
	accounts, aliases, err := m.DomainLocalparts(ctx, domain)
	if err != nil {
		return false, err
	}
	for lp := range accounts {
		if strings.EqualFold(lp, localPart) {
			return true, nil
		}
	}
	for lp := range aliases {
		if strings.EqualFold(lp, localPart) {
			return true, nil
		}
	}
	return false, nil
}

// CreateMailbox creates a mailbox for address, named by the address so no two
// domains' mailboxes clash, with password, and lets it change its own password
// later, and keeps no copies of the mail mox refuses for it. A mailbox that
// can't be finished is removed again, so a retry finds
// the address free. It returns ErrAddressTaken, ErrNotFound for a domain the
// server doesn't serve, *ErrRejected for a password it refuses, or
// *ErrUnavailable. The mailbox keeps its delivery history for HistoryKept.
func (m *Mox) CreateMailbox(ctx context.Context, address, password string) error {
	if err := m.AccountAdd(ctx, address, address); err != nil {
		return err
	}
	// mox keeps copies of refused mail for every account it adds; Eigenpost's
	// mailboxes start without them, as on other servers.
	err := m.SetKeepRefused(ctx, address, false)
	if err == nil {
		err = m.SetPassword(ctx, address, password)
	}
	if err == nil {
		err = m.AllowOwnPassword(ctx, address)
	}
	if err == nil {
		// The mailbox works without its history, and the next start sets it
		// again, so a failure here is only logged.
		if err := m.KeepHistory(ctx, address); err != nil {
			slog.Default().WarnContext(ctx, "mailadmin: keeping the new mailbox's delivery history failed", "mailbox", address, "error", err)
		}
		return nil
	}
	// The mailbox was made for this call alone, so taking it away loses nothing,
	// even when the person has gone.
	if removeErr := m.AccountRemove(context.WithoutCancel(ctx), address); removeErr != nil {
		return errors.Join(err, fmt.Errorf("mailadmin: removing the unfinished mailbox: %w", removeErr))
	}
	return err
}

// ChangePassword changes the password of the mailbox username signs in to, as
// that mailbox: mox's account interface checks current first. It returns
// ErrWrongPassword, *ErrRejected or *ErrUnavailable.
func (m *Mox) ChangePassword(ctx context.Context, username, current, next string) error {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	secrets := []string{current, next, m.password}
	// A client of its own: this session is the person's, not the administrator's.
	client, err := newClient()
	if err != nil {
		return err
	}
	var token string
	refusal, err := m.post(ctx, m.turn, client, m.accountAPI+"LoginPrep", "", nil, &token)
	if err != nil {
		return err
	}
	if refusal != nil {
		return &ErrUnavailable{Err: fmt.Errorf("LoginPrep: %s: %s", refusal.Code, redact(refusal.Message, secrets))}
	}
	var csrf string
	refusal, err = m.post(ctx, m.turn, client, m.accountAPI+"Login", "", []any{token, username, current}, &csrf)
	if err != nil {
		return err
	}
	if refusal != nil {
		if refusal.Code == "user:loginFailed" {
			return ErrWrongPassword
		}
		return &ErrUnavailable{Err: fmt.Errorf("Login: %s: %s", refusal.Code, redact(refusal.Message, secrets))}
	}
	refusal, err = m.post(ctx, m.turn, client, m.accountAPI+"SetPassword", csrf, []any{next}, nil)
	if err != nil {
		return err
	}
	// The session is left to expire: mox keeps it only in memory, and logging
	// out would be one more call that can fail after the change is made.
	if refusal != nil {
		return moxRefusal("SetPassword", refusal, secrets)
	}
	return nil
}
