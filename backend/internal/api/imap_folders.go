package api

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/eigenpost/webmail/backend/internal/imap"
)

// maxCreateFolderNameLength mirrors internal/imap's maxFolderNameLength --
// this handler-layer check is the "client-side minimal check"
// docs/api/folders-and-search.md#create-a-folder documents as producing
// 400 bad_request, distinct
// from internal/imap.CreateFolder's own defense-in-depth validation (which,
// if ever reached with an invalid name by some other caller, surfaces as a
// plain wrapped error mapped to 409 conflict instead -- see
// writeFolderMutationError).
const maxCreateFolderNameLength = 255

type folderResponse struct {
	Name        string   `json:"name"`
	Delimiter   string   `json:"delimiter"`
	Attributes  []string `json:"attributes"`
	UIDValidity uint32   `json:"uidValidity"`
	Exists      uint32   `json:"exists"`
	Unseen      uint32   `json:"unseen"`
	// UIDNext is 0 when the server didn't answer it.
	UIDNext uint32 `json:"uidNext"`
	// Keywords: the folder keeps keywords, so its conversations can be
	// muted.
	Keywords bool `json:"keywords"`
}

func handleListFolders(resolve ImapResolver, bundled *BundledMailboxes) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		withEngine(w, r, resolve, writeImapError, func(engine imap.Engine) {
			folders, subscriptionKnown, err := engine.ListFolders(r.Context())
			if err != nil {
				writeImapError(w, r, err)
				return
			}

			out := make([]folderResponse, 0, len(folders))
			for _, f := range folders {
				out = append(out, folderResponse{
					Name:        f.Name,
					Delimiter:   f.Delimiter,
					Attributes:  f.Attributes,
					UIDValidity: f.UIDValidity,
					Exists:      f.Exists,
					Unseen:      f.Unseen,
					UIDNext:     f.UIDNext,
					Keywords:    f.Keywords,
				})
			}

			// specialFolders: resolved from the LIST
			// just fetched, by ResolveSpecialFolder's rules, so this request
			// costs one LIST. null when nothing matches.
			trash := specialFolderOrNil(folders, imap.SpecialFolderTrash)
			archive := specialFolderOrNil(folders, imap.SpecialFolderArchive)
			rejects, reports := bundledFolders(r, bundled, folders)

			// subscriptionKnown: true when the LIST asked for subscription state; when
			// false, a missing "\Subscribed" does not mean "not subscribed".
			writeJSON(w, http.StatusOK, map[string]any{
				"folders": out,
				"specialFolders": map[string]any{
					"trash":   trash,
					"archive": archive,
					"rejects": rejects,
					"reports": reports,
				},
				"subscriptionKnown": subscriptionKnown,
			})
		})
	}
}

// specialFolderOrNil picks kind out of folders (imap.SpecialFolderIn),
// returning nil when no folder matches: the folder list's
// specialFolders value is null in that case, not an error.
func specialFolderOrNil(folders []imap.Folder, kind imap.SpecialFolder) *string {
	name, err := imap.SpecialFolderIn(folders, kind)
	if err != nil {
		return nil
	}
	return &name
}

// WithBundledMailboxes has the folder list name, for an account on the
// bundled mail server, the folder that server sets refused mail aside in.
func WithBundledMailboxes(b *BundledMailboxes) ImapHandlersOption {
	return func(c *imapHandlersConfig) {
		c.bundled = b
	}
}

// bundledFolders are, on the bundled server, the account's Rejects folder
// and its report folders, each only once it exists among folders; nil and
// none elsewhere. A server that doesn't answer only leaves them out: the
// list itself came from IMAP.
func bundledFolders(r *http.Request, bundled *BundledMailboxes, folders []imap.Folder) (*string, []string) {
	reports := []string{}
	account, ok := AccountFromContext(r.Context())
	if !ok || !bundled.Serves(account) {
		return nil, reports
	}
	ctx, cancel := context.WithTimeout(r.Context(), rejectsLookupTimeout)
	defer cancel()
	rejects, err := bundled.Rejects(ctx, account)
	var names []string
	if err == nil {
		// Both come from the same reading, so this asks the server nothing more.
		names, err = bundled.Reports(ctx, account)
	}
	if err != nil {
		if r.Context().Err() == nil {
			slog.Default().WarnContext(r.Context(), "api: reading the Rejects and report folders from the bundled server failed", "accountID", account.ID, "error", err)
		}
		return nil, reports
	}
	exists := make(map[string]bool, len(folders))
	for _, f := range folders {
		exists[f.Name] = true
	}
	for _, name := range names {
		if exists[name] && name != rejects {
			reports = append(reports, name)
		}
	}
	if rejects == "" || !exists[rejects] {
		return nil, reports
	}
	return &rejects, reports
}

