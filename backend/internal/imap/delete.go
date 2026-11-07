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

// DeleteAll removes every message of folder whose UID is below uidNext.
// Implements Engine.DeleteAll (specs/023 research.md R4, contracts/
// essentials.md §3):
//
//  1. one LIST resolves Trash and Junk;
//  2. a fresh SELECT checks uidValidity (ErrUIDValidityChanged, nothing
//     sent);
//  3. one UID SEARCH over 1:uidNext-1 counts the messages (RETURN (COUNT)
//     where ESEARCH or IMAP4rev2 allows), so mail that arrived after the
//     person confirmed is never touched and the folder is never fetched;
//  4. in Trash or Junk, or when the account has no Trash, the range is
//     removed permanently (hardDeleteUIDPlusOnly); elsewhere one UID MOVE
//     (moveUIDs) takes it to Trash.
//
// The result names which of the two happened, even when Count is 0.
func (s *Session) DeleteAll(ctx context.Context, folder string, uidValidity, uidNext uint32) (DeleteAllResult, error) {
	if err := ctx.Err(); err != nil {
		return DeleteAllResult{}, err
	}

	folders, err := s.listFolderNames(ctx)
	if err != nil {
		return DeleteAllResult{}, fmt.Errorf("imap: delete all: %w", err)
	}
	trash, trashErr := SpecialFolderIn(folders, SpecialFolderTrash)
	junk, junkErr := SpecialFolderIn(folders, SpecialFolderJunk)
	permanent := trashErr != nil || folder == trash || (junkErr == nil && folder == junk)
	out := DeleteAllResult{Result: DeleteAllMoved}
	if permanent {
		out.Result = DeleteAllDeleted
	}

	selectErr, staleErr := s.selectForAction(ctx, folder, uidValidity)
	if selectErr != nil {
		if !isCtxErr(selectErr) {
			s.logger().Error("imap: delete all: select failed", "accountID", s.AccountID, "folder", folder, "error", selectErr)
		}
		return DeleteAllResult{}, fmt.Errorf("imap: delete all: select %q: %w", folder, selectErr)
	}
	if staleErr != nil {
		return DeleteAllResult{}, fmt.Errorf("imap: delete all: %q: %w", folder, staleErr)
	}

	if uidNext <= 1 {
		return out, nil
	}
	var uidSet imap.UIDSet
	uidSet.AddRange(1, imap.UID(uidNext-1))

	count, err := s.countUIDs(ctx, folder, uidSet)
	if err != nil {
		return DeleteAllResult{}, fmt.Errorf("imap: delete all: %w", err)
	}
	if count == 0 {
		return out, nil
	}

	if permanent {
		if err := s.hardDeleteUIDPlusOnly(ctx, folder, uidSet); err != nil {
			return DeleteAllResult{}, fmt.Errorf("imap: delete all: %q: %w", folder, err)
		}
	} else {
		data, err := s.moveUIDs(ctx, folder, uidSet, trash)
		if err != nil {
			if isCtxErr(err) {
				s.logger().Info("imap: delete all: move canceled", "accountID", s.AccountID, "error", err)
			} else {
				s.logger().Error("imap: delete all: move failed", "accountID", s.AccountID, "folder", folder, "destFolder", trash, "error", err)
			}
			return DeleteAllResult{}, fmt.Errorf("imap: delete all: %q to %q: %w", folder, trash, missingMailboxFailure(trash, err))
		}
		out.Moved = movedUIDsFromMoveData(trash, data)
	}

	out.Count = count
	s.logger().Debug("imap: deleted all", "accountID", s.AccountID, "folder", folder, "count", count, "result", out.Result)
	return out, nil
}

