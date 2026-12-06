package imaptest

import (
	"bufio"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// handleStore responds to STORE/UID STORE, mutating the matching messages'
// Flags in the currently-selected folder's Folder.Messages according to
// the +FLAGS/-FLAGS/FLAGS operation and flag list parsed from rest (rest is
// everything after the "STORE"/"UID STORE" verb, e.g.
// "1 +FLAGS.SILENT (\Seen)"). This is deliberately minimal (no untagged FETCH
// responses are emitted, matching Session.storeFlags always requesting
// .SILENT) -- enough for T0xx's SetFlags/Move(fallback-path) tests.
func (s *Server) handleStore(cs *connState, w *bufio.Writer, tag string, isUID bool, rest string) {
	setTok := firstToken(rest)
	remainder := strings.TrimSpace(rest[len(setTok):])

	op := "SET"
	switch {
	case strings.HasPrefix(remainder, "+"):
		op = "ADD"
		remainder = remainder[1:]
	case strings.HasPrefix(remainder, "-"):
		op = "DEL"
		remainder = remainder[1:]
	}

	flags := parseParenList(remainder)

	s.mu.Lock()
	idx := s.findFolderIndexLocked(cs.selected)
	if idx >= 0 {
		for i := range s.folders[idx].Messages {
			m := &s.folders[idx].Messages[i]
			value := uint32(i + 1)
			if isUID {
				value = m.UID
			}
			if !MatchesSet(setTok, value) {
				continue
			}
			switch op {
			case "ADD":
				for _, f := range flags {
					if !containsFold(m.Flags, f) {
						m.Flags = append(m.Flags, f)
					}
				}
			case "DEL":
				m.Flags = removeFold(m.Flags, flags)
			case "SET":
				m.Flags = append([]string{}, flags...)
			}
			s.bumpModSeqLocked(idx, i)
		}
	}
	s.mu.Unlock()

	writeLine(w, tag+" OK STORE completed")
	w.Flush()
}

// handleCopyOrMove responds to COPY/UID COPY and MOVE/UID MOVE, appending
// the matching messages from the currently-selected folder into the named
// destination folder's Folder.Messages (and, when isMove is true, also
// removing them from the source folder, modeling MOVE's atomic
// copy-then-remove semantics for the UID-MOVE-capable path -- the
// COPY+STORE+EXPUNGE fallback path instead drives this handler with
// isMove=false, followed by separate STORE/EXPUNGE requests, matching
// Session.Move's fallback implementation). rest is everything after the
// verb, e.g. `1 "Trash"`. Responds NO [TRYCREATE] if destFolder doesn't
// exist, so Session.Move's "destFolder doesn't exist" contract case is
// exercisable against this harness.
func (s *Server) handleCopyOrMove(cs *connState, w *bufio.Writer, tag string, isUID, isMove bool, rest string) {
	setTok := firstToken(rest)
	destName := unquoteIMAPString(strings.TrimSpace(rest[len(setTok):]))

	s.mu.Lock()
	if !isMove && s.copyFails {
		s.mu.Unlock()
		writeLine(w, tag+" NO [OVERQUOTA] COPY rejected")
		w.Flush()
		return
	}
	srcIdx := s.findFolderIndexLocked(cs.selected)
	destIdx := s.findFolderIndexLocked(destName)

	if srcIdx < 0 || destIdx < 0 {
		s.mu.Unlock()
		writeLine(w, tag+` NO [TRYCREATE] mailbox does not exist`)
		w.Flush()
		return
	}

	// Real IMAP UIDs are only unique within one mailbox: appending a copied
	// message to destIdx must assign it a *new* UID there (this harness
	// previously kept the source UID verbatim, which masked a real UID-reuse
	// bug in Session.Move's callers -- never do that again). nextDestUID
	// tracks per destination-folder allocation across possibly multiple
	// matched messages in this one command.
	nextDestUID := s.nextUIDLocked(destIdx)
	var srcUIDs, destUIDs []uint32
	var kept []Message
	for i, m := range s.folders[srcIdx].Messages {
		value := uint32(i + 1)
		if isUID {
			value = m.UID
		}
		if MatchesSet(setTok, value) {
			copied := m
			copied.UID = nextDestUID
			srcUIDs = append(srcUIDs, m.UID)
			destUIDs = append(destUIDs, nextDestUID)
			nextDestUID++
			s.folders[destIdx].Messages = append(s.folders[destIdx].Messages, copied)
			if isMove {
				continue // dropped from source below
			}
		}
		kept = append(kept, m)
	}
	if isMove {
		s.folders[srcIdx].Messages = kept
	}
	uidplus := containsFold(s.effectiveCapabilitiesLocked(), "UIDPLUS")
	copyUIDSets := s.copyUIDSets
	s.mu.Unlock()

	verb := "COPY"
	if isMove {
		verb = "MOVE"
	}
	// RFC 4315 COPYUID response code: only emitted for a UID-addressed
	// command against a UIDPLUS-advertising server, and only meaningful for
	// exactly the single-message case Session.Move issues, unless the test
	// asks for sets (WithCopyUIDSets).
	if isUID && uidplus && (len(srcUIDs) == 1 || (copyUIDSets && len(srcUIDs) > 1)) {
		writeLine(w, fmt.Sprintf("%s OK [COPYUID %d %s %s] %s completed",
			tag, s.folders[destIdx].UIDValidity, uidSetString(srcUIDs), uidSetString(destUIDs), verb))
		w.Flush()
		return
	}
	writeLine(w, tag+" OK "+verb+" completed")
	w.Flush()
}

// uidSetString renders ascending uids as an IMAP set, consecutive runs as
// first:last.
func uidSetString(uids []uint32) string {
	var parts []string
	for i := 0; i < len(uids); {
		j := i
		for j+1 < len(uids) && uids[j+1] == uids[j]+1 {
			j++
		}
		if i == j {
			parts = append(parts, strconv.FormatUint(uint64(uids[i]), 10))
		} else {
			parts = append(parts, fmt.Sprintf("%d:%d", uids[i], uids[j]))
		}
		i = j + 1
	}
	return strings.Join(parts, ",")
}

// nextUIDLocked returns the next UID to assign within folders[idx] (max
// existing UID + 1, or 1 for an empty folder) -- callers must hold s.mu.
func (s *Server) nextUIDLocked(idx int) uint32 {
	var max uint32
	for _, m := range s.folders[idx].Messages {
		if m.UID > max {
			max = m.UID
		}
	}
	// Never reuse a UID, even after the highest message was removed
	// (RFC 3501 2.3.1.1).
	if s.uidNext == nil {
		s.uidNext = make(map[string]uint32)
	}
	name := s.folders[idx].Name
	next := max + 1
	if s.uidNext[name] > next {
		next = s.uidNext[name]
	}
	s.uidNext[name] = next + 1
	return next
}

// handleCreate responds to CREATE <mailbox>, appending a new Folder
// named per rest to s.folders. Responds NO
// if a folder with that name already exists, mirroring real IMAP server
// CREATE rejection behavior -- exercised by Session.CreateFolder's "server
// rejects the name" case (409 conflict at the REST layer).
func (s *Server) handleCreate(w *bufio.Writer, tag, rest string) {
	name := unquoteIMAPString(firstToken(rest))

	s.mu.Lock()
	if s.findFolderIndexLocked(name) >= 0 {
		s.mu.Unlock()
		writeLine(w, tag+" NO [ALREADYEXISTS] mailbox already exists")
		w.Flush()
		return
	}
	attrs := []string{`\HasNoChildren`}
	// RFC 6154 CREATE-SPECIAL-USE: CREATE name (USE (\Sent)).
	if i := strings.Index(strings.ToUpper(rest), "(USE ("); i >= 0 {
		uses := rest[i+len("(USE ("):]
		if end := strings.Index(uses, ")"); end >= 0 {
			attrs = append(attrs, strings.Fields(uses[:end])...)
		}
	}
	s.folders = append(s.folders, Folder{
		Name:        name,
		Delimiter:   "/",
		Attributes:  attrs,
		UIDValidity: 1,
		RealFetch:   true,
	})
	s.mu.Unlock()

	writeLine(w, tag+" OK CREATE completed")
	w.Flush()
}

// handleRename responds to RENAME <mailbox> <newmailbox>, renaming a
// Folder in place -- preserving its Messages/Attributes/UIDValidity/
// Subscribed state under the new name.
// Responds NO if mailbox doesn't exist, matching real IMAP server RENAME
// behavior.
func (s *Server) handleRename(cs *connState, w *bufio.Writer, tag, rest string) {
	oldTok := firstToken(rest)
	oldName := unquoteIMAPString(oldTok)
	newName := unquoteIMAPString(strings.TrimSpace(rest[len(oldTok):]))

	s.mu.Lock()
	idx := s.findFolderIndexLocked(oldName)
	if idx < 0 {
		s.mu.Unlock()
		writeLine(w, tag+" NO [NONEXISTENT] mailbox does not exist")
		w.Flush()
		return
	}
	s.folders[idx].Name = newName
	if cs.selected == oldName {
		cs.selected = newName
	}
	s.mu.Unlock()

	writeLine(w, tag+" OK RENAME completed")
	w.Flush()
}

// handleDelete responds to DELETE <mailbox>, removing the matching
// Folder from s.folders. Responds NO if the folder doesn't exist,
// matching real IMAP server DELETE behavior.
func (s *Server) handleDelete(w *bufio.Writer, tag, rest string) {
	name := unquoteIMAPString(firstToken(rest))

	s.mu.Lock()
	idx := s.findFolderIndexLocked(name)
	if idx < 0 {
		s.mu.Unlock()
		writeLine(w, tag+" NO [NONEXISTENT] mailbox does not exist")
		w.Flush()
		return
	}
	s.folders = append(s.folders[:idx], s.folders[idx+1:]...)
	s.mu.Unlock()

	writeLine(w, tag+" OK DELETE completed")
	w.Flush()
}

// handleSubscribe/handleUnsubscribe respond to SUBSCRIBE/UNSUBSCRIBE
// <mailbox>, toggling the matching Folder's Subscribed state so a
// subsequent LIST (RETURN (SUBSCRIBED)) reports "\Subscribed"
// accordingly. Real IMAP servers permit
// SUBSCRIBE/UNSUBSCRIBE against a mailbox name the server doesn't otherwise
// recognize (RFC 3501 §6.3.6/§6.3.7 place no existence requirement on it),
// so this harness always responds OK, whether or not the named folder is
// currently configured -- setSubscribedLocked is simply a no-op in that
// case.
func (s *Server) handleSubscribe(w *bufio.Writer, tag, rest string) {
	name := unquoteIMAPString(firstToken(rest))
	s.mu.Lock()
	if idx := s.findFolderIndexLocked(name); idx >= 0 {
		s.folders[idx].Subscribed = true
	}
	s.mu.Unlock()

	writeLine(w, tag+" OK SUBSCRIBE completed")
	w.Flush()
}

func (s *Server) handleUnsubscribe(w *bufio.Writer, tag, rest string) {
	name := unquoteIMAPString(firstToken(rest))
	s.mu.Lock()
	if idx := s.findFolderIndexLocked(name); idx >= 0 {
		s.folders[idx].Subscribed = false
	}
	s.mu.Unlock()

	writeLine(w, tag+" OK UNSUBSCRIBE completed")
	w.Flush()
}

// handleExpunge responds to EXPUNGE/UID EXPUNGE by removing any message
// flagged \Deleted from the currently-selected folder's Folder.Messages
// (uidSet, when isUID, further restricts removal to the given UID set,
// matching UID EXPUNGE's RFC 4315 semantics; plain EXPUNGE removes every
// \Deleted message regardless of uidSet).
func (s *Server) handleExpunge(cs *connState, w *bufio.Writer, tag string, isUID bool, uidSet string) {
	s.mu.Lock()
	idx := s.findFolderIndexLocked(cs.selected)
	if idx >= 0 {
		var kept []Message
		for _, m := range s.folders[idx].Messages {
			deleted := containsFold(m.Flags, `\Deleted`)
			if deleted && (!isUID || MatchesSet(uidSet, m.UID)) {
				continue
			}
			kept = append(kept, m)
		}
		s.folders[idx].Messages = kept
	}
	s.mu.Unlock()

	writeLine(w, tag+" OK EXPUNGE completed")
	w.Flush()
}

// handleAppend responds to APPEND <mailbox> [(flags)] [date] {n} / {n+}
// rest is everything after the verb. It reads the
// n-byte literal from r -- sending a "+" continuation first for a
// synchronizing literal -- then the trailing CRLF, and stores it as a new
// message with the next UID in mailbox. The reply carries
// [APPENDUID <uidvalidity> <uid>] only when UIDPLUS is advertised.
// Returns false if the connection should be dropped (read error).
func (s *Server) handleAppend(cs *connState, r *bufio.Reader, w *bufio.Writer, tag, rest string) bool {
	mailboxTok := firstToken(rest)
	mailbox := unquoteIMAPString(mailboxTok)
	afterMailbox := rest[strings.Index(rest, mailboxTok)+len(mailboxTok):]

	var flags []string
	if open := strings.Index(afterMailbox, "("); open >= 0 && open < strings.Index(afterMailbox, "{") {
		flags = parseParenList(afterMailbox)
	}

	open := strings.LastIndex(rest, "{")
	closeIdx := strings.LastIndex(rest, "}")
	if open < 0 || closeIdx < open {
		writeLine(w, tag+" BAD APPEND missing literal")
		w.Flush()
		return true
	}
	sizeTok := rest[open+1 : closeIdx]
	nonSync := strings.HasSuffix(sizeTok, "+")
	size, err := strconv.Atoi(strings.TrimSuffix(sizeTok, "+"))
	if err != nil {
		writeLine(w, tag+" BAD APPEND bad literal size")
		w.Flush()
		return true
	}
	if !nonSync {
		writeLine(w, "+ Ready for literal data")
		w.Flush()
	}

	raw := make([]byte, size)
	if _, err := io.ReadFull(r, raw); err != nil {
		return false
	}
	// The command line ends with CRLF after the literal.
	if _, err := r.ReadString('\n'); err != nil {
		return false
	}

	s.mu.Lock()
	if s.appendFails {
		s.mu.Unlock()
		writeLine(w, tag+" NO [OVERQUOTA] APPEND refused")
		w.Flush()
		return true
	}
	idx := s.findFolderIndexLocked(mailbox)
	if idx < 0 {
		s.mu.Unlock()
		writeLine(w, tag+" NO [TRYCREATE] mailbox does not exist")
		w.Flush()
		return true
	}
	uid := s.nextUIDLocked(idx)
	headers := headerBlock(string(raw))
	s.folders[idx].Messages = append(s.folders[idx].Messages, Message{
		UID:          uid,
		Subject:      rawHeaderValue(headers, "Subject"),
		MessageID:    strings.Trim(rawHeaderValue(headers, "Message-Id"), "<>"),
		Flags:        flags,
		Body:         string(raw),
		InternalDate: appendDate(afterMailbox),
	})
	s.folders[idx].Exists = uint32(len(s.folders[idx].Messages))
	s.folders[idx].RealFetch = true
	s.bumpModSeqLocked(idx, len(s.folders[idx].Messages)-1)
	validity := s.folders[idx].UIDValidity
	if cs.view != nil && mailbox == cs.selected {
		cs.view[uid] = true // a connection sees its own APPEND
	}
	uidplus := containsFold(s.effectiveCapabilitiesLocked(), "UIDPLUS")
	s.mu.Unlock()

	if uidplus {
		writeLine(w, fmt.Sprintf("%s OK [APPENDUID %d %d] APPEND completed", tag, validity, uid))
	} else {
		writeLine(w, tag+" OK APPEND completed")
	}
	w.Flush()
	return true
}

// appendDateRe matches APPEND's optional date-time argument.
var appendDateRe = regexp.MustCompile(`"([ \d]\d-[A-Za-z]{3}-\d{4} \d{2}:\d{2}:\d{2} [+-]\d{4})"`)

// appendDate is the date-time an APPEND names, zero without one (or one the
// fake can't read, which a real server would refuse).
func appendDate(args string) time.Time {
	m := appendDateRe.FindStringSubmatch(args)
	if m == nil {
		return time.Time{}
	}
	t, err := time.Parse(DateTimeLayout, m[1])
	if err != nil {
		return time.Time{}
	}
	return t
}

// rawHeaderValue returns the first value of header name (case-insensitive)
// in an RFC 5322 header block, unfolding continuation lines.
func rawHeaderValue(headers, name string) string {
	lines := strings.Split(strings.ReplaceAll(headers, "\r\n", "\n"), "\n")
	prefix := strings.ToLower(name) + ":"
	for i, line := range lines {
		if !strings.HasPrefix(strings.ToLower(line), prefix) {
			continue
		}
		value := strings.TrimSpace(line[len(prefix):])
		for _, cont := range lines[i+1:] {
			if cont == "" || (cont[0] != ' ' && cont[0] != '\t') {
				break
			}
			value += " " + strings.TrimSpace(cont)
		}
		return value
	}
	return ""
}
