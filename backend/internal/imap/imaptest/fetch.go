package imaptest

import (
	"bufio"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// handleFetch responds to FETCH/UID FETCH. verb is "FETCH" (sequence-number
// addressed) or "UID" (rest starts with "FETCH <uidset> (...)"). rest is the
// remainder of the command line after the verb.
//
// When the currently-selected folder (tracked via SELECT/EXAMINE, see
// s.selectedFolder) has configured Folder.Messages, this iterates them
// (sequence number = 1-based position in the slice), filters by the
// requested sequence/UID set (parsed minimally by MatchesSet below — this is
// deliberately not a full IMAP sequence-set grammar, just enough to support
// "N", "N:M", "N:*", and comma-separated combinations of those, which is all
// the ListMessages/FetchWindow pagination tests need), and emits one
// untagged FETCH response per match containing only the data items actually
// present in the request's parenthesized item list (ENVELOPE, FLAGS,
// RFC822.SIZE, BODY[]/BODY.PEEK[]).
//
// When no Messages are configured for the selected folder (including the
// case where no folders were configured at all), it falls back to the
// harness's original hard-coded single fake message (UID 1, streamed as a
// multi-chunk BODY[] literal) so tests that configure no messages keep
// passing unchanged.
func (s *Server) handleFetch(cs *connState, w *bufio.Writer, tag, verb, rest string) {
	isUID := verb == "UID"
	if isUID {
		trimmed := strings.TrimSpace(rest)
		if len(trimmed) >= 5 && strings.EqualFold(trimmed[:5], "FETCH") {
			rest = strings.TrimSpace(trimmed[5:])
		}
	}

	setTok := firstToken(rest)
	items := ""
	if idx := strings.Index(rest, "("); idx >= 0 {
		items = rest[idx:]
	}
	itemsUpper := strings.ToUpper(items)
	wantEnvelope := strings.Contains(itemsUpper, "ENVELOPE")
	wantFlags := strings.Contains(itemsUpper, "FLAGS")
	wantSize := strings.Contains(itemsUpper, "RFC822.SIZE")
	wantBody := strings.Contains(itemsUpper, "BODY[]") || strings.Contains(itemsUpper, "BODY.PEEK[]")
	wantSnippet, snippetOffset, snippetSize := parseTextSnippetItem(itemsUpper)
	// CONDSTORE (RFC 7162): "(CHANGEDSINCE n)" after the item list keeps only
	// messages changed since n, and implies MODSEQ.
	changedSince := int64(-1)
	if m := changedSinceRe.FindStringSubmatch(itemsUpper); m != nil {
		changedSince, _ = strconv.ParseInt(m[1], 10, 64)
	}
	wantModSeq := strings.Contains(itemsUpper, "MODSEQ") || changedSince >= 0
	extras := fetchExtras{
		bodyStructure: strings.Contains(itemsUpper, "BODYSTRUCTURE"),
		internalDate:  strings.Contains(itemsUpper, "INTERNALDATE"),
		header:        strings.Contains(itemsUpper, "[HEADER]"),
		sections:      requestedSections(itemsUpper),
		headerFields:  requestedHeaderFields(items),
	}
	// A BODY[...] section without .PEEK sets \Seen (RFC 3501 §6.4.5).
	markSeen := strings.Contains(itemsUpper, "BODY[")

	selected := cs.selected
	folder := s.visible(cs, s.resolveFolder(selected))

	if len(folder.Messages) == 0 && folder.RealFetch {
		writeLine(w, tag+" OK FETCH completed")
		w.Flush()
		return
	}
	if len(folder.Messages) == 0 {
		s.writeFetchResponse(w, 1, Message{
			UID:  1,
			Body: "Subject: fake\r\n\r\nHello, streaming world! This is a fake IMAP body.\r\n",
		}, false, false, false, true, false, 0, 0, false, extras)
		writeLine(w, tag+" OK FETCH completed")
		w.Flush()
		return
	}

	for i, m := range folder.Messages {
		seq := uint32(i + 1)
		value := seq
		if isUID {
			value = m.UID
		}
		if !MatchesSet(setTok, value) {
			continue
		}
		if changedSince >= 0 && m.ModSeq <= uint64(changedSince) {
			continue
		}
		if markSeen {
			m = s.markSeen(selected, m)
		}
		s.writeFetchResponse(w, seq, m, wantEnvelope, wantFlags, wantSize, wantBody, wantSnippet, snippetOffset, snippetSize, wantModSeq, extras)
	}

	writeLine(w, tag+" OK FETCH completed")
	w.Flush()
}

// writeFetchResponse writes one untagged "* <seq> FETCH (...)" response for
// m, including only the data items requested via the want* flags. wantBody
// streams m.Body as a multi-chunk IMAP literal (matching the harness's
// original streaming behavior) so tests can assert incremental reads rather
// than one buffered gulp. wantSnippet mirrors ListMessages' own preview-
// snippet fetch (messages.go, snippet.go): a BODY[TEXT]<offset.size> partial
// section, echoed back as "BODY[TEXT]<offset> {N}\r\n<literal>" per RFC
// 3501 §7.4.2 (the response echoes the offset it actually used, never the
// requested size).
func (s *Server) writeFetchResponse(
	w *bufio.Writer, seq uint32, m Message,
	wantEnvelope, wantFlags, wantSize, wantBody bool,
	wantSnippet bool, snippetOffset, snippetSize int,
	wantModSeq bool,
	extras fetchExtras,
) {
	s.mu.Lock()
	s.fetchedUIDs = append(s.fetchedUIDs, m.UID)
	quirk := s.headerFieldsQuirk
	s.mu.Unlock()

	var b strings.Builder
	fmt.Fprintf(&b, "UID %d", m.UID)
	if wantEnvelope {
		b.WriteString(" ENVELOPE ")
		env := m
		if quirk {
			env.InReplyTo = ""
		}
		b.WriteString(formatEnvelope(env))
	}
	if wantFlags {
		fmt.Fprintf(&b, " FLAGS (%s)", strings.Join(m.Flags, " "))
	}
	if wantSize {
		fmt.Fprintf(&b, " RFC822.SIZE %d", m.size())
	}
	if wantModSeq {
		fmt.Fprintf(&b, " MODSEQ (%d)", max(m.ModSeq, 1))
	}
	if extras.internalDate {
		fmt.Fprintf(&b, " INTERNALDATE %q", m.internalDate().Format(DateTimeLayout))
	}

	if extras.bodyStructure {
		b.WriteString(" BODYSTRUCTURE ")
		b.WriteString(bodyStructure(m.Body, true))
	}

	fmt.Fprintf(w, "* %d FETCH (%s", seq, b.String())

	if wantBody {
		body := m.Body
		fmt.Fprintf(w, " BODY[] {%d}\r\n", len(body))
		w.Flush()

		// Write the literal in several small chunks with a short pause
		// between each, so a real socket read on the other end observes
		// multiple Read calls rather than the whole literal arriving as one
		// packet.
		s.mu.Lock()
		stall := s.stallBody
		delay := s.bodyChunkDelay
		pause := s.sectionPause
		s.mu.Unlock()
		if delay == 0 {
			delay = time.Millisecond
		}
		if pause != nil && !stall {
			// Paced and held like a section (WithSectionPause).
			s.writeLiteral(w, []byte(body))
		}
		if stall {
			w.WriteString(body[:len(body)/2])
			w.Flush()
			<-s.closed
			return
		}

		const chunkSize = 8
		for i := 0; pause == nil && i < len(body); i += chunkSize {
			end := i + chunkSize
			if end > len(body) {
				end = len(body)
			}
			w.WriteString(body[i:end])
			w.Flush()
			time.Sleep(delay)
		}
	}

	if wantSnippet {
		text := textPortion(m.Body)
		start := snippetOffset
		if start > len(text) {
			start = len(text)
		}
		end := len(text)
		if snippetSize >= 0 && start+snippetSize < end {
			end = start + snippetSize
		}
		sliced := text[start:end]
		fmt.Fprintf(w, " BODY[TEXT]<%d> {%d}\r\n", snippetOffset, len(sliced))
		w.Flush()
		w.WriteString(sliced)
		w.Flush()
	}

	if extras.headerFields != nil {
		lines := ""
		if !quirk {
			lines = headerFieldLines(headerBlock(m.Body), extras.headerFields)
		}
		quoted := make([]string, len(extras.headerFields))
		for i, f := range extras.headerFields {
			quoted[i] = strconv.Quote(f)
		}
		fmt.Fprintf(w, " BODY[HEADER.FIELDS (%s)] {%d}\r\n", strings.Join(quoted, " "), len(lines))
		w.Flush()
		w.WriteString(lines)
		w.Flush()
	}

	for _, path := range extras.sections {
		s.writeSection(w, m.Body, path)
	}

	if extras.header {
		header := headerBlock(m.Body) + "\r\n\r\n"
		fmt.Fprintf(w, " BODY[HEADER] {%d}\r\n", len(header))
		w.Flush()
		w.WriteString(header)
		w.Flush()
	}

	writeLine(w, ")")
	w.Flush()
}

// fetchExtras are FETCH items writeFetchResponse answers beyond its
// original ones: BODYSTRUCTURE (always the extended form), the
// BODY[HEADER] section and BODY[<part>] sections.
type fetchExtras struct {
	bodyStructure bool
	internalDate  bool
	header        bool
	// sections are the part paths of requested BODY[<part>] /
	// BODY.PEEK[<part>] items, e.g. "1.2".
	sections []string
	// headerFields are the field names of a requested
	// BODY[HEADER.FIELDS (...)] item, nil when there is none.
	headerFields []string
}

// sectionItemRe matches a BODY[<part>] or BODY.PEEK[<part>] fetch item.
var sectionItemRe = regexp.MustCompile(`BODY(?:\.PEEK)?\[(\d+(?:\.\d+)*)\]`)

// requestedSections lists the part paths of the BODY[<part>] items in
// itemsUpper.
func requestedSections(itemsUpper string) []string {
	var paths []string
	for _, m := range sectionItemRe.FindAllStringSubmatch(itemsUpper, -1) {
		paths = append(paths, m[1])
	}
	return paths
}

// writeSection writes the " BODY[<path>] {N}" item for body's part at
// path (an empty literal for a path the message doesn't have). Small
// literals go out in 8-byte chunks with the body chunk delay, as BODY[]
// does, so a reader sees many short reads; large ones in 64 KiB chunks
// without a pause, so a multi-megabyte part stays quick. WithSectionPause
// holds the literal at its halfway point.
func (s *Server) writeSection(w *bufio.Writer, body, path string) {
	var nums []int
	for _, field := range strings.Split(path, ".") {
		n, err := strconv.Atoi(field)
		if err != nil {
			return
		}
		nums = append(nums, n)
	}
	content := sectionBytes(body, nums)
	fmt.Fprintf(w, " BODY[%s] {%d}\r\n", path, len(content))
	w.Flush()
	s.writeLiteral(w, content)
}

// writeLiteral writes a section literal's content as writeSection
// describes: paced by its size, held at its halfway point by
// WithSectionPause.
func (s *Server) writeLiteral(w *bufio.Writer, content []byte) {
	s.mu.Lock()
	delay := s.bodyChunkDelay
	pause := s.sectionPause
	s.mu.Unlock()
	if delay == 0 {
		delay = time.Millisecond
	}
	chunkSize, chunkDelay := 64<<10, time.Duration(0)
	if len(content) <= 4096 {
		chunkSize, chunkDelay = 8, delay
	}
	half := len(content) / 2
	paused := pause == nil
	for i := 0; i < len(content); {
		end := min(i+chunkSize, len(content))
		if !paused && i < half && end > half {
			end = half
		}
		w.Write(content[i:end])
		if err := w.Flush(); err != nil {
			return // the client is gone
		}
		i = end
		if !paused && i >= half {
			paused = true
			select {
			case <-pause:
			case <-s.closed:
				return
			}
		}
		if chunkDelay > 0 {
			time.Sleep(chunkDelay)
		}
	}
}

// markSeen adds \Seen to the stored message m in folder, as a FETCH of a
// BODY[...] section without .PEEK does, and returns the updated message.
func (s *Server) markSeen(folder string, m Message) Message {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := s.findFolderIndexLocked(folder)
	if idx < 0 {
		return m
	}
	for i := range s.folders[idx].Messages {
		stored := &s.folders[idx].Messages[i]
		if stored.UID != m.UID {
			continue
		}
		if !containsFold(stored.Flags, `\Seen`) {
			stored.Flags = append(stored.Flags, `\Seen`)
			s.bumpModSeqLocked(idx, i)
		}
		return *stored
	}
	return m
}

// textPortion returns everything in body after the first header/body
// blank-line separator (CRLFCRLF, or LFLF as a fallback for fixtures written
// with bare \n) -- a simplified stand-in for IMAP's own BODY[TEXT] semantics
// ("the text of the message body, without headers"), sufficient for this
// harness's fixture-driven tests.
func textPortion(body string) string {
	if idx := strings.Index(body, "\r\n\r\n"); idx != -1 {
		return body[idx+4:]
	}
	if idx := strings.Index(body, "\n\n"); idx != -1 {
		return body[idx+2:]
	}
	return body
}

// headerBlock is textPortion's complement: everything in body before the
// first header/body blank-line separator -- a simplified stand-in for
// IMAP's own BODY[HEADER...] family of sections ("the header of the message
// body"), sufficient for this harness's fixture-driven tests.
func headerBlock(body string) string {
	if idx := strings.Index(body, "\r\n\r\n"); idx != -1 {
		return body[:idx]
	}
	if idx := strings.Index(body, "\n\n"); idx != -1 {
		return body[:idx]
	}
	return body
}

// headerFieldLines returns the lines of headers (folded continuations
// included) whose field name is one of fields, in the message's order,
// followed by the blank line that ends a header section (RFC 3501 §6.4.5
// HEADER.FIELDS), or "" when none matches.
func headerFieldLines(headers string, fields []string) string {
	var b strings.Builder
	in := false
	for _, line := range strings.Split(headers, "\n") {
		line = strings.TrimRight(line, "\r")
		if line != "" && (line[0] == ' ' || line[0] == '\t') {
			if in {
				b.WriteString(line + "\r\n")
			}
			continue
		}
		name, _, ok := strings.Cut(line, ":")
		in = ok && containsFold(fields, strings.TrimSpace(name))
		if in {
			b.WriteString(line + "\r\n")
		}
	}
	if b.Len() == 0 {
		return ""
	}
	return b.String() + "\r\n"
}

// headerFieldsItemRe matches a BODY[HEADER.FIELDS (...)] or
// BODY.PEEK[HEADER.FIELDS (...)] fetch item, capturing its field list.
var headerFieldsItemRe = regexp.MustCompile(`(?i)BODY(?:\.PEEK)?\[HEADER\.FIELDS \(([^)]*)\)\]`)

// requestedHeaderFields returns the field names (quotes removed) of the
// HEADER.FIELDS item in items, or nil when it requests none.
func requestedHeaderFields(items string) []string {
	m := headerFieldsItemRe.FindStringSubmatch(items)
	if m == nil {
		return nil
	}
	fields := []string{}
	for _, f := range strings.Fields(m[1]) {
		fields = append(fields, strings.Trim(f, `"`))
	}
	return fields
}

// parseTextSnippetItem detects an optional "BODY[TEXT]<offset.size>" or
// "BODY.PEEK[TEXT]<offset.size>" fetch item in itemsUpper (already
// uppercased by the caller) -- Session.ListMessages' own snippet fetch
// (messages.go). Manual string scanning, not regexp, matching this file's
// existing style. size is -1 when no "<...>" partial spec was present at
// all (whole remaining text wanted).
func parseTextSnippetItem(itemsUpper string) (want bool, offset, size int) {
	idx := strings.Index(itemsUpper, "BODY[TEXT]")
	if idx == -1 {
		idx = strings.Index(itemsUpper, "BODY.PEEK[TEXT]")
	}
	if idx == -1 {
		return false, 0, 0
	}
	rest := itemsUpper[idx:]
	closeIdx := strings.Index(rest, "]")
	if closeIdx == -1 {
		return true, 0, -1
	}
	rest = rest[closeIdx+1:]
	if !strings.HasPrefix(rest, "<") {
		return true, 0, -1
	}
	end := strings.Index(rest, ">")
	if end == -1 {
		return true, 0, -1
	}
	spec := rest[1:end] // "offset.size" or bare "offset"
	dot := strings.Index(spec, ".")
	if dot == -1 {
		off, _ := strconv.Atoi(spec)
		return true, off, -1
	}
	off, _ := strconv.Atoi(spec[:dot])
	sz, _ := strconv.Atoi(spec[dot+1:])
	return true, off, sz
}

// formatEnvelope renders m's envelope fields as an IMAP ENVELOPE literal per
// RFC 3501 §7.4.2: (date subject from sender reply-to to cc bcc in-reply-to
// message-id). This harness only models From/To (Sender/Reply-To mirror
// From, Cc/Bcc are always NIL) and In-Reply-To (Message.InReplyTo).
func formatEnvelope(m Message) string {
	dateStr := "NIL"
	if !m.Date.IsZero() {
		dateStr = fmt.Sprintf("%q", m.Date.Format(time.RFC1123Z))
	}
	subject := "NIL"
	if m.Subject != "" {
		subject = fmt.Sprintf("%q", m.Subject)
	}
	from := formatAddressList(m.From)
	to := formatAddressList(m.To)
	if m.RawTo != "" {
		to = m.RawTo
	}
	msgID := "NIL"
	if m.MessageID != "" {
		msgID = fmt.Sprintf("%q", "<"+m.MessageID+">")
	}
	inReplyTo := "NIL"
	if m.InReplyTo != "" {
		inReplyTo = strconv.Quote(m.InReplyTo)
	}
	return fmt.Sprintf("(%s %s %s %s %s %s NIL NIL %s %s)",
		dateStr, subject, from, from, from, to, inReplyTo, msgID)
}

// formatAddressList renders addrs (each "Name <user@host>" or plain
// "user@host") as an IMAP address-list: "(("name" NIL "mailbox" "host") ...)"
// or "NIL" if empty.
func formatAddressList(addrs []string) string {
	if len(addrs) == 0 {
		return "NIL"
	}
	var b strings.Builder
	b.WriteString("(")
	for i, addr := range addrs {
		if i > 0 {
			b.WriteString(" ")
		}
		name, mailbox, host := splitAddress(addr)
		nameStr := "NIL"
		if name != "" {
			nameStr = fmt.Sprintf("%q", name)
		}
		fmt.Fprintf(&b, "(%s NIL %q %q)", nameStr, mailbox, host)
	}
	b.WriteString(")")
	return b.String()
}

// splitAddress parses "Name <user@host>" or plain "user@host" into its
// display name, mailbox (local part), and host parts.
func splitAddress(addr string) (name, mailbox, host string) {
	addr = strings.TrimSpace(addr)
	if idx := strings.Index(addr, "<"); idx >= 0 {
		name = strings.TrimSpace(addr[:idx])
		rest := strings.TrimSuffix(strings.TrimSpace(addr[idx+1:]), ">")
		addr = rest
	}
	if at := strings.Index(addr, "@"); at >= 0 {
		mailbox = addr[:at]
		host = addr[at+1:]
	} else {
		mailbox = addr
	}
	return name, mailbox, host
}
