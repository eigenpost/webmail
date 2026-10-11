package imap

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

// maxFolderNameLength is the "sensible length" cap CreateFolder enforces
// client-side (research.md §4, Clarifications: "minimal validation only ...
// deeper naming rules are left to the server"). 255 matches the maximum
// mailbox-name length this project's API layer also enforces before ever
// calling CreateFolder (contracts/search-folder-api.md's 400 bad_request
// case) -- kept here too so CreateFolder is safe to call directly without
// depending on that handler-layer check.
const maxFolderNameLength = 255

// ListFolders returns the full folder list for the connected account. Per
// contracts/engine.go.md, this issues a live LIST (and, for selectable
// folders, a follow-up STATUS) round trip to the server on every call; it
// never serves a cached result.
//
// It issues one LIST command to discover the folder hierarchy (names,
// delimiters, attributes), then one STATUS command per selectable folder to
// fetch MESSAGES/UNSEEN/UIDVALIDITY. Folders carrying the \Noselect
// attribute are still included in the returned slice (LIST does not require
// select-ability), but STATUS is not issued against them since \Noselect
// mailboxes are, by definition, not addressable that way; such folders are
// reported with zero-value Exists/Unseen/UIDValidity.
func (s *Session) ListFolders(ctx context.Context) ([]Folder, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	// ReturnSubscribed (RFC 5258 LIST-EXTENDED "RETURN (SUBSCRIBED)",
	// research.md §4) surfaces "\Subscribed" in each ListData.Attrs alongside
	// the attributes already collected below, so Folder.Attributes carries
	// subscription state without a second LSUB round trip -- but per
	// Client.List's own doc comment, any non-nil *imap.ListOptions requires
	// LIST-EXTENDED (or IMAP4rev2) support, which not every server
	// advertises (e.g. this project's own dev/test Greenmail instance:
	// CAPABILITY IMAP4rev1 LITERAL+ UIDPLUS SORT IDLE MOVE QUOTA -- no
	// LIST-EXTENDED, discovered live against docker-compose.dev.yml). Same
	// degrade-gracefully pattern as selectOptionsFor/fetchOptionsFor
	// (capabilities.go): request it only when supported; unsupported servers
	// simply don't get "\Subscribed" in Folder.Attributes, rather than every
	// LIST call failing outright.
	var listOptions *imap.ListOptions
	if s.listExtendedAvailable(ctx) {
		listOptions = &imap.ListOptions{ReturnSubscribed: true}
	}

	var listData []*imap.ListData
	if err := s.runCommand(ctx, func(c *imapclient.Client) error {
		data, err := c.List("", "*", listOptions).Collect()
		if err != nil {
			return err
		}
		listData = data
		return nil
	}); err != nil {
		if isCtxErr(err) {
			s.logger().Info("imap: list folders: canceled", "accountID", s.AccountID, "error", err)
			return nil, fmt.Errorf("imap: list folders: %w", err)
		}
		s.logger().Error("imap: list folders: LIST failed", "accountID", s.AccountID, "error", err)
		return nil, fmt.Errorf("imap: list folders: %w", &ErrUnavailable{Err: err})
	}

	folders := make([]Folder, 0, len(listData))
	for _, ld := range listData {
		attrs := make([]string, 0, len(ld.Attrs))
		noSelect := false
		for _, a := range ld.Attrs {
			attrs = append(attrs, string(a))
			if a == imap.MailboxAttrNoSelect {
				noSelect = true
			}
		}

		delim := ""
		if ld.Delim != 0 {
			delim = string(ld.Delim)
		}

		f := Folder{
			Name:       ld.Mailbox,
			Delimiter:  delim,
			Attributes: attrs,
		}

		if !noSelect {
			var statusData *imap.StatusData
			err := s.runCommand(ctx, func(c *imapclient.Client) error {
				data, err := c.Status(ld.Mailbox, &imap.StatusOptions{
					NumMessages: true,
					NumUnseen:   true,
					UIDValidity: true,
				}).Wait()
				if err != nil {
					return err
				}
				statusData = data
				return nil
			})

			var imapErr *imap.Error
			switch {
			case err == nil:
				f.UIDValidity = statusData.UIDValidity
				if statusData.NumMessages != nil {
					f.Exists = *statusData.NumMessages
				}
				if statusData.NumUnseen != nil {
					f.Unseen = *statusData.NumUnseen
				}
			case isCtxErr(err):
				s.logger().Info("imap: list folders: status canceled", "accountID", s.AccountID, "folder", ld.Mailbox, "error", err)
				return nil, fmt.Errorf("imap: list folders: status %q: %w", ld.Mailbox, err)
			case errors.As(err, &imapErr) && imapErr.Code == imap.ResponseCodeNonExistent:
				// Observed live against Gmail: its "[Gmail]" namespace
				// container (parent of "[Gmail]/All Mail",
				// "[Gmail]/Sent Mail", etc.) comes back from LIST without
				// a \Noselect attribute, yet STATUS on it fails NONEXISTENT
				// -- LIST's attributes can't be trusted alone to predict
				// whether a mailbox is actually selectable. Treat this the
				// same as a \Noselect folder (skip enrichment, keep it in
				// the result) rather than failing every other folder in
				// the account along with it.
				s.logger().Info("imap: list folders: status reports non-existent; treating as non-selectable", "accountID", s.AccountID, "folder", ld.Mailbox, "error", err)
				f.Attributes = append(f.Attributes, string(imap.MailboxAttrNoSelect))
			default:
				s.logger().Error("imap: list folders: STATUS failed", "accountID", s.AccountID, "folder", ld.Mailbox, "error", err)
				return nil, fmt.Errorf("imap: list folders: status %q: %w", ld.Mailbox, &ErrUnavailable{Err: err})
			}
		}

		folders = append(folders, f)
	}

	s.logger().Debug("imap: listed folders", "accountID", s.AccountID, "count", len(folders))

	return folders, nil
}

