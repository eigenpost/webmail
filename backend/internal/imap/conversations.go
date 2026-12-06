package imap

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"github.com/eigenpost/webmail/backend/internal/conversation"
)

// The conversation index's reads: a folder's
// state, its UID list, and per message the envelope ids, flags, dates,
// attachment role and the References header. Never a body.

// conversationFetchChunk is the most UIDs one index FETCH asks for.
const conversationFetchChunk = 500

// MailboxState is what a fresh SELECT reports about a folder.
type MailboxState struct {
	UIDValidity uint32
	UIDNext     uint32
	Messages    uint32
}

// replyHeadersSection is BODY.PEEK[HEADER.FIELDS (Subject In-Reply-To
// References)]. Subject is asked for only to tell a server that answers this
// with nothing (Greenmail) from a message that has no reply headers.
var replyHeadersSection = &imap.FetchItemBodySection{
	Specifier:    imap.PartSpecifierHeader,
	HeaderFields: []string{"Subject", "In-Reply-To", "References"},
	Peek:         true,
}

// wholeHeaderSection is BODY.PEEK[HEADER], for servers whose HEADER.FIELDS
// returns nothing. Still never a body.
var wholeHeaderSection = &imap.FetchItemBodySection{Specifier: imap.PartSpecifierHeader, Peek: true}

// MailboxState SELECTs folder afresh and returns its UIDVALIDITY, UIDNEXT
// and message count, so the index can tell whether anything arrived or
// left since it last looked.
func (s *Session) MailboxState(ctx context.Context, folder string) (MailboxState, error) {
	if err := ctx.Err(); err != nil {
		return MailboxState{}, err
	}
	s.ResetSelection()
	data, _, err := s.selectFolderValidity(ctx, folder)
	if err != nil {
		return MailboxState{}, fmt.Errorf("imap: mailbox state: select %q: %w", folder, err)
	}
	if data == nil {
		return MailboxState{}, fmt.Errorf("imap: mailbox state %q: no SELECT data", folder)
	}
	return MailboxState{UIDValidity: data.UIDValidity, UIDNext: uint32(data.UIDNext), Messages: data.NumMessages}, nil
}

// FolderUIDs returns every UID in folder, ascending (one UID SEARCH ALL),
// or ErrUIDValidityChanged when folder's UIDVALIDITY is no longer
// uidValidity.
func (s *Session) FolderUIDs(ctx context.Context, folder string, uidValidity uint32) ([]uint32, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := s.selectChecked(ctx, folder, uidValidity, "folder uids"); err != nil {
		return nil, err
	}
	var searchData *imap.SearchData
	err := s.runReadCommand(ctx, func(c *imapclient.Client) error {
		data, err := c.UIDSearch(&imap.SearchCriteria{}, nil).Wait()
		searchData = data
		return err
	})
	if err != nil {
		return nil, s.readFailure("folder uids: search", folder, err)
	}
	all := searchData.AllUIDs()
	out := make([]uint32, 0, len(all))
	for _, u := range all {
		out = append(out, uint32(u))
	}
	slices.Sort(out)
	return out, nil
}

// ConversationEntries fetches the index entries of uids in folder:
// ENVELOPE, FLAGS, INTERNALDATE, BODYSTRUCTURE and the References header,
// one FETCH per conversationFetchChunk UIDs. UIDs that no longer exist are
// left out. Entries carry folder and uidValidity.
func (s *Session) ConversationEntries(ctx context.Context, folder string, uidValidity uint32, uids []uint32) ([]conversation.Entry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(uids) == 0 {
		return []conversation.Entry{}, nil
	}
	if err := s.selectChecked(ctx, folder, uidValidity, "conversation entries"); err != nil {
		return nil, err
	}
	quirks := s.quirks()
	out := make([]conversation.Entry, 0, len(uids))
	rest := uids
	// While the server's HEADER.FIELDS is untested, the first message goes
	// alone: on Greenmail a wasted 500-message HEADER.FIELDS fetch of a
	// big folder costs seconds.
	probe := quirks.headerFields() == headerFieldsUnknown
	for len(rest) > 0 {
		n := conversationFetchChunk
		if probe {
			n, probe = 1, false
		}
		chunk := rest[:min(n, len(rest))]
		rest = rest[len(chunk):]

		section := replyHeadersSection
		if quirks.headerFields() == headerFieldsEmpty {
			section = wholeHeaderSection
		}
		buffers, err := s.fetchEntries(ctx, folder, chunk, section)
		if err != nil {
			return nil, s.readFailure("conversation entries: fetch", folder, err)
		}
		if section == replyHeadersSection && quirks.headerFields() == headerFieldsUnknown {
			if missing, decided := headerFieldsVerdict(buffers); decided {
				quirks.setHeaderFields(missing)
				if missing {
					s.logger().Info("imap: HEADER.FIELDS returned nothing; reading whole headers for conversations", "accountID", s.AccountID)
					section = wholeHeaderSection
					if buffers, err = s.fetchEntries(ctx, folder, chunk, section); err != nil {
						return nil, s.readFailure("conversation entries: fetch", folder, err)
					}
				}
			}
		}
		for _, b := range buffers {
			out = append(out, conversationEntry(b, folder, uidValidity, b.FindBodySection(section)))
		}
	}
	return out, nil
}

