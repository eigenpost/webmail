// Package mailadmin manages accounts on a mail server: the things IMAP and SMTP
// have no command for. Every call states the credential it acts with, and
// nothing here keeps or logs one.
package mailadmin

import "errors"

// ErrWrongPassword means the server refused the password given as the current one.
var ErrWrongPassword = errors.New("mailadmin: wrong password")

// ErrAddressTaken means a mailbox with that address already exists, or, on a
// server that administers more, the domain, account, address or alias asked
// for is already there.
var ErrAddressTaken = errors.New("mailadmin: address taken")

// ErrForbidden means the credential may not do what was asked.
var ErrForbidden = errors.New("mailadmin: not allowed for this credential")

// ErrNotFound means the domain, account, address or alias named isn't there.
var ErrNotFound = errors.New("mailadmin: not found")

// ErrNotSupported means the server doesn't know the call: an upstream mox
// asked for what only Eigenpost's build of it does, such as system mailboxes
// and send keys.
var ErrNotSupported = errors.New("mailadmin: not supported by this mail server")

// ErrSystemMailbox means the mailbox is a system mailbox: it signs in only
// with send keys, so a password set for it would be one nobody can use.
var ErrSystemMailbox = errors.New("mailadmin: system mailbox")

// ErrRejected means the server refused the new password, or another change it
// judged wrong. Reason is the server's own explanation, meant for the person
// who asked for it.
type ErrRejected struct {
	Reason string
}

func (e *ErrRejected) Error() string { return "mailadmin: rejected: " + e.Reason }

// ErrNoWebmailSite means the web server has no site for the webmail, the
// handler the install writes, so an admin app host has nothing to be served
// like.
var ErrNoWebmailSite = errors.New("mailadmin: the web server has no site for the webmail")

// ErrHostInUse means the web server already serves Host as another site, so
// it can't also be the admin app's.
type ErrHostInUse struct {
	Host string
}

func (e *ErrHostInUse) Error() string {
	return "mailadmin: host already serves another site: " + e.Host
}

// ErrUnavailable means the server gave no usable answer, so nothing is known to
// have changed.
type ErrUnavailable struct {
	Err error
}

func (e *ErrUnavailable) Error() string { return "mailadmin: server unavailable: " + e.Err.Error() }

func (e *ErrUnavailable) Unwrap() error { return e.Err }

// Credential is who a call acts as.
type Credential struct {
	header string
}
