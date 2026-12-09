// Package importer moves mailboxes from another IMAP server into the bundled
// one: every folder, message, flag and internal date, the address books when
// the source offers CardDAV, and the passwords Eigenpost holds. A run can stop
// anywhere and the next carries on; a run over what is already there copies
// nothing. Passwords are never logged or kept in the clear.
package importer

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/mail"
	"net/url"
	"slices"
	"strings"

	"github.com/eigenpost/webmail/backend/internal/contacts"
	"github.com/eigenpost/webmail/backend/internal/mailadmin"
)

// MaxMailboxes is the most mailboxes one import takes.
const MaxMailboxes = 1000

// maxCards is the most contacts copied for one mailbox, the address book's limit.
const maxCards = 10_000

// The login kinds and the forms a master login takes.
const (
	KindMaster     = "master"
	KindPerMailbox = "per_mailbox"

	// FormPercent is Stalwart's: <address>%<master> with the master's password.
	FormPercent = "target%master"
	// FormAsterisk is Dovecot's usual master user separator.
	FormAsterisk = "target*master"
	// FormAuthzID signs in as the master with the address as SASL PLAIN's
	// authorization identity.
	FormAuthzID = "authzid"
	// FormAuto reads which server the source is and picks the form for it
	// (ResolveForm).
	FormAuto = "auto"
)

// Source is the server mail is copied from.
type Source struct {
	Host string
	Port int
	// TLS is "tls", "starttls" or "none".
	TLS string
	// Sieve is its ManageSieve server; nil looks for one on Host's port 4190.
	Sieve *Endpoint
}

// imap is the source's IMAP server.
func (s Source) imap() Endpoint {
	return Endpoint{Host: s.Host, Port: s.Port, TLS: s.TLS}
}

// sieveDiscovered is where a source that names no ManageSieve server is
// looked for: the IMAP host on the registered port, with STARTTLS unless the
// source's IMAP has no TLS at all.
func (s Source) sieveDiscovered() Endpoint {
	tls := "starttls"
	if s.TLS == "none" {
		tls = "none"
	}
	return Endpoint{Host: s.Host, Port: sievePort, TLS: tls}
}

// sievePort is ManageSieve's registered port.
const sievePort = 4190

// Login is how the source is signed in to for each mailbox.
type Login struct {
	Kind string
	// User, Password, Form and Mailboxes are a master login's.
	User      string
	Password  string
	Form      string
	Mailboxes []string
	// Passwords are each mailbox's own, by address.
	Passwords map[string]string
	// fallback is the form tried when the source refuses Form, "" for
	// none; set only by ResolveForm.
	fallback string
}

// Request is one import: every mailbox named, from Source, into the bundled
// server's Domain.
type Request struct {
	Source Source
	Login  Login
	Domain string
	// Contacts is the source's CardDAV address, "" to copy none.
	Contacts string
}

// String keeps the passwords out of anything that prints a request.
func (r Request) String() string {
	return fmt.Sprintf("import of %d mailboxes at %s from %s:%d", len(r.Addresses()), r.Domain, r.Source.Host, r.Source.Port)
}

// Addresses are the mailboxes in the order they are copied.
func (r Request) Addresses() []string {
	if r.Login.Kind == KindMaster {
		return slices.Clone(r.Login.Mailboxes)
	}
	out := make([]string, 0, len(r.Login.Passwords))
	for address := range r.Login.Passwords {
		out = append(out, address)
	}
	slices.Sort(out)
	return out
}

// FieldError is a request that can't be run, naming the field at fault as the
// contract does.
type FieldError struct {
	Field   string
	Message string
}

func (e *FieldError) Error() string { return e.Field + ": " + e.Message }

