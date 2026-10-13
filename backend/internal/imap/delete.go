package imap

import (
	"context"
	"fmt"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

// PermanentDelete permanently removes one message that is already in the
// account's Trash folder. Implements Engine.PermanentDelete
// (contracts/engine.go.md, research.md §7, Clarifications: permanent delete
// is only available for messages already in Trash -- every other folder's
// delete still just moves to Trash, via the existing Move method). Trash is
// resolved internally via ResolveSpecialFolder -- this method takes no
// folder argument, so it cannot be used to hard-delete from any other
// folder. Returns ErrUnsupported if Trash cannot be resolved (mirrors
// ResolveSpecialFolder's own contract), and ErrUnsupported{"UIDPLUS"} on a
// server without UIDPLUS: the message is then left flagged \Deleted but not
// expunged, since a plain EXPUNGE would also remove anything else flagged
// \Deleted in Trash (hardDeleteUIDPlusOnly, specs/011 research.md R1).
func (s *Session) PermanentDelete(ctx context.Context, uid, uidValidity uint32) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	trash, err := s.selectTrash(ctx, "permanent delete", uidValidity)
	if err != nil {
		return err
	}

	var uidSet imap.UIDSet
	uidSet.AddNum(imap.UID(uid))

	if err := s.hardDeleteUIDPlusOnly(ctx, trash, uidSet); err != nil {
		return fmt.Errorf("imap: permanent delete: uid %d in %q: %w", uid, trash, err)
	}

	s.logger().Debug("imap: permanently deleted message", "accountID", s.AccountID, "folder", trash, "uid", uid)
	return nil
}

// EmptyTrash permanently removes every message currently in the account's
// Trash folder. Implements Engine.EmptyTrash (contracts/engine.go.md,
// research.md §7). Same Trash-only scoping as PermanentDelete -- reuses its
// Trash-resolution/select path (selectTrash), then acts on every UID
// currently in Trash (a live UID SEARCH ALL against the now-selected
// folder, not a cached listing). A Trash folder that is already empty is a
// no-op success, not an error. Like PermanentDelete it needs UIDPLUS and
// returns ErrUnsupported{"UIDPLUS"} without it.
func (s *Session) EmptyTrash(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	trash, err := s.selectTrash(ctx, "empty trash", 0)
	if err != nil {
		return err
	}

	uids, err := s.allUIDsInSelectedFolder(ctx, trash)
	if err != nil {
		return fmt.Errorf("imap: empty trash: %w", err)
	}
	if len(uids) == 0 {
		s.logger().Debug("imap: empty trash: already empty", "accountID", s.AccountID, "folder", trash)
		return nil
	}

	var uidSet imap.UIDSet
	for _, uid := range uids {
		uidSet.AddNum(imap.UID(uid))
	}

	if err := s.hardDeleteUIDPlusOnly(ctx, trash, uidSet); err != nil {
		return fmt.Errorf("imap: empty trash: %q: %w", trash, err)
	}

	s.logger().Debug("imap: emptied trash", "accountID", s.AccountID, "folder", trash, "count", len(uids))
	return nil
}

// selectTrash resolves the account's Trash folder (ResolveSpecialFolder) and
// SELECTs it, the shared first step of both PermanentDelete and EmptyTrash
// (research.md §7). op names the calling operation for error-wrapping
// context ("permanent delete" / "empty trash"). A non-zero uidValidity is
// checked against Trash's (selectForAction).
func (s *Session) selectTrash(ctx context.Context, op string, uidValidity uint32) (string, error) {
	trash, err := s.ResolveSpecialFolder(ctx, SpecialFolderTrash)
	if err != nil {
		return "", fmt.Errorf("imap: %s: %w", op, err)
	}

	selectErr, staleErr := s.selectForAction(ctx, trash, uidValidity)
	if selectErr != nil {
		if !isCtxErr(selectErr) {
			s.logger().Error("imap: "+op+": select failed", "accountID", s.AccountID, "folder", trash, "error", selectErr)
		}
		return "", fmt.Errorf("imap: %s: select %q: %w", op, trash, selectErr)
	}
	if staleErr != nil {
		return "", fmt.Errorf("imap: %s: %q: %w", op, trash, staleErr)
	}

	return trash, nil
}