// fetchEntries runs one index FETCH for uids in folder, with section as
// the header read. A message whose data cannot be decoded is left out
// (fetchSkippingUnreadable).
func (s *Session) fetchEntries(ctx context.Context, folder string, uids []uint32, section *imap.FetchItemBodySection) ([]*imapclient.FetchMessageBuffer, error) {
	options := &imap.FetchOptions{
		UID:           true,
		Envelope:      true,
		Flags:         true,
		InternalDate:  true,
		BodyStructure: &imap.FetchItemBodyStructure{Extended: true},
		BodySection:   []*imap.FetchItemBodySection{section},
	}
	return s.fetchSkippingUnreadable(ctx, folder, uids, func(set imap.UIDSet) ([]*imapclient.FetchMessageBuffer, error) {
		var buffers []*imapclient.FetchMessageBuffer
		err := s.runReadCommand(ctx, func(c *imapclient.Client) error {
			bufs, err := c.Fetch(set, options).Collect()
			buffers = bufs
			return err
		})
		return buffers, err
	})
}

// headerFieldsVerdict tells from a HEADER.FIELDS fetch whether the server
// answers it with nothing (missing): a message whose envelope has a
// subject came back without its Subject line. decided is false when no
// message had a subject to tell by.
func headerFieldsVerdict(buffers []*imapclient.FetchMessageBuffer) (missing, decided bool) {
	for _, b := range buffers {
		if b.Envelope == nil || b.Envelope.Subject == "" {
			continue
		}
		return parseHeaderValue(string(b.FindBodySection(replyHeadersSection)), "subject") == "", true
	}
	return false, false
}

// ServerQuirks is what sessions have learnt about one server. The pool
// gives every session to the same server one value, so a new connection
// doesn't learn it again; a session without one keeps its own.
type ServerQuirks struct {
	mu sync.Mutex
	// fields is whether HEADER.FIELDS works on this server.
	fields headerFieldsState
	// keywords holds, per mailbox and folder, whether the folder keeps
	// keywords, from the last SELECT of it (mute.go).
	keywords map[string]bool
}

type headerFieldsState int

const (
	headerFieldsUnknown headerFieldsState = iota
	headerFieldsWork
	// headerFieldsEmpty: the server answers HEADER.FIELDS with nothing
	// (Greenmail), so the index reads whole header blocks.
	headerFieldsEmpty
)

func (q *ServerQuirks) headerFields() headerFieldsState {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.fields
}

func (q *ServerQuirks) setHeaderFields(missing bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.fields = headerFieldsWork
	if missing {
		q.fields = headerFieldsEmpty
	}
}

// quirks returns the session's ServerQuirks, making its own when it was
// given none.
func (s *Session) quirks() *ServerQuirks {
	if s.Quirks == nil {
		s.Quirks = &ServerQuirks{}
	}
	return s.Quirks
}

// MessageFlags returns the current flags of uids in folder (one UID FETCH
// FLAGS per conversationFetchChunk UIDs); UIDs that no longer exist are
// absent from the map.
func (s *Session) MessageFlags(ctx context.Context, folder string, uidValidity uint32, uids []uint32) (map[uint32][]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	out := make(map[uint32][]string, len(uids))
	if len(uids) == 0 {
		return out, nil
	}
	if err := s.selectChecked(ctx, folder, uidValidity, "message flags"); err != nil {
		return nil, err
	}
	for chunk := range slices.Chunk(uids, conversationFetchChunk) {
		var set imap.UIDSet
		for _, uid := range chunk {
			set.AddNum(imap.UID(uid))
		}
		var buffers []*imapclient.FetchMessageBuffer
		err := s.runReadCommand(ctx, func(c *imapclient.Client) error {
			bufs, err := c.Fetch(set, &imap.FetchOptions{UID: true, Flags: true}).Collect()
			buffers = bufs
			return err
		})
		if err != nil {
			return nil, s.readFailure("message flags: fetch", folder, err)
		}
		for _, b := range buffers {
			out[uint32(b.UID)] = flagStrings(b.Flags)
		}
	}
	return out, nil
}

