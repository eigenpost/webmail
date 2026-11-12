package imap

import (
	"context"
	"errors"
	"fmt"
	"sort"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

// groupByFolder groups targets by folder, collecting each
// folder's UIDs into one slice so a caller can issue a single batched
// imap.UIDSet-based command (STORE/MOVE) per folder instead of one round
// trip per message. Each folder's UID slice preserves the relative order the
// UIDs appeared in targets, but this function intentionally does not by
// itself preserve original *global* request order across different folders'
// groups -- a map has no ordering, and folder-group processing order need
// not match request order for correctness. Callers that need to write a
// per-target BulkResult back at the target's original position use
// groupIndicesByFolder (below) alongside this function's output, rather than
// relying on group iteration order.
func groupByFolder(targets []BulkTarget) map[string][]uint32 {
	groups := make(map[string][]uint32, len(targets))
	for _, t := range targets {
		groups[t.Folder] = append(groups[t.Folder], t.UID)
	}
	return groups
}

// groupIndicesByFolder mirrors groupByFolder's grouping, but records each
// target's original index into targets instead of its UID. Built by
// iterating targets in the same order groupByFolder does, so
// groupIndicesByFolder(targets)[folder][i] is always the original index of
// groupByFolder(targets)[folder][i] -- the two slices stay parallel,
// letting BulkSetFlags/BulkMove below write each per-target BulkResult back
// into the shared results slice at the right original position after
// processing folder groups in an order unrelated to request order.
func groupIndicesByFolder(targets []BulkTarget) map[string][]int {
	indices := make(map[string][]int, len(targets))
	for i, t := range targets {
		indices[t.Folder] = append(indices[t.Folder], i)
	}
	return indices
}

// sortedFolderKeys returns groups' folder names in a deterministic
// (lexicographic) order. Bulk* methods below process folder groups in this
// order rather than a map's inherently random iteration order -- nothing in
// the contract requires a specific processing order, but a deterministic one
// makes behavior reproducible/testable without changing the per-target
// result semantics (results are always written back by original target
// index, never by group processing order).
func sortedFolderKeys(groups map[string][]uint32) []string {
	keys := make([]string, 0, len(groups))
	for k := range groups {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// newResultsForTargets builds the []BulkResult skeleton every Bulk* method
// starts from: one BulkResult per target, in request order, pre-populated
// with that target's own Folder/UID and a nil Err -- individual group
// processing below fills in Err/NewUID/NewUIDKnown per target as outcomes
// become known.
func newResultsForTargets(targets []BulkTarget) []BulkResult {
	results := make([]BulkResult, len(targets))
	for i, t := range targets {
		results[i] = BulkResult{Folder: t.Folder, UID: t.UID}
	}
	return results
}

// groupUIDValidity is the UIDVALIDITY one folder group's targets were read
// under, for selectForAction: the first non-zero value among them. A
// target whose own value differs from it is reported by checkGroup.
func groupUIDValidity(targets []BulkTarget, idxs []int) uint32 {
	for _, i := range idxs {
		if v := targets[i].UIDValidity; v != 0 {
			return v
		}
	}
	return 0
}

// selectGroup selects folder for one bulk folder group and checks every
// target's UIDVALIDITY against it. Any stale target fails the whole group,
// so nothing in that folder is touched (specs/012 contracts/
// message-identity.md). op names the calling method for messages.
func (s *Session) selectGroup(ctx context.Context, op, folder string, targets []BulkTarget, idxs []int) error {
	selectErr, staleErr := s.selectForAction(ctx, folder, groupUIDValidity(targets, idxs))
	if selectErr != nil {
		if !isCtxErr(selectErr) {
			s.logger().Error("imap: "+op+": select failed", "accountID", s.AccountID, "folder", folder, "error", selectErr)
		}
		return fmt.Errorf("imap: %s: select %q: %w", op, folder, selectErr)
	}
	if staleErr != nil {
		return fmt.Errorf("imap: %s: %q: %w", op, folder, staleErr)
	}
	for _, i := range idxs {
		if err := s.checkUIDValidity(targets[i].UIDValidity); err != nil {
			return fmt.Errorf("imap: %s: %q: %w", op, folder, err)
		}
	}
	return nil
}

// setResultsErr sets err on every result at the given original indices, the
// shared "this whole folder group failed" fan-out used by BulkSetFlags and
// BulkMove below (FR-015: a target's own SELECT/STORE/MOVE failure does not
// abort processing of the remaining targets -- it's just reported per-item).
func setResultsErr(results []BulkResult, indices []int, err error) {
	for _, idx := range indices {
		results[idx].Err = err
	}
}

// BulkSetFlags applies the same add/remove flag change as SetFlags to every
// target. Implements Engine.BulkSetFlags (contracts/search-folder-engine.go.md,
// research.md §8): targets are grouped by folder (groupByFolder) so this
// issues one SELECT + one batched STORE per distinct folder in targets,
// rather than one STORE round trip per message. A folder group's own
// SELECT/STORE failure is recorded on every target in that group without
// aborting the remaining groups.
func (s *Session) BulkSetFlags(ctx context.Context, targets []BulkTarget, add, remove []string) []BulkResult {
	results := newResultsForTargets(targets)
	if len(targets) == 0 {
		return results
	}
	if err := ctx.Err(); err != nil {
		setResultsErr(results, allIndices(len(targets)), err)
		return results
	}

	groups := groupByFolder(targets)
	indices := groupIndicesByFolder(targets)

	for _, folder := range sortedFolderKeys(groups) {
		uids := groups[folder]
		idxs := indices[folder]

		if err := s.selectGroup(ctx, "bulk set flags", folder, targets, idxs); err != nil {
			setResultsErr(results, idxs, err)
			continue
		}

		var uidSet imap.UIDSet
		for _, uid := range uids {
			uidSet.AddNum(imap.UID(uid))
		}

		var groupErr error
		if len(add) > 0 {
			if err := s.storeFlags(ctx, uidSet, imap.StoreFlagsAdd, add); err != nil {
				groupErr = fmt.Errorf("imap: bulk set flags: add %v in %q: %w", add, folder, err)
			}
		}
		if groupErr == nil && len(remove) > 0 {
			if err := s.storeFlags(ctx, uidSet, imap.StoreFlagsDel, remove); err != nil {
				groupErr = fmt.Errorf("imap: bulk set flags: remove %v in %q: %w", remove, folder, err)
			}
		}
		if groupErr != nil {
			setResultsErr(results, idxs, groupErr)
		}
	}

	s.logger().Debug("imap: bulk set flags", "accountID", s.AccountID, "count", len(targets), "add", add, "remove", remove)

	return results
}

// BulkMove moves every target to destFolder. Implements Engine.BulkMove
// (contracts/search-folder-engine.go.md, research.md §8): targets are
// grouped by source folder (groupByFolder), so this issues one SELECT + one
// batched moveUIDs per distinct source folder in targets (the same
// MOVE / checked-COPY / ErrUnsupported branching as Move, specs/011
// research.md R1), rather than one round trip per message. A folder
// group's own SELECT/MOVE failure is recorded on every target in that group
// without aborting the remaining groups.
//
// Each successful target's NewUID/NewUIDKnown is populated from the
// server's COPYUID response code (RFC 4315 UIDPLUS) when present, via
// destUIDsFromMoveData -- see that function's doc comment for how a
// multi-UID batched move's destination UIDs are matched back to the correct
// original source UID.
func (s *Session) BulkMove(ctx context.Context, targets []BulkTarget, destFolder string) []BulkResult {
	results := newResultsForTargets(targets)
	if len(targets) == 0 {
		return results
	}
	if err := ctx.Err(); err != nil {
		setResultsErr(results, allIndices(len(targets)), err)
		return results
	}

	groups := groupByFolder(targets)
	indices := groupIndicesByFolder(targets)

	for _, folder := range sortedFolderKeys(groups) {
		uids := groups[folder]
		idxs := indices[folder]

		if err := s.selectGroup(ctx, "bulk move", folder, targets, idxs); err != nil {
			setResultsErr(results, idxs, err)
			continue
		}

		var uidSet imap.UIDSet
		for _, uid := range uids {
			uidSet.AddNum(imap.UID(uid))
		}

		data, moveErr := s.moveUIDs(ctx, folder, uidSet, destFolder)
		if moveErr != nil {
			if isCtxErr(moveErr) {
				s.logger().Info("imap: bulk move: canceled", "accountID", s.AccountID, "error", moveErr)
			} else {
				s.logger().Error("imap: bulk move: failed", "accountID", s.AccountID, "folder", folder, "destFolder", destFolder, "error", moveErr)
			}
			setResultsErr(results, idxs, fmt.Errorf("imap: bulk move: uids %v from %q to %q: %w", uids, folder, destFolder, moveErr))
			continue
		}

		destByUID := destUIDsFromMoveData(data)
		for i, uid := range uids {
			if newUID, ok := destByUID[uid]; ok {
				idx := idxs[i]
				results[idx].NewUID = newUID
				results[idx].NewUIDKnown = true
				results[idx].NewUIDValidity = data.UIDValidity
			}
		}
	}

	s.logger().Debug("imap: bulk moved messages", "accountID", s.AccountID, "count", len(targets), "destFolder", destFolder)

	return results
}

// BulkDelete moves every target to the account's resolved Trash folder --
// the existing move-to-Trash delete semantics (FR-011's "every other
// folder's delete still just moves to Trash"), NOT PermanentDelete/
// DeleteAll's hard-delete path. Implements Engine.BulkDelete
// as a thin wrapper
// around BulkMove, resolving Trash once via ResolveSpecialFolder (same
// resolution this package's PermanentDelete already uses,
// delete.go) rather than duplicating BulkMove's per-folder-group logic. If
// Trash cannot be resolved, every target's BulkResult carries that error --
// this method never returns a bare nil/empty slice for a non-empty targets
// input, matching BulkSetFlags/BulkMove's "always one BulkResult per
// target" contract.
func (s *Session) BulkDelete(ctx context.Context, targets []BulkTarget) []BulkResult {
	results := newResultsForTargets(targets)
	if len(targets) == 0 {
		return results
	}
	if err := ctx.Err(); err != nil {
		setResultsErr(results, allIndices(len(targets)), err)
		return results
	}

	trash, err := s.ResolveSpecialFolder(ctx, SpecialFolderTrash)
	if err != nil {
		setResultsErr(results, allIndices(len(targets)), fmt.Errorf("imap: bulk delete: %w", err))
		return results
	}

	return s.BulkMove(ctx, targets, trash)
}

// BulkPermanentDelete removes targets for good. Implements
// Engine.BulkPermanentDelete. Every target must be in the account's Trash: one
// elsewhere, or every one when there is no Trash, fails with ErrNotInTrash.
// The Trash targets are one folder group (selectGroup), removed with
// hardDeleteUIDPlusOnly, so a server without UIDPLUS removes nothing and
// fails them all, as PermanentDelete does.
func (s *Session) BulkPermanentDelete(ctx context.Context, targets []BulkTarget) []BulkResult {
	results := newResultsForTargets(targets)
	if len(targets) == 0 {
		return results
	}
	if err := ctx.Err(); err != nil {
		setResultsErr(results, allIndices(len(targets)), err)
		return results
	}

	trash, err := s.ResolveSpecialFolder(ctx, SpecialFolderTrash)
	if err != nil {
		var unsupported *ErrUnsupported
		if errors.As(err, &unsupported) {
			for i, t := range targets {
				results[i].Err = &ErrNotInTrash{Folder: t.Folder}
			}
			return results
		}
		setResultsErr(results, allIndices(len(targets)), fmt.Errorf("imap: bulk permanent delete: %w", err))
		return results
	}

	var idxs []int
	var uidSet imap.UIDSet
	for i, t := range targets {
		if t.Folder != trash {
			results[i].Err = &ErrNotInTrash{Folder: t.Folder}
			continue
		}
		idxs = append(idxs, i)
		uidSet.AddNum(imap.UID(t.UID))
	}
	if len(idxs) == 0 {
		return results
	}
	if err := s.selectGroup(ctx, "bulk permanent delete", trash, targets, idxs); err != nil {
		setResultsErr(results, idxs, err)
		return results
	}
	if err := s.hardDeleteUIDPlusOnly(ctx, trash, uidSet); err != nil {
		setResultsErr(results, idxs, fmt.Errorf("imap: bulk permanent delete: %q: %w", trash, err))
		return results
	}

	s.logger().Debug("imap: bulk permanent delete", "accountID", s.AccountID, "count", len(idxs))
	return results
}

// allIndices returns []int{0, 1, ..., n-1}, used to fan an error out to
// every target's BulkResult when a whole Bulk* call fails up front (ctx
// already canceled, or -- BulkDelete only -- Trash couldn't be resolved),
// before any per-folder grouping/processing happens.
func allIndices(n int) []int {
	indices := make([]int, n)
	for i := range indices {
		indices[i] = i
	}
	return indices
}

// destUIDsFromMoveData builds a map from source UID to destination UID out
// of a *imapclient.MoveData's SourceUIDs/DestUIDs (populated only when the
// server returned a COPYUID response code, i.e. only when it supports
// UIDPLUS -- research.md §8, contracts/search-folder-engine.go.md's
// "NewUID/NewUIDKnown populated ... when available"). Returns a nil (empty)
// map whenever that data isn't present/usable, so callers naturally get
// NewUIDKnown == false per target rather than a guessed value -- same
// "caller must not guess" contract as the single-message
// destUIDFromMoveData in actions.go.
//
// RFC 4315 defines the source and destination uid-sets in a COPYUID response
// as positionally correlated *as written on the wire*: the Nth UID in the
// source set corresponds to the Nth UID in the destination set. go-imap/v2's
// imap.UIDSet, however, always normalizes to numeric ascending order once
// parsed (internal/imapnum.Set's insert keeps every UIDSet's ranges sorted
// and merged regardless of wire/insertion order -- true for every UIDSet
// value in this package, including the one this package itself builds to
// issue the request), so the raw wire positional order isn't recoverable
// from the parsed imap.UIDSet values alone. That's not a problem in
// practice: the *request* UIDSet this method sends is itself always
// ascending (built via imap.UIDSet.AddNum, which sorts the same way), and a
// well-behaved server both echoes the source set and allocates new
// destination UIDs in the same relative order the client requested them in
// -- so zipping SourceUIDs.Nums() and DestUIDs.Nums() by ascending position
// reconstructs the correct source->dest correlation. See bulk_test.go's
// TestDestUIDsFromMoveData for direct coverage of this zip logic against a
// synthetic multi-UID MoveData (the fake IMAP server harness this package's
// other tests use only ever emits a single-UID COPYUID response, so that
// path alone would never exercise the multi-UID case).
func destUIDsFromMoveData(data *imapclient.MoveData) map[uint32]uint32 {
	if data == nil || data.SourceUIDs == nil || data.DestUIDs == nil {
		return nil
	}
	srcSet, srcOK := data.SourceUIDs.(imap.UIDSet)
	dstSet, dstOK := data.DestUIDs.(imap.UIDSet)
	if !srcOK || !dstOK {
		return nil
	}
	srcNums, srcDynOK := srcSet.Nums()
	dstNums, dstDynOK := dstSet.Nums()
	if !srcDynOK || !dstDynOK || len(srcNums) == 0 || len(srcNums) != len(dstNums) {
		return nil
	}

	out := make(map[uint32]uint32, len(srcNums))
	for i, src := range srcNums {
		out[uint32(src)] = uint32(dstNums[i])
	}
	return out
}
