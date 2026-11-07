package imap

import (
	"context"
	"fmt"
	"sort"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

// EnvelopeAddresses are the address fields of one message's ENVELOPE,
// display names decoded (RFC 2047), with its UID for ordering.
type EnvelopeAddresses struct {
	UID               uint32
	From, To, Cc, Bcc []Address
}

// RecentEnvelopes returns the addresses of the newest limit messages in
// folder (highest UIDs), newest first. Only ENVELOPE is fetched -- no
// bodies, previews or structure -- so address suggestions (specs/021 R8)
// cost one SEARCH and one FETCH per folder.
func (s *Session) RecentEnvelopes(ctx context.Context, folder string, limit int) ([]EnvelopeAddresses, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	selectData, _, err := s.selectFolderValidity(ctx, folder)
	if err != nil {
		return nil, fmt.Errorf("imap: recent envelopes: select %q: %w", folder, err)
	}
	if selectData != nil && selectData.NumMessages == 0 {
		return []EnvelopeAddresses{}, nil
	}

	var searchData *imap.SearchData
	err = s.runReadCommand(ctx, func(c *imapclient.Client) error {
		data, err := c.UIDSearch(&imap.SearchCriteria{}, nil).Wait()
		searchData = data
		return err
	})
	if err != nil {
		if isCtxErr(err) {
			return nil, fmt.Errorf("imap: recent envelopes: search %q: %w", folder, err)
		}
		return nil, fmt.Errorf("imap: recent envelopes: search %q: %w", folder, &ErrUnavailable{Err: err})
	}
	all := searchData.AllUIDs()
	sort.Slice(all, func(i, j int) bool { return all[i] > all[j] })
	if limit > 0 && len(all) > limit {
		all = all[:limit]
	}
	if len(all) == 0 {
		return []EnvelopeAddresses{}, nil
	}

	var set imap.UIDSet
	for _, uid := range all {
		set.AddNum(uid)
	}
	var buffers []*imapclient.FetchMessageBuffer
	err = s.runReadCommand(ctx, func(c *imapclient.Client) error {
		bufs, err := c.Fetch(set, &imap.FetchOptions{UID: true, Envelope: true}).Collect()
		buffers = bufs
		return err
	})
	if err != nil {
		if isCtxErr(err) {
			return nil, fmt.Errorf("imap: recent envelopes: fetch %q: %w", folder, err)
		}
		return nil, fmt.Errorf("imap: recent envelopes: fetch %q: %w", folder, &ErrUnavailable{Err: err})
	}

	out := make([]EnvelopeAddresses, 0, len(buffers))
	for _, b := range buffers {
		if b.Envelope == nil {
			continue
		}
		out = append(out, EnvelopeAddresses{
			UID:  uint32(b.UID),
			From: decodedAddresses(b.Envelope.From),
			To:   decodedAddresses(b.Envelope.To),
			Cc:   decodedAddresses(b.Envelope.Cc),
			Bcc:  decodedAddresses(b.Envelope.Bcc),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].UID > out[j].UID })
	return out, nil
}

// decodedAddresses is mapAddresses with display names RFC 2047-decoded.
func decodedAddresses(addrs []imap.Address) []Address {
	out := mapAddresses(addrs)
	for i := range out {
		out[i].Name = decodeWords(out[i].Name)
	}
	return out
}