// SpecialFolders resolves Sent, Drafts, Trash and Junk from one LIST, by
// ResolveSpecialFolder's rules. A role the account lacks is absent.
func (s *Session) SpecialFolders(ctx context.Context) (map[SpecialFolder]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	folders, err := s.listFolderNames(ctx)
	if err != nil {
		return nil, fmt.Errorf("imap: special folders: %w", err)
	}
	out := map[SpecialFolder]string{}
	for _, kind := range []SpecialFolder{SpecialFolderSent, SpecialFolderDrafts, SpecialFolderTrash, SpecialFolderJunk} {
		if name, err := SpecialFolderIn(folders, kind); err == nil {
			out[kind] = name
		}
	}
	return out, nil
}

// selectChecked selects folder for reading UIDs read under uidValidity
// (selectForAction), wrapping either failure for op.
func (s *Session) selectChecked(ctx context.Context, folder string, uidValidity uint32, op string) error {
	selectErr, staleErr := s.selectForAction(ctx, folder, uidValidity)
	if selectErr != nil {
		return fmt.Errorf("imap: %s: select %q: %w", op, folder, selectErr)
	}
	if staleErr != nil {
		return fmt.Errorf("imap: %s: %w", op, staleErr)
	}
	return nil
}

// readFailure wraps a failed read command: a context error as is, anything
// else as ErrUnavailable, logged.
func (s *Session) readFailure(op, folder string, err error) error {
	if isCtxErr(err) {
		return fmt.Errorf("imap: %s %q: %w", op, folder, err)
	}
	s.logger().Error("imap: "+op+" failed", "accountID", s.AccountID, "folder", folder, "error", err)
	return fmt.Errorf("imap: %s %q: %w", op, folder, readError(err))
}

// conversationEntry maps one FETCH response onto an index entry.
// headers is the raw header block read for it (reply headers, or the whole
// header on servers whose HEADER.FIELDS fails).
func conversationEntry(b *imapclient.FetchMessageBuffer, folder string, uidValidity uint32, headers []byte) conversation.Entry {
	e := conversation.Entry{
		Folder:         folder,
		UID:            uint32(b.UID),
		UIDValidity:    uidValidity,
		Date:           b.InternalDate,
		Flags:          flagStrings(b.Flags),
		HasAttachments: hasAttachment(b.BodyStructure),
		References:     parseIDs(parseHeaderValue(string(headers), "references")),
	}
	if env := b.Envelope; env != nil {
		if !env.Date.IsZero() {
			e.Date = env.Date
		}
		e.MessageID = env.MessageID
		e.InReplyTo = env.InReplyTo
		for _, a := range decodedAddresses(env.From) {
			e.From = append(e.From, conversation.Participant{Name: a.Name, Address: a.Email()})
		}
	}
	// Some servers (Greenmail) leave In-Reply-To out of the ENVELOPE.
	if len(e.InReplyTo) == 0 {
		e.InReplyTo = parseIDs(parseHeaderValue(string(headers), "in-reply-to"))
	}
	return e
}

func flagStrings(flags []imap.Flag) []string {
	out := make([]string, 0, len(flags))
	for _, f := range flags {
		out = append(out, string(f))
	}
	return out
}

// parseIDs returns the message ids in a header value: every <...> token,
// without brackets.
func parseIDs(value string) []string {
	var ids []string
	for {
		start := strings.IndexByte(value, '<')
		if start < 0 {
			break
		}
		end := strings.IndexByte(value[start:], '>')
		if end < 0 {
			break
		}
		if id := strings.TrimSpace(value[start+1 : start+end]); id != "" {
			ids = append(ids, id)
		}
		value = value[start+end+1:]
	}
	return ids
}

// parseHeaderValue returns the unfolded value of the first name: field in
// a raw header block (name lower-case).
func parseHeaderValue(raw, name string) string {
	var b strings.Builder
	in := false
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimRight(line, "\r")
		if line == "" {
			if in {
				break
			}
			continue
		}
		if line[0] == ' ' || line[0] == '\t' {
			if in {
				b.WriteString(" ")
				b.WriteString(strings.TrimSpace(line))
			}
			continue
		}
		if in {
			break
		}
		k, v, ok := strings.Cut(line, ":")
		if ok && strings.EqualFold(strings.TrimSpace(k), name) {
			in = true
			b.WriteString(strings.TrimSpace(v))
		}
	}
	return b.String()
}
