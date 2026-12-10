// Package settings keeps what administrators set in the admin app over the
// operator file: who may sign in and add mailboxes, assistants, the mail
// servers, the webmail address, the sender of Eigenpost's own mail and the admin
// app's addresses. Each change is put in force at once, through the operator
// configuration every part of the server already reads.
package settings

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"sync"
	"time"

	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/secrets"
)

// Keys lists every setting, in the order the admin app shows them.
var Keys = []string{
	config.KeySignIn, config.KeyAddAccount, config.KeyAssistants, config.KeyMailServers,
	config.KeyExternalAccounts, config.KeyAccess, config.KeyWebmail, config.KeySystemMail, config.KeyAdminHosts,
}

// SealedColumn is where the system mailbox's password is kept, sealed with
// the keyset and bound to its setting's row.
var SealedColumn = secrets.Column{Table: "operator_settings", Name: "sealed", IDColumn: "key"}

// InvitationsSealedColumn is where the invitation sender's password is kept,
// sealed the same way, in the system mail setting's row.
var InvitationsSealedColumn = secrets.Column{Table: "operator_settings", Name: "invitations_sealed", IDColumn: "key"}

// SystemMailSecretEnv names the system mailbox's password when the operator
// file sets the mailbox.
const SystemMailSecretEnv = "EIGENPOST_SYSTEM_MAIL_SECRET"

// InvitationMailSecretEnv names the invitation sender's password when the
// operator file sets it.
const InvitationMailSecretEnv = "EIGENPOST_INVITATION_MAIL_SECRET"

var (
	// ErrUnknownKey is a setting the admin app doesn't have.
	ErrUnknownKey = errors.New("settings: no such setting")
	// ErrNoDatabase means there is nowhere to keep a change.
	ErrNoDatabase = errors.New("settings: no database to keep the setting in")
)

// Where a setting's value comes from, as the API names it.
const (
	SourceDashboard = "dashboard"
	SourceFile      = "file"
	SourceDefault   = "default"
)

// Entry is one setting as the API shows it.
type Entry struct {
	Value  any    `json:"value"`
	Source string `json:"source"`
	// FileSet says the operator file sets this key, so the admin app can tell
	// what Reset goes back to: the file's value, or the default.
	FileSet bool `json:"fileSet"`
}

// Row is one setting as the database keeps it.
type Row struct {
	Key   string
	Value json.RawMessage
	// Sealed is the system mailbox's password, nil for none.
	Sealed []byte
	// InvitationsSealed is the invitation sender's password, nil for none.
	InvitationsSealed []byte
	UpdatedAt         time.Time
	UpdatedBy         string
}

// Rows keeps the settings. *PostgresRows is the one the server uses.
type Rows interface {
	ListSettings(ctx context.Context) ([]Row, error)
	PutSetting(ctx context.Context, row Row) error
	// DeleteSetting reports whether there was a row.
	DeleteSetting(ctx context.Context, key string) (bool, error)
}

// Sealer seals and opens the stored password. *secrets.Keyring is one.
type Sealer interface {
	Seal(plaintext, ad []byte) ([]byte, error)
	Open(ciphertext, ad []byte) ([]byte, error)
}

// Store serves each setting, the admin app's over the file's, and puts them
// in force through the file's configuration.
type Store struct {
	file *config.Config
	keys Sealer
	// env reads the environment; replaced in tests.
	env func(string) string

	mu     sync.Mutex
	rows   Rows
	stored map[string]Row
	values map[string]any
}

// NewStore serves the file's settings until Open reads the admin app's.
func NewStore(file *config.Config, keys Sealer) *Store {
	return &Store{file: file, keys: keys, env: os.Getenv, stored: map[string]Row{}, values: map[string]any{}}
}

// Open reads the admin app's settings from rows, where later changes go, and
// puts them in force.
func (s *Store) Open(ctx context.Context, rows Rows) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rows = rows
	return s.reload(ctx)
}