// allUIDsInSelectedFolder issues a live UID SEARCH ALL against the currently
// selected mailbox (folder is used only for error/log context; the caller
// must already have SELECTed it via selectTrash) and returns every matched
// UID, for EmptyTrash's "every UID currently in Trash" target set.
func (s *Session) allUIDsInSelectedFolder(ctx context.Context, folder string) ([]uint32, error) {
	var searchData *imap.SearchData
	err := s.runCommand(ctx, func(c *imapclient.Client) error {
		data, err := c.UIDSearch(&imap.SearchCriteria{}, nil).Wait()
		if err != nil {
			return err
		}
		searchData = data
		return nil
	})
	if err != nil {
		if isCtxErr(err) {
			s.logger().Info("imap: search all: canceled", "accountID", s.AccountID, "folder", folder, "error", err)
			return nil, err
		}
		s.logger().Error("imap: search all: SEARCH failed", "accountID", s.AccountID, "folder", folder, "error", err)
		return nil, fmt.Errorf("search %q: %w", folder, &ErrUnavailable{Err: err})
	}

	matched := searchData.AllUIDs()
	uids := make([]uint32, len(matched))
	for i, u := range matched {
		uids[i] = uint32(u)
	}
	return uids, nil
}

// hardDeleteUIDPlusOnly flags uidSet \Deleted in the currently selected
// folder and, only when the server advertises UIDPLUS, removes exactly those
// UIDs with UID EXPUNGE (specs/009-drafts-backend research.md §4). It never
// falls back to a plain EXPUNGE, which would also remove every message
// another client flagged \Deleted in the same folder; this is the only
// hard-delete path (Drafts, Trash, and the move fallback; specs/011
// research.md R1). Without UIDPLUS the messages are left flagged
// \Deleted (most clients hide them; the next EXPUNGE by any client removes
// them) and ErrUnsupported{Capability: "UIDPLUS"} is returned.
func (s *Session) hardDeleteUIDPlusOnly(ctx context.Context, folder string, uidSet imap.UIDSet) error {
	// STORE and UID EXPUNGE must not be pipelined: RFC 3501 §5.5 lets a
	// server run commands sent without waiting concurrently, and Stalwart
	// then expunged before the \Deleted flag landed, leaving the message
	// (specs/010 T038, seen 2026-10-11).
	if err := s.storeFlags(ctx, uidSet, imap.StoreFlagsAdd, []string{string(imap.FlagDeleted)}); err != nil {
		return fmt.Errorf("store %s flag: %w", imap.FlagDeleted, err)
	}

	caps, capErr := s.Capabilities(ctx)
	if capErr != nil || !hasCapability(caps, "UIDPLUS") {
		s.logger().Warn("imap: hard delete: server lacks UIDPLUS; message left \\Deleted", "accountID", s.AccountID, "folder", folder)
		return &ErrUnsupported{Capability: "UIDPLUS"}
	}

	err := s.runCommand(ctx, func(c *imapclient.Client) error {
		_, err := c.UIDExpunge(uidSet).Collect()
		return err
	})
	if err != nil {
		if isCtxErr(err) {
			s.logger().Info("imap: hard delete: UID EXPUNGE canceled", "accountID", s.AccountID, "folder", folder, "error", err)
			return err
		}
		s.logger().Error("imap: hard delete: UID EXPUNGE failed", "accountID", s.AccountID, "folder", folder, "error", err)
		return fmt.Errorf("uid expunge: %w", &ErrUnavailable{Err: err})
	}
	return nil
}
