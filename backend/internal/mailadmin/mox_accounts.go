package mailadmin

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"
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

// CreateSystemMailbox creates a system mailbox for address, as CreateMailbox
// names it, with no password at all: it refuses every sign-in and sends only
// with the send keys made for it. ErrNotSupported on a mox without system
// mailboxes, which is found only after adding the account, so it is removed
// again; otherwise as CreateMailbox.
func (m *Mox) CreateSystemMailbox(ctx context.Context, address string) error {
	if err := m.AccountAdd(ctx, address, address); err != nil {
		return err
	}
	err := m.SetSystem(ctx, address, true)
	if err == nil {
		err = m.SetKeepRefused(ctx, address, false)
	}
	if err == nil {
		if err := m.KeepHistory(ctx, address); err != nil {
			slog.Default().WarnContext(ctx, "mailadmin: keeping the new mailbox's delivery history failed", "mailbox", address, "error", err)
		}
		return nil
	}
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

// AccountOf returns the name of the account address delivers to, or
// ErrNotFound when no mailbox has it.
func (m *Mox) AccountOf(ctx context.Context, address string) (string, error) {
	localPart, domain, ok := strings.Cut(strings.ToLower(strings.TrimSpace(address)), "@")
	if !ok || localPart == "" || domain == "" {
		return "", ErrNotFound
	}
	accounts, _, err := m.DomainLocalparts(ctx, domain)
	if err != nil {
		return "", err
	}
	for lp, account := range accounts {
		if strings.EqualFold(lp, localPart) {
			return account, nil
		}
	}
	return "", ErrNotFound
}

// SetMailboxPassword replaces the password of the mailbox address delivers
// to, as its administrator. It returns ErrNotFound, *ErrRejected for a
// password the server refuses, or *ErrUnavailable.
func (m *Mox) SetMailboxPassword(ctx context.Context, address, password string) error {
	account, err := m.AccountOf(ctx, address)
	if err != nil {
		return err
	}
	acc, err := m.Account(ctx, account)
	if err != nil {
		return err
	}
	if acc.System {
		return ErrSystemMailbox
	}
	return m.SetPassword(ctx, account, password)
}

// SetSystem makes the account a system mailbox, which refuses every sign-in
// and sends only with a send key, or a normal one again. Its password is kept
// either way. ErrNotSupported on a mox without system mailboxes.
func (m *Mox) SetSystem(ctx context.Context, name string, system bool) error {
	return m.call(ctx, "AccountSystemSave", []any{name, system}, nil)
}

// SendKey is one of an account's send keys, without the key: mox keeps only
// its hash.
type SendKey struct {
	ID      int64
	Name    string
	Created time.Time
	// LastUsed is zero until the key is first used.
	LastUsed time.Time
}

// moxSendKey is a send key as mox's admin API answers it.
type moxSendKey struct {
	ID       int64
	Name     string
	Created  time.Time
	LastUsed time.Time
}

func (k moxSendKey) sendKey() SendKey {
	return SendKey{ID: k.ID, Name: k.Name, Created: k.Created, LastUsed: k.LastUsed}
}

// CreateSendKey adds a send key named keyName to the account and returns the
// key, which mox shows only this once. ErrAddressTaken when the account has a
// key with that name, *ErrRejected for a name mox refuses, ErrNotSupported
// on a mox without send keys.
func (m *Mox) CreateSendKey(ctx context.Context, name, keyName string) (string, SendKey, error) {
	var answer [2]json.RawMessage
	if err := m.call(ctx, "SendKeyCreate", []any{name, keyName}, &answer); err != nil {
		return "", SendKey{}, err
	}
	var key string
	var info moxSendKey
	if err := decodeNullable(answer[0], &key); err != nil {
		return "", SendKey{}, err
	}
	if err := decodeNullable(answer[1], &info); err != nil {
		return "", SendKey{}, err
	}
	if key == "" {
		return "", SendKey{}, &ErrUnavailable{Err: errors.New("SendKeyCreate gave no key")}
	}
	return key, info.sendKey(), nil
}

// SendKeys lists the account's send keys, oldest first. ErrNotSupported on a
// mox without send keys.
func (m *Mox) SendKeys(ctx context.Context, name string) ([]SendKey, error) {
	var answer []moxSendKey
	if err := m.call(ctx, "SendKeys", []any{name}, &answer); err != nil {
		return nil, err
	}
	out := make([]SendKey, 0, len(answer))
	for _, k := range answer {
		out = append(out, k.sendKey())
	}
	// mox lists them by name; the oldest is first here, as people made them.
	slices.SortFunc(out, func(a, b SendKey) int {
		return cmp.Or(a.Created.Compare(b.Created), cmp.Compare(a.ID, b.ID))
	})
	return out, nil
}

// RemoveSendKey removes one of the account's send keys; it stops working at
// once. ErrNotFound for a key the account doesn't have, ErrNotSupported on a
// mox without send keys.
func (m *Mox) RemoveSendKey(ctx context.Context, name string, id int64) error {
	return m.call(ctx, "SendKeyRemove", []any{name, id}, nil)
}

// AppPassword is one of an account's app passwords: one per device or mail
// app, made by the person. Its value is never shown here.
type AppPassword struct {
	ID    int64
	Name  string
	Scope string
	// Created is when it was made; LastUsed is zero until it is first used.
	Created  time.Time
	LastUsed time.Time
	// LastAddress is the client address of its last use, "" until then.
	LastAddress string
}

// moxAppPassword is an app password as mox's admin API answers it.
type moxAppPassword struct {
	ID          int64
	Name        string
	Scope       string
	Created     time.Time
	LastUsed    time.Time
	LastAddress string
}

// AppPasswords lists the account's app passwords, oldest first.
// ErrNotSupported on a mox without app passwords.
func (m *Mox) AppPasswords(ctx context.Context, name string) ([]AppPassword, error) {
	var answer []moxAppPassword
	if err := m.call(ctx, "AppPasswords", []any{name}, &answer); err != nil {
		return nil, err
	}
	out := make([]AppPassword, 0, len(answer))
	for _, p := range answer {
		out = append(out, AppPassword(p))
	}
	slices.SortFunc(out, func(a, b AppPassword) int {
		return cmp.Or(a.Created.Compare(b.Created), cmp.Compare(a.ID, b.ID))
	})
	return out, nil
}

// RemoveAppPassword removes one of the account's app passwords; it stops
// working at once. ErrNotFound for one the account doesn't have,
// ErrNotSupported on a mox without app passwords.
func (m *Mox) RemoveAppPassword(ctx context.Context, name string, id int64) error {
	return m.call(ctx, "AppPasswordRemove", []any{name, id}, nil)
}

// Factor is one of an account's second factors: an authenticator app or a
// passkey, by name, never its secret.
type Factor struct {
	ID int64
	// Type is "totp" or "passkey".
	Type string
	Name string
	// Created is when it was added; LastUsed is zero until first used.
	Created  time.Time
	LastUsed time.Time
}

// moxFactor is a factor as mox's admin API answers it.
type moxFactor struct {
	ID       int64
	Type     string
	Name     string
	Created  time.Time
	LastUsed *time.Time
}

// Factors lists the account's second factors, oldest first. ErrNotSupported on
// a mox without them.
func (m *Mox) Factors(ctx context.Context, name string) ([]Factor, error) {
	var answer []moxFactor
	if err := m.call(ctx, "Factors", []any{name}, &answer); err != nil {
		return nil, err
	}
	out := make([]Factor, 0, len(answer))
	for _, f := range answer {
		factor := Factor{ID: f.ID, Type: f.Type, Name: f.Name, Created: f.Created}
		if f.LastUsed != nil {
			factor.LastUsed = *f.LastUsed
		}
		out = append(out, factor)
	}
	slices.SortFunc(out, func(a, b Factor) int {
		return cmp.Or(a.Created.Compare(b.Created), cmp.Compare(a.ID, b.ID))
	})
	return out, nil
}

// ResetFactors removes every second factor and recovery code of the account,
// for a person who lost them; the mail server also ends every session of the
// account, removes its app passwords and tells the person. ErrNotSupported on
// a mox without second factors.
func (m *Mox) ResetFactors(ctx context.Context, name string) error {
	return m.call(ctx, "FactorsReset", []any{name}, nil)
}

// NewAppPassword is an app password just made by the administrator: its value
// is in this answer only, never again.
type NewAppPassword struct {
	ID    int64
	Value string // never logged
}

// AppPasswordAdd makes an app password for the account, named passwordName
// and limited to scope ("mail", "calendar" or "both"), for something of
// Eigenpost's own that signs in to the mailbox, such as an import.
// *ErrRejected for a name or scope mox refuses, ErrNotFound for an unknown
// account, ErrNotSupported on a mox whose administrator can't make them.
func (m *Mox) AppPasswordAdd(ctx context.Context, name, passwordName, scope string) (NewAppPassword, error) {
	var answer NewAppPassword
	if err := m.call(ctx, "AppPasswordAdd", []any{name, passwordName, scope}, &answer); err != nil {
		return NewAppPassword{}, err
	}
	if answer.ID == 0 || answer.Value == "" {
		return NewAppPassword{}, &ErrUnavailable{Err: errors.New("AppPasswordAdd: an answer without the app password")}
	}
	return answer, nil
}

// systemListing bounds the account lookups SystemMailboxes makes at once.
const systemListing = 4

// SystemMailboxes maps every address of every system mailbox to its account.
// ErrNotSupported on a mox without system mailboxes.
func (m *Mox) SystemMailboxes(ctx context.Context) (map[string]string, error) {
	names, _, err := m.Accounts(ctx)
	if err != nil {
		return nil, err
	}
	accounts := make([]MoxAccount, len(names))
	known := make([]bool, len(names))
	errs := make([]error, len(names))
	var wg sync.WaitGroup
	limit := make(chan struct{}, systemListing)
	for i, name := range names {
		wg.Go(func() {
			select {
			case limit <- struct{}{}:
			case <-ctx.Done():
				errs[i] = ctx.Err()
				return
			}
			defer func() { <-limit }()
			accounts[i], known[i], errs[i] = m.account(ctx, name)
			// An account removed meanwhile is simply not listed.
			if errors.Is(errs[i], ErrNotFound) {
				accounts[i], known[i], errs[i] = MoxAccount{}, true, nil
			}
		})
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	out := map[string]string{}
	for i, a := range accounts {
		if !known[i] {
			return nil, fmt.Errorf("%w: system mailboxes", ErrNotSupported)
		}
		if !a.System {
			continue
		}
		for _, address := range a.Addresses {
			out[strings.ToLower(address)] = a.Name
		}
	}
	return out, nil
}

// SystemMailboxOf returns the account of the system mailbox address delivers
// to. ErrNotFound when no mailbox has it or the one that does isn't a system
// mailbox, ErrNotSupported on a mox without system mailboxes.
func (m *Mox) SystemMailboxOf(ctx context.Context, address string) (string, error) {
	name, err := m.AccountOf(ctx, address)
	if err != nil {
		return "", err
	}
	a, known, err := m.account(ctx, name)
	if err != nil {
		return "", err
	}
	if !known {
		return "", fmt.Errorf("%w: system mailboxes", ErrNotSupported)
	}
	if !a.System {
		return "", ErrNotFound
	}
	return name, nil
}

// RemoveSendKeysNamed removes every send key of the account named keyName,
// so one of that name can be made again: mox refuses a second.
func (m *Mox) RemoveSendKeysNamed(ctx context.Context, name, keyName string) error {
	keys, err := m.SendKeys(ctx, name)
	if err != nil {
		return err
	}
	for _, k := range keys {
		if k.Name != keyName {
			continue
		}
		// A key gone meanwhile is what was wanted.
		if err := m.RemoveSendKey(ctx, name, k.ID); err != nil && !errors.Is(err, ErrNotFound) {
			return err
		}
	}
	return nil
}