// movedUIDsFromMoveData is where a move to folder put the messages, from
// the COPYUID data in data; nil when the server reported none.
func movedUIDsFromMoveData(folder string, data *imapclient.MoveData) *MovedUIDs {
	if data == nil || data.DestUIDs == nil || data.UIDValidity == 0 {
		return nil
	}
	uidSet, isUIDSet := data.DestUIDs.(imap.UIDSet)
	if !isUIDSet || len(uidSet) == 0 {
		return nil
	}
	moved := &MovedUIDs{Folder: folder, UIDValidity: data.UIDValidity}
	for _, r := range uidSet {
		if r.Start == 0 || r.Stop == 0 {
			return nil // "*" has no place in a COPYUID set
		}
		first, last := r.Start, r.Stop
		if first > last {
			first, last = last, first
		}
		moved.UIDs = append(moved.UIDs, UIDRange{First: uint32(first), Last: uint32(last)})
	}
	return moved
}

// MoveUIDs moves uids of folder to destFolder with one UID MOVE.
// Implements Engine.MoveUIDs (specs/023 contracts/essentials.md §3).
func (s *Session) MoveUIDs(ctx context.Context, folder string, uidValidity uint32, uids []UIDRange, destFolder string) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	selectErr, staleErr := s.selectForAction(ctx, folder, uidValidity)
	if selectErr != nil {
		if !isCtxErr(selectErr) {
			s.logger().Error("imap: move uids: select failed", "accountID", s.AccountID, "folder", folder, "error", selectErr)
		}
		return fmt.Errorf("imap: move uids: select %q: %w", folder, selectErr)
	}
	if staleErr != nil {
		return fmt.Errorf("imap: move uids: %q: %w", folder, staleErr)
	}

	var uidSet imap.UIDSet
	for _, r := range uids {
		uidSet.AddRange(imap.UID(r.First), imap.UID(r.Last))
	}
	if _, err := s.moveUIDs(ctx, folder, uidSet, destFolder); err != nil {
		if isCtxErr(err) {
			s.logger().Info("imap: move uids: canceled", "accountID", s.AccountID, "error", err)
			return err
		}
		s.logger().Error("imap: move uids: failed", "accountID", s.AccountID, "folder", folder, "destFolder", destFolder, "error", err)
		return fmt.Errorf("imap: move uids: %q to %q: %w", folder, destFolder, missingMailboxFailure(destFolder, err))
	}

	s.logger().Debug("imap: moved uids", "accountID", s.AccountID, "folder", folder, "destFolder", destFolder, "ranges", len(uids))
	return nil
}

// countUIDs counts the messages of uidSet in the selected folder (folder
// is for log context) with one UID SEARCH: RETURN (COUNT) when the server
// has ESEARCH or IMAP4rev2, else the plain result's UIDs.
func (s *Session) countUIDs(ctx context.Context, folder string, uidSet imap.UIDSet) (uint32, error) {
	caps, err := s.Capabilities(ctx)
	if err != nil {
		return 0, err
	}
	var opts *imap.SearchOptions
	if hasCapability(caps, "ESEARCH") || hasCapability(caps, imap4rev2Capability) {
		opts = &imap.SearchOptions{ReturnCount: true}
	}

	var data *imap.SearchData
	err = s.runCommand(ctx, func(c *imapclient.Client) error {
		var err error
		data, err = c.UIDSearch(&imap.SearchCriteria{UID: []imap.UIDSet{uidSet}}, opts).Wait()
		return err
	})
	if err != nil {
		if isCtxErr(err) {
			s.logger().Info("imap: count: search canceled", "accountID", s.AccountID, "folder", folder, "error", err)
			return 0, err
		}
		s.logger().Error("imap: count: SEARCH failed", "accountID", s.AccountID, "folder", folder, "error", err)
		return 0, fmt.Errorf("search %q: %w", folder, &ErrUnavailable{Err: err})
	}
	if opts != nil {
		return data.Count, nil
	}
	return uint32(len(data.AllUIDs())), nil
}

// selectTrash resolves the account's Trash folder (ResolveSpecialFolder) and
// SELECTs it, PermanentDelete's first step (research.md §7). op names the
// calling operation for error-wrapping context. A non-zero uidValidity is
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
