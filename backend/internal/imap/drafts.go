package imap

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

// createdSpecialFolderNames is the top-level folder EnsureSpecialFolder
// creates for a role that doesn't resolve: saving a draft or sending needs
// Drafts or Sent, and archiving, deleting or reporting spam on an account
// without that folder makes it, as mail apps do.
var createdSpecialFolderNames = map[SpecialFolder]string{
	SpecialFolderDrafts:  "Drafts",
	SpecialFolderSent:    "Sent",
	SpecialFolderArchive: "Archive",
	SpecialFolderTrash:   "Trash",
	SpecialFolderJunk:    "Junk",
}

// specialUseAttrs marks a created folder for other mail apps where the server
// takes it (CREATE-SPECIAL-USE, RFC 6154); the name alone is recognized here.
var specialUseAttrs = map[SpecialFolder]imap.MailboxAttr{
	SpecialFolderDrafts:  imap.MailboxAttrDrafts,
	SpecialFolderSent:    imap.MailboxAttrSent,
	SpecialFolderArchive: imap.MailboxAttrArchive,
	SpecialFolderTrash:   imap.MailboxAttrTrash,
	SpecialFolderJunk:    imap.MailboxAttrJunk,
}

// draftFlags are the flags every stored draft carries.
var draftFlags = []imap.Flag{imap.FlagDraft, imap.FlagSeen}

// EnsureSpecialFolder resolves kind and creates the folder when it doesn't
// resolve. Implements Engine.EnsureSpecialFolder.
func (s *Session) EnsureSpecialFolder(ctx context.Context, kind SpecialFolder) (string, error) {
	if name, ok := s.cachedSpecialFolder(kind); ok {
		return name, nil
	}
	folder, err := s.ResolveSpecialFolder(ctx, kind)
	if err == nil {
		s.cacheSpecialFolder(kind, folder)
		return folder, nil
	}

	var unsupported *ErrUnsupported
	name, creatable := createdSpecialFolderNames[kind]
	if !creatable || !errors.As(err, &unsupported) {
		return "", err
	}

	if err := s.createSpecialFolder(ctx, name, specialUseAttrs[kind]); err != nil {
		return "", fmt.Errorf("imap: ensure special folder %q: %w", kind, err)
	}
	s.logger().Info("imap: created missing special folder", "accountID", s.AccountID, "kind", string(kind), "folder", name)
	s.cacheSpecialFolder(kind, name)
	return name, nil
}

// createSpecialFolder creates the top-level folder name, marked with attr when
// the server has CREATE-SPECIAL-USE, else a plain CREATE.
func (s *Session) createSpecialFolder(ctx context.Context, name string, attr imap.MailboxAttr) error {
	caps, err := s.Capabilities(ctx)
	if err != nil {
		return err
	}
	if attr == "" || !hasCapability(caps, "CREATE-SPECIAL-USE") {
		return s.CreateFolder(ctx, "", name)
	}
	if err := s.runCommand(ctx, func(c *imapclient.Client) error {
		return c.Create(name, &imap.CreateOptions{SpecialUse: []imap.MailboxAttr{attr}}).Wait()
	}); err != nil {
		if !isCtxErr(err) {
			s.logger().Error("imap: create special folder: CREATE failed", "accountID", s.AccountID, "mailbox", name, "error", err)
		}
		return fmt.Errorf("imap: create folder %q: %w", name, err)
	}
	return nil
}

// cachedSpecialFolder returns the name EnsureSpecialFolder found for kind
// earlier on this connection.
func (s *Session) cachedSpecialFolder(kind SpecialFolder) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	name, ok := s.specialNames[kind]
	return name, ok
}

func (s *Session) cacheSpecialFolder(kind SpecialFolder, name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.specialNames == nil {
		s.specialNames = make(map[SpecialFolder]string)
	}
	s.specialNames[kind] = name
}

func (s *Session) forgetSpecialFolder(kind SpecialFolder) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.specialNames, kind)
}

// SaveDraft stores raw as a new draft. Implements Engine.SaveDraft.
func (s *Session) SaveDraft(ctx context.Context, raw []byte, messageID string) (string, uint32, error) {
	folder, err := s.EnsureSpecialFolder(ctx, SpecialFolderDrafts)
	if err != nil {
		return "", 0, fmt.Errorf("imap: save draft: %w", err)
	}

	uid, err := s.appendMessage(ctx, folder, raw, draftFlags, messageID)
	if err != nil {
		return "", 0, fmt.Errorf("imap: save draft: %w", err)
	}

	s.logger().Debug("imap: saved draft", "accountID", s.AccountID, "folder", folder, "uid", uid)
	return folder, uid, nil
}

// ReplaceDraft replaces draft oldUID with raw: check, append, then remove
// (specs/009-drafts-backend research.md §4). The check comes first so a
// stale UID never appends a duplicate; the append comes before the removal
// so a failed save never destroys the previous copy. Implements
// Engine.ReplaceDraft.
func (s *Session) ReplaceDraft(ctx context.Context, oldUID uint32, raw []byte, messageID string) (string, uint32, bool, error) {
	folder, err := s.selectDrafts(ctx, "replace draft")
	if err != nil {
		return "", 0, false, err
	}

	oldFlags, err := s.requireDraft(ctx, folder, oldUID)
	if err != nil {
		return "", 0, false, fmt.Errorf("imap: replace draft: %w", err)
	}

	newUID, err := s.appendMessage(ctx, folder, raw, draftFlags, messageID)
	if err != nil {
		return "", 0, false, fmt.Errorf("imap: replace draft: %w", err)
	}

	// Drafts is still selected: APPEND doesn't change the selection, and
	// appendMessage's Message-ID fallback selects this same folder.
	//
	// The new version is saved, so a removal failure (including ctx
	// cancellation) is reported as oldRemoved=false, never as an error that
	// would make the caller think the save itself failed.
	if err := s.removeDraft(ctx, folder, oldUID, oldFlags); err != nil {
		s.logger().Warn("imap: replace draft: new version saved but previous copy not removed", "accountID", s.AccountID, "folder", folder, "oldUID", oldUID, "newUID", newUID, "error", err)
		return folder, newUID, false, nil
	}

	s.logger().Debug("imap: replaced draft", "accountID", s.AccountID, "folder", folder, "oldUID", oldUID, "newUID", newUID)
	return folder, newUID, true, nil
}

