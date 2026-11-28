package imap

import (
	"context"
	"fmt"
	"slices"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

// MaxUIDRanges caps the ranges an Undo carries: MarkAllRead leaves its UIDs
// out past this, and the api refuses a longer body.
const MaxUIDRanges = 1000

// MarkAllRead marks read every unread message of folder whose UID is below
// uidNext, the folder's UIDNEXT when the person asked, so mail arriving
// meanwhile stays unread. One UID SEARCH finds the unread ones and one UID
// STORE marks them; the folder is never fetched. The result names the UIDs
// it marked, as ranges, so Undo can mark exactly those unread again; past
// MaxUIDRanges they are left out. Implements Engine.MarkAllRead.
func (s *Session) MarkAllRead(ctx context.Context, folder string, uidValidity, uidNext uint32) (MarkAllReadResult, error) {
	if err := ctx.Err(); err != nil {
		return MarkAllReadResult{}, err
	}

	selectErr, staleErr := s.selectForAction(ctx, folder, uidValidity)
	if selectErr != nil {
		if !isCtxErr(selectErr) {
			s.logger().Error("imap: mark all read: select failed", "accountID", s.AccountID, "folder", folder, "error", selectErr)
		}
		return MarkAllReadResult{}, fmt.Errorf("imap: mark all read: select %q: %w", folder, selectErr)
	}
	if staleErr != nil {
		return MarkAllReadResult{}, fmt.Errorf("imap: mark all read: %q: %w", folder, staleErr)
	}
	if uidNext <= 1 {
		return MarkAllReadResult{}, nil
	}

	var below imap.UIDSet
	below.AddRange(1, imap.UID(uidNext-1))
	criteria := &imap.SearchCriteria{UID: []imap.UIDSet{below}, NotFlag: []imap.Flag{imap.FlagSeen}}
	var data *imap.SearchData
	err := s.runCommand(ctx, func(c *imapclient.Client) error {
		var err error
		data, err = c.UIDSearch(criteria, nil).Wait()
		return err
	})
	if err != nil {
		if isCtxErr(err) {
			s.logger().Info("imap: mark all read: search canceled", "accountID", s.AccountID, "folder", folder, "error", err)
			return MarkAllReadResult{}, err
		}
		s.logger().Error("imap: mark all read: SEARCH failed", "accountID", s.AccountID, "folder", folder, "error", err)
		return MarkAllReadResult{}, fmt.Errorf("imap: mark all read: search %q: %w", folder, &ErrUnavailable{Err: err})
	}

	ranges := uidRanges(data.AllUIDs())
	if len(ranges) == 0 {
		return MarkAllReadResult{}, nil
	}
	var unread imap.UIDSet
	var count uint32
	for _, r := range ranges {
		unread.AddRange(imap.UID(r.First), imap.UID(r.Last))
		count += r.Last - r.First + 1
	}
	if err := s.storeFlags(ctx, unread, imap.StoreFlagsAdd, []string{string(imap.FlagSeen)}); err != nil {
		return MarkAllReadResult{}, fmt.Errorf("imap: mark all read: %q: %w", folder, err)
	}

	out := MarkAllReadResult{Count: count}
	if len(ranges) <= MaxUIDRanges {
		out.UIDs = ranges
	}
	s.logger().Debug("imap: marked all read", "accountID", s.AccountID, "folder", folder, "count", count, "ranges", len(ranges))
	return out, nil
}

// SetFlagsUIDs adds and removes flags on uids of folder with one UID STORE
// each: Undo of MarkAllRead. uidValidity is checked like SetFlags'; UIDs no
// longer in folder are skipped by the server. Implements Engine.SetFlagsUIDs.
func (s *Session) SetFlagsUIDs(ctx context.Context, folder string, uidValidity uint32, uids []UIDRange, add, remove []string) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	selectErr, staleErr := s.selectForAction(ctx, folder, uidValidity)
	if selectErr != nil {
		if !isCtxErr(selectErr) {
			s.logger().Error("imap: set flags uids: select failed", "accountID", s.AccountID, "folder", folder, "error", selectErr)
		}
		return fmt.Errorf("imap: set flags uids: select %q: %w", folder, selectErr)
	}
	if staleErr != nil {
		return fmt.Errorf("imap: set flags uids: %q: %w", folder, staleErr)
	}

	var uidSet imap.UIDSet
	for _, r := range uids {
		uidSet.AddRange(imap.UID(r.First), imap.UID(r.Last))
	}
	if len(add) > 0 {
		if err := s.storeFlags(ctx, uidSet, imap.StoreFlagsAdd, add); err != nil {
			return fmt.Errorf("imap: set flags uids: add %v in %q: %w", add, folder, err)
		}
	}
	if len(remove) > 0 {
		if err := s.storeFlags(ctx, uidSet, imap.StoreFlagsDel, remove); err != nil {
			return fmt.Errorf("imap: set flags uids: remove %v in %q: %w", remove, folder, err)
		}
	}

	s.logger().Debug("imap: set flags uids", "accountID", s.AccountID, "folder", folder, "ranges", len(uids), "add", add, "remove", remove)
	return nil
}

// uidRanges sorts uids and joins neighbours into [first, last] ranges.
func uidRanges(uids []imap.UID) []UIDRange {
	if len(uids) == 0 {
		return nil
	}
	sorted := slices.Clone(uids)
	slices.Sort(sorted)
	sorted = slices.Compact(sorted)
	out := []UIDRange{{First: uint32(sorted[0]), Last: uint32(sorted[0])}}
	for _, uid := range sorted[1:] {
		last := &out[len(out)-1]
		if uint32(uid) == last.Last+1 {
			last.Last = uint32(uid)
			continue
		}
		out = append(out, UIDRange{First: uint32(uid), Last: uint32(uid)})
	}
	return out
}