// Normalize checks r and returns it with its domain and addresses in lower
// case, or the first field at fault. It doesn't ask the bundled server whether
// it serves the domain.
func Normalize(r Request) (Request, error) {
	r.Source.Host = strings.TrimSuffix(strings.TrimSpace(r.Source.Host), ".")
	if r.Source.Host == "" || strings.ContainsAny(r.Source.Host, "/: ") && net.ParseIP(r.Source.Host) == nil {
		return r, &FieldError{"source.host", "a host name or address"}
	}
	if r.Source.Port < 1 || r.Source.Port > 65535 {
		return r, &FieldError{"source.port", "a port from 1 to 65535"}
	}
	if !validTLS(r.Source.TLS) {
		return r, &FieldError{"source.tls", "tls, starttls or none"}
	}
	if r.Source.Sieve != nil {
		sieve := *r.Source.Sieve
		sieve.Host = strings.TrimSuffix(strings.TrimSpace(sieve.Host), ".")
		if sieve.Host == "" || strings.ContainsAny(sieve.Host, "/: ") && net.ParseIP(sieve.Host) == nil {
			return r, &FieldError{"source.sieve.host", "a host name or address"}
		}
		if sieve.Port < 1 || sieve.Port > 65535 {
			return r, &FieldError{"source.sieve.port", "a port from 1 to 65535"}
		}
		if !validTLS(sieve.TLS) {
			return r, &FieldError{"source.sieve.tls", "tls, starttls or none"}
		}
		r.Source.Sieve = &sieve
	}
	r.Domain = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(r.Domain)), ".")
	if r.Domain == "" || strings.ContainsAny(r.Domain, "@/ ") {
		return r, &FieldError{"domain", "a domain"}
	}
	if r.Contacts != "" {
		u, err := url.Parse(r.Contacts)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil {
			return r, &FieldError{"contacts", "an http or https address"}
		}
	}
	switch r.Login.Kind {
	case KindMaster:
		if strings.TrimSpace(r.Login.User) == "" {
			return r, &FieldError{"login.user", "required"}
		}
		if r.Login.Password == "" {
			return r, &FieldError{"login.password", "required"}
		}
		switch r.Login.Form {
		case FormPercent, FormAsterisk, FormAuthzID, FormAuto:
		case "":
			r.Login.Form = FormAuto
		default:
			return r, &FieldError{"login.form", "target%master, target*master, authzid or auto"}
		}
		r.Login.User = strings.TrimSpace(r.Login.User)
		list, err := addresses(r.Domain, r.Login.Mailboxes)
		if err != nil {
			return r, &FieldError{"login.mailboxes", err.Error()}
		}
		r.Login.Mailboxes, r.Login.Passwords = list, nil
	case KindPerMailbox:
		keys := make([]string, 0, len(r.Login.Passwords))
		for address, password := range r.Login.Passwords {
			if password == "" {
				return r, &FieldError{"login.passwords", "every mailbox needs its password"}
			}
			keys = append(keys, address)
		}
		list, err := addresses(r.Domain, keys)
		if err != nil {
			return r, &FieldError{"login.passwords", err.Error()}
		}
		passwords := make(map[string]string, len(list))
		for _, address := range keys {
			passwords[strings.ToLower(strings.TrimSpace(address))] = r.Login.Passwords[address]
		}
		r.Login.Passwords, r.Login.User, r.Login.Password, r.Login.Form, r.Login.Mailboxes, r.Login.fallback = passwords, "", "", "", nil, ""
	default:
		return r, &FieldError{"login.kind", "master or per_mailbox"}
	}
	return r, nil
}

func validTLS(mode string) bool {
	return mode == "tls" || mode == "starttls" || mode == "none"
}

// addresses checks a list of mailboxes at domain and returns it in lower case.
func addresses(domain string, in []string) ([]string, error) {
	if len(in) == 0 || len(in) > MaxMailboxes {
		return nil, fmt.Errorf("from 1 to %d mailboxes", MaxMailboxes)
	}
	out := make([]string, 0, len(in))
	for _, raw := range in {
		address := strings.ToLower(strings.TrimSpace(raw))
		parsed, err := mail.ParseAddress(address)
		if err != nil || parsed.Address != address || parsed.Name != "" {
			return nil, fmt.Errorf("%q isn't an address", raw)
		}
		if _, d, _ := strings.Cut(address, "@"); d != domain {
			return nil, fmt.Errorf("%s isn't at %s", address, domain)
		}
		if slices.Contains(out, address) {
			return nil, fmt.Errorf("%s is named twice", address)
		}
		out = append(out, address)
	}
	return out, nil
}

// credential is what the source is signed in with for one mailbox.
type credential struct {
	username, password string
	// authzid, when set, goes as SASL PLAIN's authorization identity.
	authzid string
}

// credential is how address signs in at the source.
func (l Login) credential(address string) credential {
	switch {
	case l.Kind == KindPerMailbox:
		return credential{username: address, password: l.Passwords[address]}
	case l.Form == FormPercent:
		return credential{username: address + "%" + l.User, password: l.Password}
	case l.Form == FormAsterisk:
		return credential{username: address + "*" + l.User, password: l.Password}
	default:
		return credential{username: l.User, password: l.Password, authzid: address}
	}
}

// davCredential is how address signs in to the source's CardDAV: as for
// IMAP, except that HTTP has no authorization identity, so a master signing in
// that way reads no contacts.
func (l Login) davCredential(address string) (credential, bool) {
	c := l.credential(address)
	return c, c.authzid == ""
}

// Bundled is what an import does on the bundled server's administration
// interface; *mailadmin.Mox is one.
type Bundled interface {
	Domain(ctx context.Context, domain string) (string, error)
	DomainLocalparts(ctx context.Context, domain string) (map[string]string, map[string]mailadmin.MoxAlias, error)
	CreateMailbox(ctx context.Context, address, password string) error
	SetPassword(ctx context.Context, name, password string) error
	// The import's own app password, for the time of a run. Each answers
	// mailadmin.ErrNotSupported on a server without them.
	AppPasswords(ctx context.Context, name string) ([]mailadmin.AppPassword, error)
	AppPasswordAdd(ctx context.Context, name, passwordName, scope string) (mailadmin.NewAppPassword, error)
	RemoveAppPassword(ctx context.Context, name string, id int64) error
}

