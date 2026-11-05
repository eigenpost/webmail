package imap

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/emersion/go-imap/v2"
)

// Spam keywords (RFC 9051 §2.3.2, RFC 5788 registry): the signal spam
// filters train on (specs/023 research.md R3).
const (
	keywordJunk    = "$Junk"
	keywordNotJunk = "$NotJunk"
)

// BulkSpam marks every target as spam (spam true: +$Junk -$NotJunk) or as
// not spam (+$NotJunk -$Junk), then moves it to destFolder: the junk-role
// folder or INBOX, resolved by the caller (specs/023 contracts/
// essentials.md §2). Implements Engine.BulkSpam.
//
// Targets are grouped by source folder as in BulkMove: one fresh SELECT per
// folder (its PERMANENTFLAGS decide which keywords are stored, FlagPermitted),
// one STORE per keyword change, then one move. A target already in
// destFolder fails ErrAlreadyThere and nothing is sent for it. Results carry
// NewUID/NewUIDKnown/NewUIDValidity like BulkMove's.
func (s *Session) BulkSpam(ctx context.Context, targets []BulkTarget, spam bool, destFolder string) []BulkResult {
	results := newResultsForTargets(targets)
	if len(targets) == 0 {
		return results
	}
	if err := ctx.Err(); err != nil {
		setResultsErr(results, allIndices(len(targets)), err)
		return results
	}

	add, remove := keywordJunk, keywordNotJunk
	if !spam {
		add, remove = keywordNotJunk, keywordJunk
	}

	groups := groupByFolder(targets)
	indices := groupIndicesByFolder(targets)

	for _, folder := range sortedFolderKeys(groups) {
		uids := groups[folder]
		idxs := indices[folder]

		if sameFolder(folder, destFolder) {
			setResultsErr(results, idxs, &ErrAlreadyThere{Folder: destFolder})
			continue
		}

		// A fresh SELECT, so its PERMANENTFLAGS are this folder's.
		s.ResetSelection()
		data, err := s.selectFolder(ctx, folder)
		if err == nil && data == nil {
			err = errors.New("no select data")
		}
		if err != nil {
			if !isCtxErr(err) {
				s.logger().Error("imap: bulk spam: select failed", "accountID", s.AccountID, "folder", folder, "error", err)
			}
			setResultsErr(results, idxs, fmt.Errorf("imap: bulk spam: select %q: %w", folder, err))
			continue
		}
		if err := s.checkGroupValidity(targets, idxs); err != nil {
			s.logger().Info("imap: bulk spam: folder uidvalidity changed", "accountID", s.AccountID, "folder", folder, "error", err)
			setResultsErr(results, idxs, fmt.Errorf("imap: bulk spam: %q: %w", folder, err))
			continue
		}

		var uidSet imap.UIDSet
		for _, uid := range uids {
			uidSet.AddNum(imap.UID(uid))
		}

		permanent := make([]string, 0, len(data.PermanentFlags))
		for _, f := range data.PermanentFlags {
			permanent = append(permanent, string(f))
		}
		if err := s.storeSpamKeywords(ctx, uidSet, permanent, add, remove); err != nil {
			setResultsErr(results, idxs, fmt.Errorf("imap: bulk spam: keywords in %q: %w", folder, err))
			continue
		}

		moved, moveErr := s.moveUIDs(ctx, folder, uidSet, destFolder)
		if moveErr != nil {
			if isCtxErr(moveErr) {
				s.logger().Info("imap: bulk spam: canceled", "accountID", s.AccountID, "error", moveErr)
			} else {
				s.logger().Error("imap: bulk spam: move failed", "accountID", s.AccountID, "folder", folder, "destFolder", destFolder, "error", moveErr)
			}
			setResultsErr(results, idxs, fmt.Errorf("imap: bulk spam: uids %v from %q to %q: %w", uids, folder, destFolder, missingMailboxFailure(destFolder, moveErr)))
			continue
		}

		destByUID := destUIDsFromMoveData(moved)
		for i, uid := range uids {
			if newUID, ok := destByUID[uid]; ok {
				idx := idxs[i]
				results[idx].NewUID = newUID
				results[idx].NewUIDKnown = true
				results[idx].NewUIDValidity = moved.UIDValidity
			}
		}
	}

	s.logger().Debug("imap: bulk spam", "accountID", s.AccountID, "count", len(targets), "spam", spam, "destFolder", destFolder)

	return results
}

// storeSpamKeywords adds add and removes remove on uidSet in the selected
// folder, each only when permanent (the folder's PERMANENTFLAGS) allows it.
func (s *Session) storeSpamKeywords(ctx context.Context, uidSet imap.UIDSet, permanent []string, add, remove string) error {
	if FlagPermitted(permanent, add) {
		if err := s.storeFlags(ctx, uidSet, imap.StoreFlagsAdd, []string{add}); err != nil {
			return fmt.Errorf("add %s: %w", add, err)
		}
	}
	if FlagPermitted(permanent, remove) {
		if err := s.storeFlags(ctx, uidSet, imap.StoreFlagsDel, []string{remove}); err != nil {
			return fmt.Errorf("remove %s: %w", remove, err)
		}
	}
	return nil
}

// checkGroupValidity checks every target of one folder group against the
// folder just selected (checkUIDValidity).
func (s *Session) checkGroupValidity(targets []BulkTarget, idxs []int) error {
	for _, i := range idxs {
		if err := s.checkUIDValidity(targets[i].UIDValidity); err != nil {
			return err
		}
	}
	return nil
}

// sameFolder reports whether a and b name the same mailbox: exactly, or
// both INBOX, whose name is case-insensitive (RFC 3501 §5.1).
func sameFolder(a, b string) bool {
	return a == b || (strings.EqualFold(a, "INBOX") && strings.EqualFold(b, "INBOX"))
}
