package imap

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"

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
	options := &imap.FetchOptions{
		UID:           true,
		BodyStructure: &imap.FetchItemBodyStructure{Extended: true},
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

	snippets, err := s.fetchSnippets(ctx, folder, buffers)
	if err != nil {
		return nil, err
	}
	for _, b := range buffers {
		out[uint32(b.UID)] = snippets[uint32(b.UID)]
	}
	return out, nil
}

// fetchSnippets returns the preview text of each message in buffers (which
// carry BODYSTRUCTURE), keyed by UID, from a second round of FETCHes: each
// message's text body (else its HTML body, snippetSourceFor) is fetched as
// BODY.PEEK[<path>]<0.snippetByteBudget>, one UID FETCH per distinct part
// path, so neither attachments nor the rest of the message are read. PEEK:
// never sets \Seen. Messages without a body to preview get "".
//
// A server refusing one path's FETCH (NO/BAD) leaves those previews empty
// rather than failing the list; a connection failure fails it.
func (s *Session) fetchSnippets(ctx context.Context, folder string, buffers []*imapclient.FetchMessageBuffer) (map[uint32]string, error) {
	out := make(map[uint32]string, len(buffers))
	type group struct {
		part []int
		uids imap.UIDSet
	}
	groups := map[string]*group{}
	sources := map[uint32]snippetSource{}
	for _, b := range buffers {
		src, ok := snippetSourceFor(b.BodyStructure)
		if !ok {
			continue
		}
		part, err := src.sectionPart()
		if err != nil {
			s.logger().Warn("imap: previews: skipping part", "accountID", s.AccountID, "folder", folder, "uid", b.UID, "error", err)
			continue
		}
		sources[uint32(b.UID)] = src
		g := groups[src.path]
		if g == nil {
			g = &group{part: part}
			groups[src.path] = g
		}
		g.uids.AddNum(b.UID)
	}
	if len(groups) == 0 {
		return out, nil
	}
	paths := make([]string, 0, len(groups))
	for path := range groups {
		paths = append(paths, path)
	}
	sort.Strings(paths)

	// Computed outside runReadCommand's closure: partialFetchSafe takes
	// s.mu, which is not reentrant (see fetchSummariesForUIDs).
	partial := s.partialFetchSafe()
	raw := map[uint32][]byte{}
	err := s.runReadCommand(ctx, func(c *imapclient.Client) error {
		clear(raw)
		for _, path := range paths {
			g := groups[path]
			section := &imap.FetchItemBodySection{Part: g.part, Peek: true}
			if partial {
				section.Partial = &imap.SectionPartial{Offset: 0, Size: snippetByteBudget}
			}
			bufs, err := c.Fetch(g.uids, &imap.FetchOptions{UID: true, BodySection: []*imap.FetchItemBodySection{section}}).Collect()
			if err != nil {
				var imapErr *imap.Error
				if errors.As(err, &imapErr) {
					s.logger().Warn("imap: previews: part FETCH refused", "accountID", s.AccountID, "folder", folder, "part", path, "error", err)
					continue
				}
				return err
			}
			for _, b := range bufs {
				if data := sectionBytes(b, g.part); data != nil {
					raw[uint32(b.UID)] = data
				}
			}
		}
		return nil
	})
	if err != nil {
		if isCtxErr(err) {
			return nil, fmt.Errorf("imap: fetch previews %q: %w", folder, err)
		}
		s.logger().Error("imap: fetch previews: part FETCH failed", "accountID", s.AccountID, "folder", folder, "error", err)
		return nil, fmt.Errorf("imap: fetch previews %q: %w", folder, &ErrUnavailable{Err: err})
	}

	for uid, src := range sources {
		out[uid] = buildSnippet(raw[uid], src)
	}
	return out, nil
}

// sectionBytes is the bytes b holds for body section part (any partial
// range), nil when it holds none.
func sectionBytes(b *imapclient.FetchMessageBuffer, part []int) []byte {
	for _, section := range b.BodySection {
		if section.Section != nil && section.Section.Specifier == imap.PartSpecifierNone && slices.Equal(section.Section.Part, part) {
			return section.Bytes
		}
	}
	return nil
}