// CreateFolder creates a new mailbox, optionally nested under parent.
// Implements Engine.CreateFolder (contracts/search-folder-engine.go.md).
// Validation is deliberately minimal (non-empty name, sensible length,
// research.md §4/Clarifications) -- deeper naming rules are left to the
// server; a rejection surfaces as a plain wrapped error (no sentinel type),
// which the API layer maps to 409 conflict rather than writeImapError's
// shared 404 default (contracts/search-folder-api.md).
func (s *Session) CreateFolder(ctx context.Context, parent, name string) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("imap: create folder: name must not be empty")
	}
	if len(name) > maxFolderNameLength {
		return fmt.Errorf("imap: create folder: name %q exceeds maximum length %d", name, maxFolderNameLength)
	}

	mailbox := name
	if parent != "" {
		delim, err := s.parentDelimiter(ctx, parent)
		if err != nil {
			return fmt.Errorf("imap: create folder: resolve parent %q delimiter: %w", parent, err)
		}
		mailbox = parent + delim + name
	}

	if err := s.runCommand(ctx, func(c *imapclient.Client) error {
		return c.Create(mailbox, nil).Wait()
	}); err != nil {
		if isCtxErr(err) {
			s.logger().Info("imap: create folder: canceled", "accountID", s.AccountID, "mailbox", mailbox, "error", err)
			return fmt.Errorf("imap: create folder: %w", err)
		}
		s.logger().Error("imap: create folder: CREATE failed", "accountID", s.AccountID, "mailbox", mailbox, "error", err)
		return fmt.Errorf("imap: create folder %q: %w", mailbox, err)
	}

	s.logger().Debug("imap: created folder", "accountID", s.AccountID, "mailbox", mailbox)
	return nil
}

// parentDelimiter resolves the hierarchy delimiter reported for parent via a
// live ListFolders call -- this package models multiple delimiter
// conventions per folder (e.g. "/" vs ".", see folders_test.go's
// "Archive.2024" fixture), so a fixed delimiter cannot be assumed when
// nesting a new folder under an existing one (research.md §4). Falls back
// to "/" when parent isn't found in the current listing, rather than
// failing CreateFolder outright -- consistent with this method's
// "minimal validation, defer to server" contract (Clarifications): the
// server itself will reject a resulting mailbox name it can't create.
func (s *Session) parentDelimiter(ctx context.Context, parent string) (string, error) {
	folders, err := s.ListFolders(ctx)
	if err != nil {
		return "", err
	}
	for _, f := range folders {
		if f.Name == parent {
			if f.Delimiter != "" {
				return f.Delimiter, nil
			}
			break
		}
	}
	return "/", nil
}

// RenameFolder renames folder to newName. Implements Engine.RenameFolder
// (contracts/search-folder-engine.go.md): returns ErrProtectedFolder without
// issuing any IMAP command when IsProtectedFolder(folder's current Folder
// value) is true (FR-008).
func (s *Session) RenameFolder(ctx context.Context, folder, newName string) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	protected, err := s.isFolderProtected(ctx, folder)
	if err != nil {
		return fmt.Errorf("imap: rename folder: %w", err)
	}
	if protected {
		return fmt.Errorf("imap: rename folder: %w", &ErrProtectedFolder{Folder: folder})
	}

	if err := s.runCommand(ctx, func(c *imapclient.Client) error {
		return c.Rename(folder, newName, nil).Wait()
	}); err != nil {
		if isCtxErr(err) {
			s.logger().Info("imap: rename folder: canceled", "accountID", s.AccountID, "folder", folder, "error", err)
			return fmt.Errorf("imap: rename folder: %w", err)
		}
		s.logger().Error("imap: rename folder: RENAME failed", "accountID", s.AccountID, "folder", folder, "newName", newName, "error", err)
		return fmt.Errorf("imap: rename folder %q to %q: %w", folder, newName, err)
	}

	s.logger().Debug("imap: renamed folder", "accountID", s.AccountID, "folder", folder, "newName", newName)
	return nil
}