// Reload reads the settings again, as after a change elsewhere.
func (s *Store) Reload(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reload(ctx)
}

// reload reads every row and puts them in force at once. A row that no
// longer passes its checks is logged and the file's value serves. Called
// with mu held.
func (s *Store) reload(ctx context.Context) error {
	if s.rows == nil {
		return nil
	}
	list, err := s.rows.ListSettings(ctx)
	if err != nil {
		return fmt.Errorf("settings: read: %w", err)
	}
	stored, values := map[string]Row{}, map[string]any{}
	var o config.Overrides
	for _, row := range list {
		p, err := s.parse(row.Key, row.Value, true)
		if err != nil {
			slog.Default().WarnContext(ctx, "settings: a stored setting no longer passes its checks; the file's serves", "key", row.Key, "error", err)
			continue
		}
		p.apply(&o)
		stored[row.Key], values[row.Key] = row, p.value
	}
	if err := s.file.Apply(o); err != nil {
		// Together they no longer fit the file (it changed since): the file
		// alone serves until an administrator fixes them.
		slog.Default().ErrorContext(ctx, "settings: the stored settings don't fit the operator file; the file's serve", "error", err)
		if err := s.file.Apply(config.Overrides{}); err != nil {
			return fmt.Errorf("settings: %w", err)
		}
		s.stored, s.values = map[string]Row{}, map[string]any{}
		return nil
	}
	s.stored, s.values = stored, values
	return nil
}

// All is every setting as the API shows it.
func (s *Store) All() map[string]Entry {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]Entry, len(Keys))
	for _, key := range Keys {
		out[key] = s.entry(key)
	}
	return out
}

