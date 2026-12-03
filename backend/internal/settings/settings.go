// Package settings keeps what administrators set in the admin app over the
// operator file: who may sign in and add mailboxes, assistants, the mail
// servers, the webmail address, the sender of Imapio's own mail and the admin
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

	"github.com/imapio/webmail/backend/internal/config"
	"github.com/imapio/webmail/backend/internal/secrets"
)

// Keys lists every setting, in the order the admin app shows them.
var Keys = []string{
	config.KeySignIn, config.KeyAddAccount, config.KeyAssistants, config.KeyMailServers,
	config.KeyExternalAccounts, config.KeyAccess, config.KeyWebmail, config.KeySystemMail, config.KeyAdminHosts,
}

// SealedColumn is where the system mailbox's password is kept, sealed with
// the keyset and bound to its setting's row.
var SealedColumn = secrets.Column{Table: "operator_settings", Name: "sealed", IDColumn: "key"}

// SystemMailSecretEnv names the system mailbox's password when the operator
// file sets the mailbox.
const SystemMailSecretEnv = "IMAPIO_SYSTEM_MAIL_SECRET"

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
	Sealed    []byte
	UpdatedAt time.Time
	UpdatedBy string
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
			a := s.file.FileAssistants()
			value = Assistants{Enabled: a.Enabled, Allow: orEmpty(a.List.Allow()), Block: orEmpty(a.List.Block())}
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
			value = v
		} else if m, ok := s.file.FileSystemMail(); ok {
			value = SystemMail{Address: m.From, SMTP: endpointOf(m.Server), Username: m.Username, PasswordSet: s.env(SystemMailSecretEnv) != ""}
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
		row.Sealed = s.stored[key].Sealed
		var sent struct {
			Password *string `json:"password"`
		}
		if err := json.Unmarshal(body, &sent); err != nil {
			return Entry{}, &config.SettingError{Key: key, Reason: "not a valid value"}
		}
		if sent.Password != nil {
			row.Sealed = nil
			if *sent.Password != "" {
				if row.Sealed, err = s.keys.Seal([]byte(*sent.Password), SealedColumn.AD(key)); err != nil {
					return Entry{}, fmt.Errorf("settings: seal the password: %w", err)
				}
			}
		}
	}
	// The new value must fit the others and the file before it's kept.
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
	if err := s.file.Check(o); err != nil {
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
	if sealed == nil {
		return s.env(SystemMailSecretEnv), nil
	}
	plain, err := s.keys.Open(sealed, SealedColumn.AD(config.KeySystemMail))
	if err != nil {
		return "", fmt.Errorf("settings: open the system mail password: %w", err)
	}
	return string(plain), nil
}

// SystemMailToken reports whether the system mailbox's secret is an API key
// sent as a token: only the file can say so.
func (s *Store) SystemMailToken() bool {
	s.mu.Lock()
	_, dashboard := s.values[config.KeySystemMail]
	s.mu.Unlock()
	if dashboard {
		return false
	}
	m, ok := s.file.FileSystemMail()
	return ok && m.Token
}

// SystemMailTrial is a sender to try before it is kept: the mailbox, the
// secret it signs in with, and whether that secret is an API key sent as a
// token.
type SystemMailTrial struct {
	Mailbox config.SystemMail
	Secret  string
	Token   bool
}

// TrySystemMail reads body as PUT systemMail takes it, each field left out
// taken from the sender in force and the stored password used when none is
// sent, and checks it as PUT does. Nothing is kept. A value that doesn't fit
// is a *config.SettingError naming the field.
func (s *Store) TrySystemMail(body []byte) (SystemMailTrial, error) {
	s.mu.Lock()
	current := s.entry(config.KeySystemMail).Value.(SystemMail)
	s.mu.Unlock()
	// Decoding over the setting in force keeps every field the body leaves
	// out, inside smtp as well.
	v := systemMailPut{Address: current.Address, SMTP: current.SMTP, Username: current.Username}
	if len(bytes.TrimSpace(body)) > 0 {
		if err := decodeStrict(config.KeySystemMail, body, &v); err != nil {
			return SystemMailTrial{}, err
		}
	}
	mailbox, err := v.check()
	if err != nil {
		return SystemMailTrial{}, err
	}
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