// DeleteFolder deletes folder. Implements Engine.DeleteFolder
// (contracts/search-folder-engine.go.md): same ErrProtectedFolder guard as
// RenameFolder (FR-008). Deleting a folder that still contains messages or
// has subfolders is permitted at this layer -- FR-017's warn-before-delete
// requirement is a frontend confirmation-copy concern (research.md §9), not
// an engine-level restriction.
func (s *Session) DeleteFolder(ctx context.Context, folder string) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	protected, err := s.isFolderProtected(ctx, folder)
	if err != nil {
		return fmt.Errorf("imap: delete folder: %w", err)
	}
	if protected {
		return fmt.Errorf("imap: delete folder: %w", &ErrProtectedFolder{Folder: folder})
	}

	if err := s.runCommand(ctx, func(c *imapclient.Client) error {
		return c.Delete(folder).Wait()
	}); err != nil {
		if isCtxErr(err) {
			s.logger().Info("imap: delete folder: canceled", "accountID", s.AccountID, "folder", folder, "error", err)
			return fmt.Errorf("imap: delete folder: %w", err)
		}
		s.logger().Error("imap: delete folder: DELETE failed", "accountID", s.AccountID, "folder", folder, "error", err)
		return fmt.Errorf("imap: delete folder %q: %w", folder, err)
	}

	s.logger().Debug("imap: deleted folder", "accountID", s.AccountID, "folder", folder)
	return nil
}

// isFolderProtected resolves folder's current Folder value via a live
// ListFolders call and reports IsProtectedFolder(f) -- RenameFolder/
// DeleteFolder's shared guard (contracts/search-folder-engine.go.md,
// data-model.md). Folder-name matching is case-insensitive, matching
// IsProtectedFolder's own INBOX/name-fallback comparisons. If folder isn't
// present in the current listing (e.g. it was deleted concurrently, or the
// caller's view is stale), this still checks the given name alone against
// IsProtectedFolder (covers the INBOX/name-fallback cases even without a
// listing match) rather than silently treating an unlisted folder as
// unprotected.
func (s *Session) isFolderProtected(ctx context.Context, folder string) (bool, error) {
	folders, err := s.ListFolders(ctx)
	if err != nil {
		return false, err
	}
	for _, f := range folders {
		if strings.EqualFold(f.Name, folder) {
			return IsProtectedFolder(f), nil
		}
	}
	return IsProtectedFolder(Folder{Name: folder}), nil
}

// SubscribeFolder marks folder as subscribed. Implements
// Engine.SubscribeFolder (contracts/search-folder-engine.go.md, FR-009).
func (s *Session) SubscribeFolder(ctx context.Context, folder string) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	if err := s.runCommand(ctx, func(c *imapclient.Client) error {
		return c.Subscribe(folder).Wait()
	}); err != nil {
		if isCtxErr(err) {
			s.logger().Info("imap: subscribe folder: canceled", "accountID", s.AccountID, "folder", folder, "error", err)
			return fmt.Errorf("imap: subscribe folder: %w", err)
		}
		s.logger().Error("imap: subscribe folder: SUBSCRIBE failed", "accountID", s.AccountID, "folder", folder, "error", err)
		return fmt.Errorf("imap: subscribe folder %q: %w", folder, err)
	}

	s.logger().Debug("imap: subscribed folder", "accountID", s.AccountID, "folder", folder)
	return nil
}

// UnsubscribeFolder marks folder as unsubscribed. Implements
// Engine.UnsubscribeFolder (contracts/search-folder-engine.go.md, FR-009).
func (s *Session) UnsubscribeFolder(ctx context.Context, folder string) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	if err := s.runCommand(ctx, func(c *imapclient.Client) error {
		return c.Unsubscribe(folder).Wait()
	}); err != nil {
		if isCtxErr(err) {
			s.logger().Info("imap: unsubscribe folder: canceled", "accountID", s.AccountID, "folder", folder, "error", err)
			return fmt.Errorf("imap: unsubscribe folder: %w", err)
		}
		s.logger().Error("imap: unsubscribe folder: UNSUBSCRIBE failed", "accountID", s.AccountID, "folder", folder, "error", err)
		return fmt.Errorf("imap: unsubscribe folder %q: %w", folder, err)
	}

	s.logger().Debug("imap: unsubscribed folder", "accountID", s.AccountID, "folder", folder)
	return nil
}