// ensurableRoles are the roles the client may ask to have made: an action
// that needs the folder (Archive, Delete, Report spam) on an account without it.
var ensurableRoles = map[string]imap.SpecialFolder{
	"archive": imap.SpecialFolderArchive,
	"trash":   imap.SpecialFolderTrash,
	"junk":    imap.SpecialFolderJunk,
}

// handleEnsureSpecialFolder implements
// POST /api/v1/accounts/{accountID}/special-folders/{role}: the folder for
// role, made first when the account has none. Answers {"name": "Archive"}.
func handleEnsureSpecialFolder(resolve ImapResolver) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		kind, ok := ensurableRoles[r.PathValue("role")]
		if !ok {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error":   "bad_request",
				"message": "role must be archive, trash or junk",
			})
			return
		}
		withEngine(w, r, resolve, writeImapError, func(engine imap.Engine) {
			name, err := engine.EnsureSpecialFolder(r.Context(), kind)
			if err != nil {
				writeFolderMutationError(w, r, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"name": name})
		})
	}
}

// handleCreateFolder implements POST /api/v1/accounts/{accountID}/folders
// (docs/api/folders-and-search.md#create-a-folder). name's non-empty/length check is
// the "client-side minimal check" the contract documents as a 400
// bad_request, performed here before any Engine call -- mirroring this
// file's existing uid/limit/q param validation pattern.
func handleCreateFolder(resolve ImapResolver) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Parent string `json:"parent"`
			Name   string `json:"name"`
		}
		if !decodeJSON(w, r, &body, badRequestBody) {
			return
		}

		if body.Name == "" || len(body.Name) > maxCreateFolderNameLength {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error":   "bad_request",
				"message": "name must be non-empty and at most 255 characters",
			})
			return
		}

		withEngine(w, r, resolve, writeImapError, func(engine imap.Engine) {
			if err := engine.CreateFolder(r.Context(), body.Parent, body.Name); err != nil {
				writeFolderMutationError(w, r, err)
				return
			}

			// 201 Created with the same
			// folderResponse shape as GET .../folders. Engine.CreateFolder
			// returns only an error (no Folder value for the newly created
			// mailbox), so this reports the request-known name with every
			// other field at its zero value (matching the contract's own
			// illustrative example: a freshly created folder has zero
			// exists/unseen and no attributes yet) rather than issuing an
			// extra ListFolders round trip this endpoint's contract doesn't
			// call for.
			writeJSON(w, http.StatusCreated, folderResponse{
				Name:       body.Name,
				Attributes: []string{},
			})
		})
	}
}

// handleRenameFolder implements
// PATCH /api/v1/accounts/{accountID}/folders/{folder...}
// (docs/api/folders-and-search.md#rename-a-folder).
func handleRenameFolder(resolve ImapResolver) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		folder := r.PathValue("folder")

		var body struct {
			NewName string `json:"newName"`
		}
		if !decodeJSON(w, r, &body, badRequestBody) {
			return
		}

		withEngine(w, r, resolve, writeImapError, func(engine imap.Engine) {
			if err := engine.RenameFolder(r.Context(), folder, body.NewName); err != nil {
				writeFolderMutationError(w, r, err)
				return
			}

			w.WriteHeader(http.StatusNoContent)
		})
	}
}

// handleDeleteFolder implements
// DELETE /api/v1/accounts/{accountID}/folders/{folder...}
// (docs/api/folders-and-search.md#delete-a-folder).
func handleDeleteFolder(resolve ImapResolver) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		folder := r.PathValue("folder")

		withEngine(w, r, resolve, writeImapError, func(engine imap.Engine) {
			if err := engine.DeleteFolder(r.Context(), folder); err != nil {
				writeImapError(w, r, err)
				return
			}

			w.WriteHeader(http.StatusNoContent)
		})
	}
}

// handleSubscribeFolder implements
// POST /api/v1/accounts/{accountID}/folders/{folder}/subscribe
// (docs/api/folders-and-search.md#subscribe-and-unsubscribe).
func handleSubscribeFolder(resolve ImapResolver) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		folder := r.PathValue("folder")

		withEngine(w, r, resolve, writeImapError, func(engine imap.Engine) {
			if err := engine.SubscribeFolder(r.Context(), folder); err != nil {
				writeImapError(w, r, err)
				return
			}

			w.WriteHeader(http.StatusNoContent)
		})
	}
}

// handleUnsubscribeFolder implements
// POST /api/v1/accounts/{accountID}/folders/{folder}/unsubscribe
// (docs/api/folders-and-search.md#subscribe-and-unsubscribe).
func handleUnsubscribeFolder(resolve ImapResolver) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		folder := r.PathValue("folder")

		withEngine(w, r, resolve, writeImapError, func(engine imap.Engine) {
			if err := engine.UnsubscribeFolder(r.Context(), folder); err != nil {
				writeImapError(w, r, err)
				return
			}

			w.WriteHeader(http.StatusNoContent)
		})
	}
}