// DeleteDraft permanently removes uid from Drafts. Implements
// Engine.DeleteDraft.
func (s *Session) DeleteDraft(ctx context.Context, uid uint32) error {
	folder, err := s.selectDrafts(ctx, "delete draft")
	if err != nil {
		return err
	}

	exists, flags, err := s.uidFlags(ctx, folder, uid)
	if err != nil {
		return fmt.Errorf("imap: delete draft: %w", err)
	}
	if !exists {
		return fmt.Errorf("imap: delete draft: %w", &ErrNotFound{Folder: folder, UID: uid})
	}

	if err := s.removeDraft(ctx, folder, uid, flags); err != nil {
		return fmt.Errorf("imap: delete draft: uid %d in %q: %w", uid, folder, err)
	}

	s.logger().Debug("imap: deleted draft", "accountID", s.AccountID, "folder", folder, "uid", uid)
	return nil
}

// selectDrafts resolves (creating if needed) and SELECTs the Drafts folder,
// mirroring delete.go's selectTrash. op is used only for error context.
func (s *Session) selectDrafts(ctx context.Context, op string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}

	_, cached := s.cachedSpecialFolder(SpecialFolderDrafts)
	folder, err := s.EnsureSpecialFolder(ctx, SpecialFolderDrafts)
	if err != nil {
		return "", fmt.Errorf("imap: %s: %w", op, err)
	}
	_, err = s.selectFolder(ctx, folder)
	if err != nil && cached && !isCtxErr(err) && s.Usable() {
		// The cached name may be stale (Drafts renamed or deleted since):
		// resolve it again once.
		s.forgetSpecialFolder(SpecialFolderDrafts)
		if folder, err = s.EnsureSpecialFolder(ctx, SpecialFolderDrafts); err != nil {
			return "", fmt.Errorf("imap: %s: %w", op, err)
		}
		_, err = s.selectFolder(ctx, folder)
	}
	if err != nil {
		return "", fmt.Errorf("imap: %s: select %q: %w", op, folder, err)
	}
	return folder, nil
}

// requireDraft returns ErrDraftGone unless uid exists in the selected folder
// and carries \Draft.
func (s *Session) requireDraft(ctx context.Context, folder string, uid uint32) ([]imap.Flag, error) {
	exists, flags, err := s.uidFlags(ctx, folder, uid)
	if err != nil {
		return nil, err
	}
	if !exists || !hasFlag(flags, imap.FlagDraft) {
		return nil, &ErrDraftGone{UID: uid}
	}
	return flags, nil
}

// hasFlag reports whether flags holds want, case-insensitively.
func hasFlag(flags []imap.Flag, want imap.Flag) bool {
	for _, f := range flags {
		if strings.EqualFold(string(f), string(want)) {
			return true
		}
	}
	return false
}

// removeDraft permanently removes draft uid, whose current flags are flags,
// from the selected Drafts folder. A starred draft is unstarred first:
// Gmail leaves a \Flagged draft in Drafts after UID EXPUNGE while reporting
// success (seen 2026-10-11), and the star means nothing on a message about
// to be deleted.
func (s *Session) removeDraft(ctx context.Context, folder string, uid uint32, flags []imap.Flag) error {
	var uidSet imap.UIDSet
	uidSet.AddNum(imap.UID(uid))
	if hasFlag(flags, imap.FlagFlagged) {
		if err := s.storeFlags(ctx, uidSet, imap.StoreFlagsDel, []string{string(imap.FlagFlagged)}); err != nil {
			return fmt.Errorf("unstar: %w", err)
		}
	}
	return s.hardDeleteUIDPlusOnly(ctx, folder, uidSet)
}

// uidFlags fetches uid's flags from the currently selected folder. exists is
// false when the server returned no data for uid (it was expunged or never
// existed) -- a UID FETCH for a missing UID is not an error in IMAP.
func (s *Session) uidFlags(ctx context.Context, folder string, uid uint32) (exists bool, flags []imap.Flag, err error) {
	var uidSet imap.UIDSet
	uidSet.AddNum(imap.UID(uid))

	var bufs []*imapclient.FetchMessageBuffer
	err = s.runReadCommand(ctx, func(c *imapclient.Client) error {
		b, err := c.Fetch(uidSet, &imap.FetchOptions{UID: true, Flags: true}).Collect()
		if err != nil {
			return err
		}
		bufs = b
		return nil
	})
	if err != nil {
		if isCtxErr(err) {
			return false, nil, err
		}
		s.logger().Error("imap: fetch flags: FETCH failed", "accountID", s.AccountID, "folder", folder, "uid", uid, "error", err)
		return false, nil, &ErrUnavailable{Err: err}
	}

	for _, b := range bufs {
		if uint32(b.UID) == uid {
			return true, b.Flags, nil
		}
	}
	return false, nil, nil
}
