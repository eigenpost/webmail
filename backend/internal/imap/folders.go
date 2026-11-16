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
// delimiters, attributes). Counts (MESSAGES/UNSEEN/UIDVALIDITY) come inline
// in that LIST when the server supports LIST-STATUS; otherwise it issues one
// STATUS command per selectable folder. Folders carrying the \Noselect
// attribute are still included in the returned slice (LIST does not require
// select-ability), but STATUS is not issued against them since \Noselect
// mailboxes are, by definition, not addressable that way; such folders are
// reported with zero-value Exists/Unseen/UIDValidity.
//
// subscriptionKnown reports whether the LIST asked for subscription state
// (RETURN (SUBSCRIBED), only sent to LIST-EXTENDED/IMAP4rev2 servers). When
// false, no folder carries "\Subscribed" and its absence means nothing
// (specs/020 contracts/preferences.md, "Folders reply").
func (s *Session) ListFolders(ctx context.Context) (folders []Folder, subscriptionKnown bool, err error) {
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}

	// With LIST-STATUS (RFC 5819, folded into IMAP4rev2) the counts come
	// back inside the one LIST response instead of one STATUS round trip per
	// folder -- on Gmail that is the difference between one command and a
	// dozen-plus sequential ones on every folder-pane load.
	withStatus := s.listStatusAvailable(ctx)
	listData, subscriptionKnown, err := s.listMailboxes(ctx, withStatus)
	if err != nil {
		return nil, false, fmt.Errorf("imap: list folders: %w", err)
	}

	folders = make([]Folder, 0, len(listData))
	for _, ld := range listData {
		f, noSelect := folderFromListData(ld)

		if !noSelect && ld.Status != nil {
			applyStatus(&f, ld.Status)
		} else if !noSelect {
			var statusData *imap.StatusData
			err := s.runReadCommand(ctx, func(c *imapclient.Client) error {
				data, err := c.Status(ld.Mailbox, &imap.StatusOptions{
					NumMessages: true,
					NumUnseen:   true,
					UIDValidity: true,
					UIDNext:     true,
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
				applyStatus(&f, statusData)
			case isCtxErr(err):
				s.logger().Info("imap: list folders: status canceled", "accountID", s.AccountID, "folder", ld.Mailbox, "error", err)
				return nil, false, fmt.Errorf("imap: list folders: status %q: %w", ld.Mailbox, err)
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
				return nil, false, fmt.Errorf("imap: list folders: status %q: %w", ld.Mailbox, &ErrUnavailable{Err: err})
			}
		}

		folders = append(folders, f)
	}

	s.logger().Debug("imap: listed folders", "accountID", s.AccountID, "count", len(folders), "subscriptionKnown", subscriptionKnown)

	return folders, subscriptionKnown, nil
}

// listMailboxes issues the single LIST behind ListFolders and
// ResolveSpecialFolder: names, delimiters and attributes (including
// \Subscribed and SPECIAL-USE roles where the server supports asking for
// them), plus MESSAGES/UNSEEN/UIDVALIDITY/UIDNEXT when withStatus is set and the
// server supports LIST-STATUS. Resolving a special folder needs no counts,
// so it passes withStatus=false and costs one round trip (specs/009: draft
// autosave resolves Drafts on every save). subscribed reports whether
// RETURN (SUBSCRIBED) was requested, i.e. whether "\Subscribed" in the
// result is meaningful.
func (s *Session) listMailboxes(ctx context.Context, withStatus bool) (listData []*imap.ListData, subscribed bool, err error) {
	// ReturnSubscribed (RFC 5258 LIST-EXTENDED "RETURN (SUBSCRIBED)",
	// research.md §4) surfaces "\Subscribed" in each ListData.Attrs alongside
	// the attributes already collected below, so Folder.Attributes carries
	// subscription state without a second LSUB round trip -- but per
	// Client.List's own doc comment, any non-nil *imap.ListOptions requires
	// LIST-EXTENDED (or IMAP4rev2) support, which not every server
	// advertises (e.g. this project's own dev/test Greenmail instance:
	// CAPABILITY IMAP4rev1 LITERAL+ UIDPLUS SORT IDLE MOVE QUOTA -- no
	// LIST-EXTENDED, discovered live against the dev Greenmail). Same
	// degrade-gracefully pattern as selectOptionsFor/fetchOptionsFor
	// (capabilities.go): request it only when supported; unsupported servers
	// simply don't get "\Subscribed" in Folder.Attributes, rather than every
	// LIST call failing outright.
	//
	// Once a RETURN clause is sent, servers that support SPECIAL-USE may
	// report \Drafts/\Sent/\Trash/... only when RETURN (SPECIAL-USE) is
	// also requested (RFC 6154 §2). Gmail does exactly that: with only
	// RETURN (SUBSCRIBED), "[Gmail]/Drafts", "[Gmail]/Sent Mail" and
	// "[Gmail]/Trash" come back with no role attribute, so
	// ResolveSpecialFolder found none of them (confirmed live, specs/009
	// provider tests, 2026-10-11).
	var listOptions *imap.ListOptions
	if s.listExtendedAvailable(ctx) {
		listOptions = &imap.ListOptions{ReturnSubscribed: true}
		if caps, err := s.Capabilities(ctx); err == nil && hasCapability(caps, "SPECIAL-USE") {
			listOptions.ReturnSpecialUse = true
		}
	}

	if withStatus && listOptions != nil {
		listOptions.ReturnStatus = &imap.StatusOptions{NumMessages: true, NumUnseen: true, UIDValidity: true, UIDNext: true}
	}

	if err := s.runReadCommand(ctx, func(c *imapclient.Client) error {
		data, err := c.List("", "*", listOptions).Collect()
		if err != nil {
			return err
		}
		listData = data
		return nil
	}); err != nil {
		if isCtxErr(err) {
			s.logger().Info("imap: list folders: canceled", "accountID", s.AccountID, "error", err)
			return nil, false, err
		}
		s.logger().Error("imap: list folders: LIST failed", "accountID", s.AccountID, "error", err)
		return nil, false, &ErrUnavailable{Err: err}
	}
	return listData, listOptions != nil && listOptions.ReturnSubscribed, nil
}

// listFolderNames is one LIST mapped to Folders without counts: for
// callers that only need names, delimiters and attributes, so a server
// without LIST-STATUS isn't sent a STATUS per folder (specs/011 B22).
func (s *Session) listFolderNames(ctx context.Context) ([]Folder, error) {
	listData, _, err := s.listMailboxes(ctx, false)
	if err != nil {
		return nil, err
	}
	folders := make([]Folder, 0, len(listData))
	for _, ld := range listData {
		f, _ := folderFromListData(ld)
		folders = append(folders, f)
	}
	return folders, nil
}

// SilentFolders names, from one LIST, the folders whose new mail never
// notifies: Sent, Drafts, Trash and Junk by ResolveSpecialFolder's rules, and
// the folders that only show mail kept in other folders (\All, \Flagged,
// \Important; Gmail's All mail, Starred and Important), which would count
// every arrival twice.
func (s *Session) SilentFolders(ctx context.Context) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	folders, err := s.listFolderNames(ctx)
	if err != nil {
		return nil, fmt.Errorf("imap: silent folders: %w", err)
	}
	var out []string
	for _, kind := range []SpecialFolder{SpecialFolderSent, SpecialFolderDrafts, SpecialFolderTrash, SpecialFolderJunk} {
		if name, err := SpecialFolderIn(folders, kind); err == nil {
			out = append(out, name)
		}
	}
	for _, f := range folders {
		if isCollectionFolder(f.Attributes) {
			out = append(out, f.Name)
		}
	}
	return out, nil
}

// isCollectionFolder reports a folder that only shows mail kept elsewhere.
func isCollectionFolder(attrs []string) bool {
	for _, a := range attrs {
		switch strings.ToLower(a) {
		case `\all`, `\flagged`, `\important`:
			return true
		}
	}
	return false
}

// folderFromListData maps one LIST response entry onto a Folder (without
// counts), reporting whether it carries \Noselect.
func folderFromListData(ld *imap.ListData) (f Folder, noSelect bool) {
	attrs := make([]string, 0, len(ld.Attrs))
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
	return Folder{Name: ld.Mailbox, Delimiter: delim, Attributes: attrs}, noSelect
}

// applyStatus copies STATUS (or LIST-STATUS) counts onto f.
func applyStatus(f *Folder, st *imap.StatusData) {
	f.UIDValidity = st.UIDValidity
	f.UIDNext = uint32(st.UIDNext)
	if st.NumMessages != nil {
		f.Exists = *st.NumMessages
	}
	if st.NumUnseen != nil {
		f.Unseen = *st.NumUnseen
	}
}

// CreateFolder creates a new mailbox, optionally nested under parent.
// Implements Engine.CreateFolder.
// Validation is deliberately minimal (non-empty name, sensible length,
// research.md §4/Clarifications) -- deeper naming rules are left to the
// server; a rejection surfaces as a plain wrapped error (no sentinel type),
// which the API layer maps to 409 conflict.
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
// live LIST (no counts) -- this package models multiple delimiter
// conventions per folder (e.g. "/" vs ".", see folders_test.go's
// "Archive.2024" fixture), so a fixed delimiter cannot be assumed when
// nesting a new folder under an existing one. Falls back
// to "/" when parent isn't found in the current listing, rather than
// failing CreateFolder outright -- consistent with this method's
// "minimal validation, defer to server" contract (Clarifications): the
// server itself will reject a resulting mailbox name it can't create.
func (s *Session) parentDelimiter(ctx context.Context, parent string) (string, error) {
	folders, err := s.listFolderNames(ctx)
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
// value) is true.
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
		return fmt.Errorf("imap: rename folder %q to %q: %w", folder, newName, missingMailboxFailure(folder, err))
	}

	s.logger().Debug("imap: renamed folder", "accountID", s.AccountID, "folder", folder, "newName", newName)
	return nil
}