// Store keeps what an import records between runs.
type Store interface {
	// Folder returns what an earlier run recorded of a folder it finished.
	Folder(ctx context.Context, address, folder string) (uidValidity, lastUID uint32, ok bool, err error)
	SaveFolder(ctx context.Context, address, folder string, uidValidity, lastUID uint32) error
	// HeldPassword is the mailbox's password from someone signing in to the
	// webmail with it, while it last worked.
	HeldPassword(ctx context.Context, address string) (string, bool, error)
	// ImportPassword is the password an earlier import gave a mailbox it
	// created, when Eigenpost held none.
	ImportPassword(ctx context.Context, address string) (string, bool, error)
	SaveImportPassword(ctx context.Context, address, password string) error
	ContactsCopied(ctx context.Context, address string) (bool, error)
	// SaveContacts keeps cards for address and records its contacts copied.
	SaveContacts(ctx context.Context, address string, cards []contacts.Imported) error
}

// Endpoint is an IMAP server's address.
type Endpoint struct {
	Host string
	Port int
	// TLS is "tls", "starttls" or "none".
	TLS string
}

// DialFunc opens a connection; nil uses a plain net.Dialer.
type DialFunc func(ctx context.Context, network, address string) (net.Conn, error)

// Importer copies one mailbox at a time.
type Importer struct {
	Store   Store
	Bundled Bundled
	// Target is the bundled server's IMAP.
	Target Endpoint
	// DialSource and DialTarget connect to each side; nil dials directly.
	DialSource, DialTarget DialFunc
	// ReadContacts reads a mailbox's cards at the source; nil uses CardDAV.
	ReadContacts func(ctx context.Context, url, username, password string) ([]contacts.Imported, error)
	// TargetSieve is the bundled server's ManageSieve; nil copies no filters.
	TargetSieve *Endpoint
	// Sieve speaks ManageSieve to either side; nil uses the sieve package's client.
	Sieve  SieveClient
	Logger *slog.Logger
}

func (im *Importer) logger() *slog.Logger {
	if im.Logger == nil {
		return slog.Default()
	}
	return im.Logger
}

// The mailbox states and errors of the contract.
const (
	StateWaiting = "waiting"
	StateCopying = "copying"
	StateDone    = "done"
	StateFailed  = "failed"
	StateStopped = "stopped"

	PasswordKept  = "kept"
	PasswordReset = "reset"

	ErrSourceSignIn      = "source_sign_in_failed"
	ErrSourceUnavailable = "source_unavailable"
	ErrBundled           = "bundled_unavailable"
	ErrPasswordChanged   = "password_changed"
	ErrNoPassword        = "no_password"
	ErrRejected          = "rejected"
	ErrInternal          = "internal_error"
	// ErrFiltersFailed comes with StateDone: the mail is in, the Sieve
	// scripts aren't.
	ErrFiltersFailed = "filters_failed"
	// ErrFormUnknown is a master login left to FormAuto at a source the
	// import can't name: the administrator has to give the form.
	ErrFormUnknown = "form_unknown"
)

// MailboxProgress is how far one mailbox has got.
type MailboxProgress struct {
	Address     string
	State       string
	Folders     int
	FoldersDone int
	Messages    int
	Copied      int
	Skipped     int
	// Contacts is the number of cards copied, nil when none were read.
	Contacts *int
	// Filters is the number of the source's Sieve scripts now on the bundled
	// server, copied or already there; nil when none were read.
	Filters *int
	// FiltersRefused names the scripts the bundled server refused.
	FiltersRefused []string
	// Password is PasswordKept, PasswordReset, or "" before the mailbox is reached.
	Password string
	// Form is the master login's form the source took, "" before it signed
	// in or with each mailbox's own password.
	Form string
	// Error is one of the Err codes, "" without one.
	Error string
}

// Hooks hear of an import's progress. Either may be nil.
type Hooks struct {
	// Progress is called after every change to the mailbox's progress.
	Progress func(MailboxProgress)
	// Folder is called when a folder is finished, with what this run did in it.
	Folder func(address, folder string, copied, skipped int)
}

// mailboxError is a mailbox that stopped, with the contract's code.
type mailboxError struct {
	code string
	err  error
}

func (e *mailboxError) Error() string { return e.code + ": " + e.err.Error() }
func (e *mailboxError) Unwrap() error { return e.err }

func fail(code string, err error) error { return &mailboxError{code: code, err: err} }

// Code is the contract's error code for an error Mailbox returned.
func Code(err error) string {
	var m *mailboxError
	if errors.As(err, &m) {
		return m.code
	}
	return ErrInternal
}
