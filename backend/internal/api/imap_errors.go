package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/eigenpost/webmail/backend/internal/imap"
)

// writeJunkFolderError answers a spam action whose junk folder could not
// be resolved: 422 no_junk_folder when the account has none, else
// writeImapError's mapping.
func writeJunkFolderError(w http.ResponseWriter, r *http.Request, err error) {
	var unsupported *imap.ErrUnsupported
	if errors.As(err, &unsupported) {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{
			"error":   "no_junk_folder",
			"message": "no spam folder",
		})
		return
	}
	writeImapError(w, r, err)
}

// writeImapError maps the Engine's error taxonomy to the shared error body:
//
//	ErrReauthRequired                   409 reauth_required
//	ErrUnsupported                      404 unsupported_extension
//	ErrProtectedFolder                  409 protected_folder
//	ErrUIDValidityChanged               409 uid_validity_changed
//	ErrNotFound, ErrFolderGone          404 not_found
//	ErrUnavailable, a dropped
//	connection, a deadline              502 imap_unavailable
//	anything else                       500 internal_error
//
// The last covers database, decryption and pool failures and unexpected
// server replies: the body carries a generic message and the error itself
// is only logged (writeInternalError).
func writeImapError(w http.ResponseWriter, r *http.Request, err error) {
	var reauth *imap.ErrReauthRequired
	var unsupported *imap.ErrUnsupported
	var protected *imap.ErrProtectedFolder
	var notFound *imap.ErrNotFound
	var staleValidity *imap.ErrUIDValidityChanged

	switch {
	case errors.As(err, &reauth):
		// 409, not 401: the Eigenpost session is fine, the stored mail
		// credentials are not, so a client must not refresh its token.
		writeMailError(w, r, http.StatusConflict, "reauth_required", msgMailSignIn, err)
	case errors.As(err, &unsupported):
		writeMailError(w, r, http.StatusNotFound, "unsupported_extension", msgMailUnsupported, err)
	case errors.As(err, &protected):
		// RenameFolder/DeleteFolder targeting a system/special-use folder
		// distinct from writeFolderMutationError's "conflict".
		writeMailError(w, r, http.StatusConflict, "protected_folder", "System folders can't be changed", err)
	case errors.As(err, &staleValidity):
		// The folder was recreated, so its UIDs name other messages:
		// nothing was changed; the client reloads the folder.
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":   uidValidityChangedCode,
			"message": uidValidityChangedMessage,
		})
	case errors.As(err, &notFound), errors.Is(err, imap.ErrFolderGone):
		writeMailError(w, r, http.StatusNotFound, "not_found", msgNotFound, err)
	case isUnavailable(err):
		writeMailError(w, r, http.StatusBadGateway, "imap_unavailable", msgMailUnavailable, err)
	default:
		writeInternalError(w, r, err)
	}
}

// writeFolderMutationError maps errors from CreateFolder/RenameFolder.
// Their contract treats the server
// refusing the name (already exists, a naming policy) as 409 conflict;
// those refusals reach here as plain errors. Everything writeImapError
// classifies -- including a missing source folder (404) and a dead
// connection (502) -- keeps writeImapError's mapping.
func writeFolderMutationError(w http.ResponseWriter, r *http.Request, err error) {
	if isClassifiedImapError(err) {
		writeImapError(w, r, err)
		return
	}
	writeMailError(w, r, http.StatusConflict, "conflict", "The mail server refused this name", err)
}

// isClassifiedImapError reports whether writeImapError maps err to
// something other than 500 internal_error, or err is the request's own
// context ending.
func isClassifiedImapError(err error) bool {
	var reauth *imap.ErrReauthRequired
	var unsupported *imap.ErrUnsupported
	var protected *imap.ErrProtectedFolder
	var notFound *imap.ErrNotFound
	var staleValidity *imap.ErrUIDValidityChanged
	return errors.As(err, &reauth) || errors.As(err, &unsupported) ||
		errors.As(err, &protected) || errors.As(err, &notFound) ||
		errors.As(err, &staleValidity) ||
		errors.Is(err, imap.ErrFolderGone) || isUnavailable(err) ||
		errors.Is(err, context.Canceled)
}

// uidValidityChangedCode and uidValidityChangedMessage are the error body
// for imap.ErrUIDValidityChanged.
const (
	uidValidityChangedCode    = "uid_validity_changed"
	uidValidityChangedMessage = "folder changed; reload"
)

// bulkTargetError renders one bulk target's failure for the "error" field.
// A stale uidValidity starts with its code, "uid_validity_changed: …", so
// clients can tell it apart; a
// target already in its destination is "already_there"; every
// other failure is a fixed message.
func bulkTargetError(err error) string {
	var staleValidity *imap.ErrUIDValidityChanged
	if errors.As(err, &staleValidity) {
		return uidValidityChangedCode + ": " + uidValidityChangedMessage
	}
	// Already in its destination: the code alone.
	var alreadyThere *imap.ErrAlreadyThere
	if errors.As(err, &alreadyThere) {
		return "already_there"
	}
	var notInTrash *imap.ErrNotInTrash
	if errors.As(err, &notInTrash) {
		return "not_in_trash"
	}
	return publicMailMessage(err)
}

// isUnavailable reports whether err means the mail server could not be
// reached or did not answer in time: an ErrUnavailable from the protocol
// packages, a connection that failed mid-command, or a deadline.
func isUnavailable(err error) bool {
	var unavailable *imap.ErrUnavailable
	return errors.As(err, &unavailable) || imap.IsConnectionFailure(err) ||
		errors.Is(err, context.DeadlineExceeded)
}

// internalErrorMessage is the whole message of every 500: internal error
// text (database, decryption, server replies) never reaches the client.
const internalErrorMessage = "internal error"

// writeInternalError writes 500 internal_error with the generic message
// and logs err with the account and route. err never carries credentials
// or mail content: the protocol packages wrap server status lines and
// local failures only.
func writeInternalError(w http.ResponseWriter, r *http.Request, err error) {
	level := slog.LevelError
	if errors.Is(err, context.Canceled) {
		// The client went away; nothing failed on our side.
		level = slog.LevelInfo
	}
	slog.Default().Log(r.Context(), level, "api: request failed", "accountID", r.PathValue("accountID"), "method", r.Method, "route", r.Pattern, "error", err)
	writeJSON(w, http.StatusInternalServerError, map[string]any{
		"error":   "internal_error",
		"message": internalErrorMessage,
	})
}

// writeJSON writes v as the JSON response body. A 5xx body's message is
// replaced by a generic one (publicServerError), for every endpoint.
func writeJSON(w http.ResponseWriter, status int, v any) {
	if status >= http.StatusInternalServerError {
		v = publicServerError(status, v)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		// The status is already sent; log the failure, not the body.
		slog.Default().Warn("api: writing JSON response failed", "status", status, "error", err)
	}
}
