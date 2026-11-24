package imap

import (
	"errors"
	"fmt"
)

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
// system/special-use folder. The API layer maps this to 409
// conflict.
type ErrProtectedFolder struct {
	// Folder is the protected mailbox name that was targeted.
	Folder string
}

func (e *ErrProtectedFolder) Error() string {
	return fmt.Sprintf("imap: folder is protected: %s", e.Folder)
}

// ErrDraftGone indicates a ReplaceDraft call targeted a draft UID that no
// longer exists in the Drafts folder, or no longer carries \Draft --
// typically because another tab already replaced, discarded, or sent it
// (specs/009-drafts-backend research.md §4, FR-007). Nothing was appended.
// The API layer maps this to 409 draft_gone.
type ErrDraftGone struct {
	// UID is the stale draft UID the caller targeted.
	UID uint32
}

func (e *ErrDraftGone) Error() string {
	return fmt.Sprintf("imap: draft %d no longer exists in Drafts", e.UID)
}

// ErrUIDUnknown indicates an APPEND succeeded but the new message's UID
// could not be determined: the server returned no APPENDUID (no UIDPLUS)
// and the Message-ID search fallback did not find exactly one match
// (specs/009-drafts-backend research.md §3). Callers must not guess a UID.
type ErrUIDUnknown struct {
	// Folder is the mailbox the message was appended to.
	Folder string
	// Err is the underlying search error, if the fallback search itself
	// failed; nil when the search ran but matched zero or several messages.
	Err error
}

func (e *ErrUIDUnknown) Error() string {
	if e.Err != nil {
		return fmt.Sprintf("imap: appended to %q but its UID could not be determined: %v", e.Folder, e.Err)
	}
	return fmt.Sprintf("imap: appended to %q but its UID could not be determined", e.Folder)
}

// Unwrap allows errors.Is/errors.As to reach the wrapped search error.
func (e *ErrUIDUnknown) Unwrap() error {
	return e.Err
}

// ErrNotFound indicates the folder or message an operation targeted does
// not exist: a SELECT the server answered NO (NONEXISTENT), a COPY/MOVE
// whose destination the server reports missing (TRYCREATE/NONEXISTENT), or
// a UID with no message behind it. The API layer maps this to 404
// not_found; every other server NO is
// an unexpected reply, not a not-found.
type ErrNotFound struct {
	// Folder is the mailbox that is missing, or that the missing message
	// was looked up in.
	Folder string
	// UID is the missing message's UID; 0 when the folder itself is
	// missing.
	UID uint32
	// Part is the missing part's path when the message exists but has no
	// such (non-container) part; "" otherwise.
	Part string
	// Err is the server's response, when one caused this; nil when the
	// absence was observed (e.g. no FETCH data for the UID).
	Err error
}

func (e *ErrNotFound) Error() string {
	var what string
	switch {
	case e.Part != "":
		what = fmt.Sprintf("imap: part %q of message %d in %q not found", e.Part, e.UID, e.Folder)
	case e.UID != 0:
		what = fmt.Sprintf("imap: message %d not found in %q", e.UID, e.Folder)
	default:
		what = fmt.Sprintf("imap: folder %q not found", e.Folder)
	}
	if e.Err != nil {
		return what + ": " + e.Err.Error()
	}
	return what
}

// Unwrap allows errors.Is/errors.As to reach the server's response.
func (e *ErrNotFound) Unwrap() error {
	return e.Err
}

// ErrUIDValidityChanged indicates an action carried the UIDVALIDITY its
// UIDs were read under and the selected folder now reports another one:
// the UIDs may name different messages, so nothing was sent to the server
// (specs/012 research.md R4). The API layer maps this to 409
// uid_validity_changed.
type ErrUIDValidityChanged struct {
	// Folder is the mailbox the action targeted.
	Folder string
	// Want is the UIDVALIDITY the caller sent.
	Want uint32
	// Got is the UIDVALIDITY the folder's SELECT reported.
	Got uint32
}

func (e *ErrUIDValidityChanged) Error() string {
	return fmt.Sprintf("imap: folder %q changed (uidvalidity %d, now %d); reload", e.Folder, e.Want, e.Got)
}

// ErrAlreadyThere fails one bulk target that is already in the folder the
// action moves it to, e.g. Spam on a message in the junk folder (specs/023
// contracts/essentials.md §2). Nothing is sent for it. The API layer
// renders it as the target's error "already_there".
type ErrAlreadyThere struct {
	// Folder is the destination the target is already in.
	Folder string
}

func (e *ErrAlreadyThere) Error() string {
	return fmt.Sprintf("imap: message is already in %q", e.Folder)
}

// ErrNotInTrash fails one permanent-delete target outside the account's
// Trash, or every target when the account has no Trash: only mail already
// in Trash is deleted for good. The API layer renders it as the target's
// error "not_in_trash".
type ErrNotInTrash struct {
	// Folder is the target's folder.
	Folder string
}

func (e *ErrNotInTrash) Error() string {
	return fmt.Sprintf("imap: %q is not Trash", e.Folder)
}

// ErrMalformedResponse indicates the server answered but go-imap could not
// decode the answer, e.g. an ENVELOPE with an address it cannot parse. The
// server is there and answering; the connection is dropped all the same,
// because the client lost its place in the response stream. It is kept
// apart from a connection failure so one unreadable message never makes
// the whole account look unreachable.
type ErrMalformedResponse struct {
	// Err is go-imap's decoding error.
	Err error
}

func (e *ErrMalformedResponse) Error() string {
	return fmt.Sprintf("imap: unreadable response from server: %v", e.Err)
}

// Unwrap allows errors.Is/errors.As to reach go-imap's decoding error.
func (e *ErrMalformedResponse) Unwrap() error {
	return e.Err
}

// IsMalformedResponse reports whether err is, or wraps, an
// *ErrMalformedResponse.
func IsMalformedResponse(err error) bool {
	var malformed *ErrMalformedResponse
	return errors.As(err, &malformed)
}
