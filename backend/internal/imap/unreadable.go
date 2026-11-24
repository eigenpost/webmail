package imap

import (
	"context"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

// maxIsolationFetches bounds the extra FETCHes one batch may spend finding
// its unreadable messages. Halving costs about two FETCHes per halving for
// each unreadable message: one in a page of 100 takes 14, one in a
// conversation chunk of 500 takes 18. Past the bound the batch fails as a
// whole rather than keep a request reconnecting for long.
const maxIsolationFetches = 32

// batchFetch runs one FETCH for set and returns what it read.
type batchFetch func(set imap.UIDSet) ([]*imapclient.FetchMessageBuffer, error)

// fetchSkippingUnreadable runs fetch for uids in folder, which the caller
// has selected. Normally that is one FETCH. When the server's answer
// cannot be decoded (ErrMalformedResponse), one message's data is usually
// at fault: the UIDs are fetched again in halves, each on a fresh
// connection when the last one broke, down to single UIDs, so every
// readable message comes back and each unreadable one is left out and
// logged with its folder at Warn. The extra round trips happen only on
// that failure and stop at maxIsolationFetches. Any other failure is
// returned as fetch returned it.
//
// The session is left connected with folder selected, so the caller can
// go on to its next command.
func (s *Session) fetchSkippingUnreadable(ctx context.Context, folder string, uids []uint32, fetch batchFetch) ([]*imapclient.FetchMessageBuffer, error) {
	buffers, err := fetch(uidSetOf(uids))
	if err == nil || !IsMalformedResponse(err) {
		return buffers, err
	}

	s.mu.Lock()
	uidValidity := s.selectedUIDValidity
	s.mu.Unlock()
	s.logger().Warn("imap: a message in the batch cannot be read; fetching it in parts", "accountID", s.AccountID, "folder", folder, "count", len(uids), "error", err)

	iso := isolation{s: s, folder: folder, uidValidity: uidValidity, fetch: fetch, budget: maxIsolationFetches, cause: err}
	buffers, err = iso.split(ctx, uids)
	if err != nil {
		return nil, err
	}
	if err := iso.reopen(ctx); err != nil {
		return nil, err
	}
	return buffers, nil
}

// isolation is one fetchSkippingUnreadable search for unreadable messages.
type isolation struct {
	s           *Session
	folder      string
	uidValidity uint32 // the folder's, when the first FETCH ran
	fetch       batchFetch
	budget      int   // FETCHes left
	cause       error // the first FETCH's failure, reported if budget runs out
}

// split fetches uids, which together came back unreadable, in two halves,
// splitting again each half that comes back unreadable.
func (iso *isolation) split(ctx context.Context, uids []uint32) ([]*imapclient.FetchMessageBuffer, error) {
	if len(uids) == 1 {
		iso.s.logger().Warn("imap: skipping a message the server describes in a form that cannot be read", "accountID", iso.s.AccountID, "folder", iso.folder, "uid", uids[0])
		return nil, nil
	}
	mid := len(uids) / 2
	var out []*imapclient.FetchMessageBuffer
	for _, half := range [][]uint32{uids[:mid], uids[mid:]} {
		if iso.budget == 0 {
			iso.s.logger().Warn("imap: too many unreadable messages to isolate; failing the batch", "accountID", iso.s.AccountID, "folder", iso.folder, "fetches", maxIsolationFetches)
			return nil, iso.cause
		}
		iso.budget--
		if err := iso.reopen(ctx); err != nil {
			return nil, err
		}
		buffers, err := iso.fetch(uidSetOf(half))
		if err != nil {
			if !IsMalformedResponse(err) {
				return nil, err
			}
			if buffers, err = iso.split(ctx, half); err != nil {
				return nil, err
			}
		}
		out = append(out, buffers...)
	}
	return out, nil
}

// reopen replaces a connection an unreadable answer broke: it connects
// again and selects the folder, which must still have the UIDVALIDITY the
// UIDs were read under.
func (iso *isolation) reopen(ctx context.Context) error {
	s := iso.s
	s.mu.Lock()
	broken := s.broken
	s.mu.Unlock()
	if !broken {
		return nil
	}
	connectErr, selectErr := s.reconnect(ctx, iso.folder)
	if connectErr != nil {
		return connectErr
	}
	if selectErr != nil {
		return selectErr
	}
	return s.checkUIDValidity(iso.uidValidity)
}

// uidSetOf is uids as a UID set.
func uidSetOf(uids []uint32) imap.UIDSet {
	var set imap.UIDSet
	for _, uid := range uids {
		set.AddNum(imap.UID(uid))
	}
	return set
}
