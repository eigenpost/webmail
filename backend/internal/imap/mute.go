package imap

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"github.com/eigenpost/webmail/backend/internal/conversation"
)

// The reads and writes behind muting a conversation: Eigenpost marks every
// message of a muted conversation with KeywordMuted, and new mail that
// replies to one of them gets it too, already read.

// KeywordMuted is the keyword on every message of a muted conversation.
const KeywordMuted = conversation.MutedKeyword

// keywordsAllowed reports whether a SELECT's PERMANENTFLAGS let new
// keywords be stored (they list `\*`). A server that sends none, or an empty
// list, keeps none that we can count on.
func keywordsAllowed(permanent []imap.Flag) bool {
	return slices.Contains(permanent, imap.FlagWildcard)
}

// folderKeywordsKey keys what is known of a folder's keywords. Quirks are
// shared by every account on one server, so the mailbox's login is part of
// it.
func folderKeywordsKey(username, folder string) string {
	return username + "\x00" + folder
}

// folderKeywords returns whether folder of username's mailbox keeps
// keywords, and whether that is known yet.
func (q *ServerQuirks) folderKeywords(username, folder string) (allowed, known bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	allowed, known = q.keywords[folderKeywordsKey(username, folder)]
	return allowed, known
}

// setFolderKeywords records what a SELECT of folder said.
func (q *ServerQuirks) setFolderKeywords(username, folder string, allowed bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.keywords == nil {
		q.keywords = make(map[string]bool)
	}
	q.keywords[folderKeywordsKey(username, folder)] = allowed
}

// knownFolderKeywords returns what the sessions to this server already
// learnt of folder, without asking the server.
func (s *Session) knownFolderKeywords(folder string) (allowed, known bool) {
	return s.quirks().folderKeywords(s.Username, folder)
}

// FolderKeywords reports whether folder keeps keywords, so a conversation
// in it can be muted. Every SELECT on a session of the pool records it, so
// usually no command is sent; otherwise the folder is selected once to
// learn it. A SELECT, not an EXAMINE: some servers answer EXAMINE with an
// empty PERMANENTFLAGS, since nothing may be changed in a read-only
// mailbox.
func (s *Session) FolderKeywords(ctx context.Context, folder string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if allowed, known := s.knownFolderKeywords(folder); known {
		return allowed, nil
	}
	s.ResetSelection()
	if _, err := s.selectFolder(ctx, folder); err != nil {
		return false, fmt.Errorf("imap: folder keywords: select %q: %w", folder, err)
	}
	allowed, _ := s.knownFolderKeywords(folder)
	return allowed, nil
}

// fillKeywords sets Keywords on every selectable folder. Folders a SELECT
// on any session already showed cost nothing; the rest are selected once,
// so after the first list it is free. A folder that can't be selected
// keeps none, as the STATUS loop treats a folder STATUS calls nonexistent;
// any other failure (the connection, a cancelled request) is the list's.
func (s *Session) fillKeywords(ctx context.Context, folders []Folder) error {
	for i := range folders {
		f := &folders[i]
		if isNoSelectFolder(*f) {
			continue
		}
		allowed, err := s.FolderKeywords(ctx, f.Name)
		if err != nil {
			var refused *ErrNotFound
			if !errors.As(err, &refused) {
				return err
			}
			s.logger().Info("imap: list folders: reading whether a folder keeps keywords failed", "accountID", s.AccountID, "folder", f.Name, "error", err)
			continue
		}
		f.Keywords = allowed
	}
	return nil
}

// UnseenUIDs returns, ascending, the UIDs from fromUID up in folder of the
// messages that are unseen and not yet muted, and the folder's UIDVALIDITY.
// A non-zero uidValidity is checked as SetFlags checks it.
func (s *Session) UnseenUIDs(ctx context.Context, folder string, uidValidity, fromUID uint32) ([]uint32, uint32, error) {
	if err := ctx.Err(); err != nil {
		return nil, 0, err
	}
	if fromUID == 0 {
		fromUID = 1
	}
	if err := s.selectChecked(ctx, folder, uidValidity, "unseen uids"); err != nil {
		return nil, 0, err
	}
	s.mu.Lock()
	validity := s.selectedUIDValidity
	s.mu.Unlock()

	var set imap.UIDSet
	set.AddRange(imap.UID(fromUID), 0)
	criteria := &imap.SearchCriteria{
		UID:     []imap.UIDSet{set},
		NotFlag: []imap.Flag{imap.FlagSeen, KeywordMuted},
	}
	found, err := s.uidSearch(ctx, criteria)
	if err != nil {
		return nil, 0, s.readFailure("unseen uids: search", folder, err)
	}
	out := make([]uint32, 0, len(found))
	for _, uid := range found {
		// "n:*" also matches the folder's last message when it is below n.
		if uint32(uid) >= fromUID {
			out = append(out, uint32(uid))
		}
	}
	slices.Sort(out)
	return out, validity, nil
}