// Get is one setting as the API shows it.
func (s *Store) Get(key string) (Entry, error) {
	if !known(key) {
		return Entry{}, ErrUnknownKey
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.entry(key), nil
}

func known(key string) bool {
	for _, k := range Keys {
		if k == key {
			return true
		}
	}
	return false
}

// entry is key's value and where it comes from. Called with mu held.
func (s *Store) entry(key string) Entry {
	source := SourceDefault
	if s.file.FileSets(key) {
		source = SourceFile
	}
	value, dashboard := s.values[key]
	if dashboard {
		source = SourceDashboard
	}
	switch key {
	case config.KeySignIn:
		if !dashboard {
			value = listsOf(s.file.FileSignIn())
		}
	case config.KeyAddAccount:
		if !dashboard {
			value = listsOf(s.file.FileAddAccount())
		}
	case config.KeyAssistants:
		if !dashboard {
			value = Assistants{Enabled: s.file.FileAssistants().Enabled}
		}
	case config.KeyMailServers:
		if !dashboard {
			value = mailServersOf(s.file.FileMailServers())
		}
	case config.KeyWebmail:
		if !dashboard {
			value = Webmail{URL: s.file.FileWebmail()}
		}
	case config.KeySystemMail:
		if dashboard {
			v := value.(SystemMail)
			// Without a username the mail goes out without signing in, so
			// the environment's password isn't used.
			v.PasswordSet = s.stored[key].Sealed != nil || (v.Username != "" && s.env(SystemMailSecretEnv) != "")
			// The same for the invitation sender; one that is off has none.
			inv := &v.Invitations
			inv.PasswordSet = inv.Address != "" &&
				(s.stored[key].InvitationsSealed != nil || (inv.Username != "" && s.env(InvitationMailSecretEnv) != ""))
			v.Name = DisplayName(v.Address)
			value = v
		} else if m, ok := s.file.FileSystemMail(); ok {
			v := systemMailOf(m)
			v.PasswordSet = s.env(SystemMailSecretEnv) != ""
			v.Invitations.PasswordSet = v.Invitations.Address != "" && s.env(InvitationMailSecretEnv) != ""
			v.Name = DisplayName(v.Address)
			value = v
		} else {
			// None: the shape with nothing in it, so the value always reads
			// the same way.
			value = SystemMail{SMTP: Endpoint{TLS: string(config.TLS)}}
		}
	case config.KeyAdminHosts:
		if !dashboard {
			value = AdminHosts{Hosts: orEmpty(s.file.FileAdminHosts())}
		}
	case config.KeyExternalAccounts:
		// Every service, each as in force: the admin app's over the
		// file's over the default.
		value = externalAccountsOf(s.file)
	case config.KeyAccess:
		// Every rule in force, built-in ones filled in; without stored rules,
		// those read from the lists and the services' rules, whose newest
		// source they share.
		value = accessOf(s.file.AccessRules(), s.file.AccessDomains(), s.file.AccessBlocklist())
		if !dashboard {
			older := []string{config.KeySignIn, config.KeyAddAccount, config.KeyExternalAccounts}
			source = SourceDefault
			for _, k := range older {
				_, set := s.values[k]
				switch {
				case set:
					source = SourceDashboard
				case s.file.FileSets(k) && source == SourceDefault:
					source = SourceFile
				}
			}
		}
		return Entry{Value: value, Source: source, FileSet: s.accessFileSet()}
	}
	return Entry{Value: value, Source: source, FileSet: s.file.FileSets(key)}
}

// accessFileSet reports whether the operator file sets one of the values the
// rules are read from without stored ones: what DELETE goes back to.
func (s *Store) accessFileSet() bool {
	for _, k := range []string{config.KeySignIn, config.KeyAddAccount, config.KeyExternalAccounts} {
		if s.file.FileSets(k) {
			return true
		}
	}
	return false
}

// ParseAccess reads body as PUT access takes it, without keeping it: the
// rules in the order the API shows them, the blocklist and the domains'
// lists. A value that doesn't fit is a *config.SettingError naming the rule
// or entry.
func (s *Store) ParseAccess(body []byte) (rules, blocklist config.AccessRules, domains []config.AccessDomain, err error) {
	v, err := parseAccess(s.file, body, false)
	return v.rules, v.blocklist, v.domains, err
}

// Check checks body as key's new value, as Put does, without keeping it: a
// value that doesn't fit is a *config.SettingError naming the field.
func (s *Store) Check(key string, body []byte) error {
	if !known(key) {
		return ErrUnknownKey
	}
	p, err := s.parse(key, body, false)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.rows == nil {
		return ErrNoDatabase
	}
	return s.fits(key, p)
}

// fits reports whether p, as key's new value, fits the other stored
// settings and the file. Called with mu held.
func (s *Store) fits(key string, p parsed) error {
	var o config.Overrides
	for k, row := range s.stored {
		if k == key {
			continue
		}
		other, err := s.parse(k, row.Value, true)
		if err != nil {
			continue
		}
		other.apply(&o)
	}
	p.apply(&o)
	return s.file.Check(o)
}

// Put checks body as key's new value and, when it fits, keeps it and puts it
// in force at once. A value that doesn't fit is a *config.SettingError
// naming the field. For systemMail, a password in body replaces the stored
// one; none keeps it.
func (s *Store) Put(ctx context.Context, key string, body []byte, adminID string) (Entry, error) {
	if !known(key) {
		return Entry{}, ErrUnknownKey
	}
	p, err := s.parse(key, body, false)
	if err != nil {
		return Entry{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.rows == nil {
		return Entry{}, ErrNoDatabase
	}
	if key == config.KeyExternalAccounts {
		// The services sent replace those; the others the admin app set
		// stay as they were.
		if kept, ok := s.values[key].(externalAccounts); ok {
			p = mergeExternalAccounts(kept, p.value.(externalAccounts))
		}
	}
	value, err := json.Marshal(p.value)
	if err != nil {
		return Entry{}, fmt.Errorf("settings: encode: %w", err)
	}
	row := Row{Key: key, Value: value, UpdatedBy: adminID}
	if key == config.KeySystemMail {
		var sent struct {
			Password    *string `json:"password"`
			Invitations struct {
				Password *string `json:"password"`
			} `json:"invitations"`
		}
		if err := json.Unmarshal(body, &sent); err != nil {
			return Entry{}, &config.SettingError{Key: key, Reason: "not a valid value"}
		}
		if row.Sealed, err = s.sealSent(s.stored[key].Sealed, sent.Password, SealedColumn.AD(key)); err != nil {
			return Entry{}, err
		}
		// An invitation sender turned off keeps no password.
		if p.value.(SystemMail).Invitations.Address != "" {
			if row.InvitationsSealed, err = s.sealSent(s.stored[key].InvitationsSealed, sent.Invitations.Password, InvitationsSealedColumn.AD(key)); err != nil {
				return Entry{}, err
			}
		}
	}
	// The new value must fit the others and the file before it's kept.
	if err := s.fits(key, p); err != nil {
		return Entry{}, err
	}
	if err := s.rows.PutSetting(ctx, row); err != nil {
		return Entry{}, fmt.Errorf("settings: save: %w", err)
	}
	if err := s.reload(ctx); err != nil {
		return Entry{}, err
	}
	return s.entry(key), nil
}

// sealSent is the password to keep: kept when none was sent, removed for ""
// and sealed with ad otherwise.
func (s *Store) sealSent(kept []byte, sent *string, ad []byte) ([]byte, error) {
	switch {
	case sent == nil:
		return kept, nil
	case *sent == "":
		return nil, nil
	}
	sealed, err := s.keys.Seal([]byte(*sent), ad)
	if err != nil {
		return nil, fmt.Errorf("settings: seal the password: %w", err)
	}
	return sealed, nil
}

// Delete removes the admin app's value, so the file's or the default serves
// again. Removing one that isn't set changes nothing.
func (s *Store) Delete(ctx context.Context, key string) (Entry, error) {
	if !known(key) {
		return Entry{}, ErrUnknownKey
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.rows == nil {
		return s.entry(key), nil
	}
	// Without it the rest must still fit the file, as system mail without
	// the webmail address it needs doesn't.
	var o config.Overrides
	for k, row := range s.stored {
		if k == key {
			continue
		}
		if other, err := s.parse(k, row.Value, true); err == nil {
			other.apply(&o)
		}
	}
	if err := s.file.Check(o); err != nil {
		return Entry{}, err
	}
	if _, err := s.rows.DeleteSetting(ctx, key); err != nil {
		return Entry{}, fmt.Errorf("settings: delete: %w", err)
	}
	if err := s.reload(ctx); err != nil {
		return Entry{}, err
	}
	return s.entry(key), nil
}

// SystemMailPassword is the password the system mailbox signs in with: the
// admin app's, else the environment's, "" for none.
func (s *Store) SystemMailPassword() (string, error) {
	s.mu.Lock()
	sealed := s.stored[config.KeySystemMail].Sealed
	s.mu.Unlock()
	return s.openPassword("system mail", sealed, SealedColumn, SystemMailSecretEnv)
}

// InvitationMailPassword is the password the invitation sender signs in
// with: the admin app's, else the environment's, "" for none.
func (s *Store) InvitationMailPassword() (string, error) {
	s.mu.Lock()
	sealed := s.stored[config.KeySystemMail].InvitationsSealed
	s.mu.Unlock()
	return s.openPassword("invitation mail", sealed, InvitationsSealedColumn, InvitationMailSecretEnv)
}

// openPassword opens the sender's password sealed in col of the system mail
// row, or reads env's when none is.
func (s *Store) openPassword(sender string, sealed []byte, col secrets.Column, env string) (string, error) {
	if sealed == nil {
		return s.env(env), nil
	}
	plain, err := s.keys.Open(sealed, col.AD(config.KeySystemMail))
	if err != nil {
		return "", fmt.Errorf("settings: open the %s password: %w", sender, err)
	}
	return string(plain), nil
}

// SystemMailToken reports whether the system mailbox's secret is an API key
// sent as a token: only the file can say so.
func (s *Store) SystemMailToken() bool {
	m, ok := s.fileSystemMailInForce()
	return ok && m.Token
}

// InvitationMailToken reports whether the invitation sender's secret is an
// API key sent as a token: only the file can say so.
func (s *Store) InvitationMailToken() bool {
	m, ok := s.fileSystemMailInForce()
	return ok && m.Invitations.Token
}

// fileSystemMailInForce is the file's system mail when the admin app sets
// none, so it is the one in force.
func (s *Store) fileSystemMailInForce() (config.SystemMail, bool) {
	s.mu.Lock()
	_, dashboard := s.values[config.KeySystemMail]
	s.mu.Unlock()
	if dashboard {
		return config.SystemMail{}, false
	}
	return s.file.FileSystemMail()
}

// SystemMailTrial is a sender to try before it is kept: the mailbox, the
// secret it signs in with, and whether that secret is an API key sent as a
// token.
type SystemMailTrial struct {
	Mailbox config.SystemMail
	Secret  string
	Token   bool
}

// Which sender a system mail test tries.
const (
	TrialSystem      = "system"
	TrialInvitations = "invitations"
)

// systemMailTest is what the system mail test takes: PUT's value and which
// of its senders to try.
type systemMailTest struct {
	systemMailPut
	Which string `json:"which"`
}

// TrySystemMail reads body as PUT systemMail takes it, plus which sender to
// try ("system" when left out), each field left out taken from the setting in
// force and the stored password used when none is sent, and checks it as PUT
// does. Nothing is kept. A value that doesn't fit is a *config.SettingError
// naming the field.
func (s *Store) TrySystemMail(body []byte) (SystemMailTrial, error) {
	s.mu.Lock()
	current := s.entry(config.KeySystemMail).Value.(SystemMail)
	s.mu.Unlock()
	// Decoding over the setting in force keeps every field the body leaves
	// out, inside smtp and invitations as well.
	v := systemMailTest{systemMailPut: systemMailPut{Address: current.Address, SMTP: current.SMTP, Username: current.Username,
		Invitations: invitationMailPut{Address: current.Invitations.Address, Username: current.Invitations.Username}}}
	if len(bytes.TrimSpace(body)) > 0 {
		if err := decodeStrict(config.KeySystemMail, body, &v); err != nil {
			return SystemMailTrial{}, err
		}
	}
	switch v.Which {
	case "", TrialSystem, TrialInvitations:
	default:
		return SystemMailTrial{}, &config.SettingError{Key: config.KeySystemMail, Field: "which", Reason: `must be "system" or "invitations"`}
	}
	mailbox, err := v.check()
	if err != nil {
		return SystemMailTrial{}, err
	}
	if v.Which != TrialInvitations {
		// The trial is one sender: the system one alone.
		mailbox.Invitations = config.InvitationMail{}
		if v.Password != nil {
			// A password sent is a password typed, never an API key: only the
			// operator file can say a secret is one.
			return SystemMailTrial{Mailbox: mailbox, Secret: *v.Password}, nil
		}
		secret, err := s.SystemMailPassword()
		if err != nil {
			return SystemMailTrial{}, err
		}
		return SystemMailTrial{Mailbox: mailbox, Secret: secret, Token: s.SystemMailToken()}, nil
	}
	sender, ok := mailbox.InvitationSender()
	if !ok {
		return SystemMailTrial{}, &config.SettingError{Key: config.KeySystemMail, Field: "invitations.address", Reason: "required to test the invitation sender"}
	}
	if v.Invitations.Password != nil {
		return SystemMailTrial{Mailbox: sender, Secret: *v.Invitations.Password}, nil
	}
	secret, err := s.InvitationMailPassword()
	if err != nil {
		return SystemMailTrial{}, err
	}
	return SystemMailTrial{Mailbox: sender, Secret: secret, Token: s.InvitationMailToken()}, nil
}
