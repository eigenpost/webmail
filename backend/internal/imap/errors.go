package imap

import "fmt"

// ErrReauthRequired indicates the IMAP server rejected an in-session operation
// with a NO/BAD response that signals the current credentials are no longer
// valid (e.g. the account password changed on the server). The caller must
// construct a new Session with fresh credentials rather than retrying.
type ErrReauthRequired struct {
	// Err is the underlying IMAP NO/BAD response error returned by the
	// client library.
	Err error
}

func (e *ErrReauthRequired) Error() string {
	return fmt.Sprintf("imap: reauthentication required: %v", e.Err)
}

// Unwrap allows errors.Is/errors.As to reach the wrapped IMAP response error.
func (e *ErrReauthRequired) Unwrap() error {
	return e.Err
}

// ErrUnavailable indicates the IMAP server could not be reached, e.g. a dial,
// network, or TLS handshake failure. This is terminal for the current
// Session value; the caller must construct a new Session, applying its own
// retry policy.
type ErrUnavailable struct {
	// Err is the underlying network/dial/TLS error.
	Err error
}

func (e *ErrUnavailable) Error() string {
	return fmt.Sprintf("imap: server unavailable: %v", e.Err)
}

// Unwrap allows errors.Is/errors.As to reach the wrapped network error.
func (e *ErrUnavailable) Unwrap() error {
	return e.Err
}

// ErrUnsupported indicates the connected IMAP server does not advertise a
// capability required to perform the requested operation.
type ErrUnsupported struct {
	// Capability is the missing IMAP capability name (e.g. "CONDSTORE").
	Capability string
}

func (e *ErrUnsupported) Error() string {
	return fmt.Sprintf("imap: unsupported capability: %s", e.Capability)
}

// ErrProtectedFolder indicates a RenameFolder/DeleteFolder call targeted a
// system/special-use folder (FR-008). The API layer maps this to 409
// conflict (contracts/search-folder-api.md).
type ErrProtectedFolder struct {
	// Folder is the protected mailbox name that was targeted.
	Folder string
}

func (e *ErrProtectedFolder) Error() string {
	return fmt.Sprintf("imap: folder is protected: %s", e.Folder)
}
