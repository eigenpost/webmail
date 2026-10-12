package imap

import (
	"bytes"
	"context"
	"fmt"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

// MaxPreviewUIDs is the most UIDs one FetchPreviews call accepts.
const MaxPreviewUIDs = 100

// FetchPreviews returns the preview text of each message in uids that
// exists in folder, keyed by UID; missing UIDs are left out. It is the
// second half of a list fetched with FetchWindow.DeferPreviews and uses
// the same snippet pipeline as ListMessages (snippet.go), so a preview
// reads the same either way (specs/010 research.md §9).
func (s *Session) FetchPreviews(ctx context.Context, folder string, uids []uint32) (map[uint32]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	out := make(map[uint32]string, len(uids))
	if len(uids) == 0 {
		return out, nil
	}
	if len(uids) > MaxPreviewUIDs {
		return nil, fmt.Errorf("imap: fetch previews: %d uids, at most %d", len(uids), MaxPreviewUIDs)
	}

	if _, err := s.selectFolder(ctx, folder); err != nil {
		return nil, fmt.Errorf("imap: fetch previews: select %q: %w", folder, err)
	}

	var set imap.UIDSet
	for _, uid := range uids {
		set.AddNum(imap.UID(uid))
	}
	// Computed outside runReadCommand's closure: partialFetchSafe takes
	// s.mu, which is not reentrant (see fetchSummariesForUIDs).
	full := listMessagesFetchOptions(s.partialFetchSafe())
	options := &imap.FetchOptions{
		UID:           true,
		BodyStructure: full.BodyStructure, // the header fallback in snippetFromBuffer
		BodySection:   full.BodySection,
	}

	var buffers []*imapclient.FetchMessageBuffer
	err := s.runReadCommand(ctx, func(c *imapclient.Client) error {
		bufs, err := c.Fetch(set, options).Collect()
		if err != nil {
			return err
		}
		buffers = bufs
		return nil
	})
	if err != nil {
		if isCtxErr(err) {
			return nil, fmt.Errorf("imap: fetch previews %q: %w", folder, err)
		}
		s.logger().Error("imap: fetch previews: FETCH failed", "accountID", s.AccountID, "folder", folder, "error", err)
		return nil, fmt.Errorf("imap: fetch previews %q: %w", folder, &ErrUnavailable{Err: err})
	}

	for _, b := range buffers {
		out[uint32(b.UID)] = snippetFromBuffer(b)
	}
	return out, nil
}

// snippetFromBuffer builds a message's preview from the TEXT and
// Content-Type header sections listMessagesFetchOptions requests; it is ""
// when they were not requested (DeferPreviews).
func snippetFromBuffer(b *imapclient.FetchMessageBuffer) string {
	// ListMessages/Search request exactly two BodySection items
	// (listMessagesFetchOptions): the message text (for the snippet body)
	// and the top-level Content-Type/Content-Transfer-Encoding headers
	// (snippet.go's single-part-message fallback, research.md §21) -- scan
	// for both rather than assuming a fixed index.
	var rawText, rawHeaders []byte
	found := false
	for _, section := range b.BodySection {
		if section.Section == nil {
			continue
		}
		switch section.Section.Specifier {
		case imap.PartSpecifierText:
			rawText = section.Bytes
			found = true
		case imap.PartSpecifierHeader:
			rawHeaders = section.Bytes
		}
	}
	if !found {
		return ""
	}
	// Greenmail answers BODY[HEADER.FIELDS ("Content-Type" ...)] -- the
	// quoted field names go-imap sends, valid per RFC 3501 -- with an empty
	// literal (unquoted names work; probed live 2026-10-11). Without these
	// headers a single-part quoted-printable message's preview showed raw
	// "caf=C3=A9". BODYSTRUCTURE, fetched in the same round trip, carries
	// the same facts for a single-part message, so rebuild them from it.
	if len(bytes.TrimSpace(rawHeaders)) == 0 {
		rawHeaders = contentHeadersFromBodyStructure(b.BodyStructure)
	}
	// The fetch is byte-limited server-side where that's safe
	// (listMessagesFetchOptions); the budget is enforced here too for the
	// servers where it isn't (Greenmail), on whatever came back.
	if len(rawText) > snippetByteBudget {
		rawText = rawText[:snippetByteBudget]
	}
	return buildSnippet(rawText, rawHeaders)
}