// ReplyIDs returns, for each of uids in folder that still exists, the
// Message-IDs its In-Reply-To and References name, without angle brackets:
// In-Reply-To first, then References from the last (the nearest
// ancestor) back. Only the header is read, never a body.
func (s *Session) ReplyIDs(ctx context.Context, folder string, uidValidity uint32, uids []uint32) (map[uint32][]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	out := make(map[uint32][]string, len(uids))
	if len(uids) == 0 {
		return out, nil
	}
	if err := s.selectChecked(ctx, folder, uidValidity, "reply ids"); err != nil {
		return nil, err
	}
	// The two fields alone where the server answers HEADER.FIELDS; the
	// whole header where it answers it with nothing (Greenmail), or until
	// the conversation index has found out which.
	section := wholeHeaderSection
	if s.quirks().headerFields() == headerFieldsWork {
		section = &imap.FetchItemBodySection{
			Specifier:    imap.PartSpecifierHeader,
			HeaderFields: []string{"In-Reply-To", "References"},
			Peek:         true,
		}
	}
	options := &imap.FetchOptions{UID: true, BodySection: []*imap.FetchItemBodySection{section}}
	buffers, err := s.fetchSkippingUnreadable(ctx, folder, uids, func(set imap.UIDSet) ([]*imapclient.FetchMessageBuffer, error) {
		var buffers []*imapclient.FetchMessageBuffer
		err := s.runReadCommand(ctx, func(c *imapclient.Client) error {
			bufs, err := c.Fetch(set, options).Collect()
			buffers = bufs
			return err
		})
		return buffers, err
	})
	if err != nil {
		return nil, s.readFailure("reply ids: fetch", folder, err)
	}
	for _, b := range buffers {
		headers := string(b.FindBodySection(section))
		ids := parseIDs(parseHeaderValue(headers, "in-reply-to"))
		refs := parseIDs(parseHeaderValue(headers, "references"))
		slices.Reverse(refs)
		out[uint32(b.UID)] = append(ids, refs...)
	}
	return out, nil
}

// ConversationFolders names, from one LIST, the folders other than the one
// mail arrives in that a conversation's earlier messages are usually in:
// Sent and Archive, when the account has them.
func (s *Session) ConversationFolders(ctx context.Context) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	folders, err := s.listFolderNames(ctx)
	if err != nil {
		return nil, fmt.Errorf("imap: conversation folders: %w", err)
	}
	var out []string
	for _, kind := range []SpecialFolder{SpecialFolderSent, SpecialFolderArchive} {
		if name, err := SpecialFolderIn(folders, kind); err == nil {
			out = append(out, name)
		}
	}
	return out, nil
}

// MutedIDs returns which of ids (Message-IDs without angle brackets) name
// a message in folder carrying KeywordMuted: one UID SEARCH for all of
// them, then the ENVELOPE of what it found, since a HEADER search matches
// substrings. A folder that doesn't exist has none.
func (s *Session) MutedIDs(ctx context.Context, folder string, ids []string) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, nil
	}
	if _, err := s.selectFolder(ctx, folder); err != nil {
		var missing *ErrNotFound
		if errors.As(err, &missing) {
			return nil, nil
		}
		return nil, fmt.Errorf("imap: muted ids: select %q: %w", folder, err)
	}
	criteria := anyMessageID(ids)
	criteria.Flag = append(criteria.Flag, KeywordMuted)
	hits, err := s.uidSearch(ctx, &criteria)
	if err != nil {
		return nil, s.readFailure("muted ids: search", folder, err)
	}
	if len(hits) == 0 {
		return nil, nil
	}
	uids := make([]uint32, 0, len(hits))
	for _, uid := range hits {
		uids = append(uids, uint32(uid))
	}
	options := &imap.FetchOptions{UID: true, Envelope: true}
	buffers, err := s.fetchSkippingUnreadable(ctx, folder, uids, func(set imap.UIDSet) ([]*imapclient.FetchMessageBuffer, error) {
		var buffers []*imapclient.FetchMessageBuffer
		err := s.runReadCommand(ctx, func(c *imapclient.Client) error {
			bufs, err := c.Fetch(set, options).Collect()
			buffers = bufs
			return err
		})
		return buffers, err
	})
	if err != nil {
		return nil, s.readFailure("muted ids: fetch", folder, err)
	}
	var out []string
	for _, b := range buffers {
		if b.Envelope == nil {
			continue
		}
		id := strings.Trim(strings.TrimSpace(b.Envelope.MessageID), "<>")
		if slices.Contains(ids, id) && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out, nil
}

// anyMessageID matches a message whose Message-ID header is any of ids:
// HEADER keys joined by ORs, as a balanced tree so the nesting stays
// shallow.
func anyMessageID(ids []string) imap.SearchCriteria {
	if len(ids) == 1 {
		return imap.SearchCriteria{Header: []imap.SearchCriteriaHeaderField{{Key: "Message-ID", Value: "<" + ids[0] + ">"}}}
	}
	mid := len(ids) / 2
	return imap.SearchCriteria{Or: [][2]imap.SearchCriteria{{anyMessageID(ids[:mid]), anyMessageID(ids[mid:])}}}
}