// DeleteFolder deletes folder. Implements Engine.DeleteFolder
// (contracts/search-folder-engine.go.md): same ErrProtectedFolder guard as
// RenameFolder. Deleting a folder that still contains messages or
// has subfolders is permitted at this layer -- FR-017's warn-before-delete
// requirement is a frontend confirmation-copy concern, not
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
		return fmt.Errorf("imap: delete folder %q: %w", folder, missingMailboxFailure(folder, err))
	}

	s.logger().Debug("imap: deleted folder", "accountID", s.AccountID, "folder", folder)
	return nil
}

// isFolderProtected resolves folder's current Folder value via one live
// LIST (no counts) and reports IsProtectedFolder(f) -- RenameFolder/
// DeleteFolder's shared guard (contracts/search-folder-engine.go.md,
// data-model.md). Folder-name matching is case-insensitive, matching
// IsProtectedFolder's own INBOX/name-fallback comparisons. If folder isn't
// present in the current listing (e.g. it was deleted concurrently, or the
// caller's view is stale), this still checks the given name alone against
// IsProtectedFolder (covers the INBOX/name-fallback cases even without a
// listing match) rather than silently treating an unlisted folder as
// unprotected.
func (s *Session) isFolderProtected(ctx context.Context, folder string) (bool, error) {
	folders, err := s.listFolderNames(ctx)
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
// Engine.SubscribeFolder.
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
		return fmt.Errorf("imap: subscribe folder %q: %w", folder, missingMailboxFailure(folder, err))
	}

	s.logger().Debug("imap: subscribed folder", "accountID", s.AccountID, "folder", folder)
	return nil
}

// UnsubscribeFolder marks folder as unsubscribed. Implements
// Engine.UnsubscribeFolder.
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
		return fmt.Errorf("imap: unsubscribe folder %q: %w", folder, missingMailboxFailure(folder, err))
	}

	s.logger().Debug("imap: unsubscribed folder", "accountID", s.AccountID, "folder", folder)
	return nil
}
