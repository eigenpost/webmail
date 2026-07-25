package imap

import (
	"bufio"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeIMAPServer is a minimal in-process IMAP server used by this package's
// unit tests (research.md §8: "fakes/interfaces at IMAP integration
// boundaries rather than hitting a live mail server in unit tests").
//
// It implements just enough of the raw IMAP4rev1 wire protocol to let a real
// go-imap/v2 imapclient.Client (or a raw net.Dial in the simplest cases)
// connect, authenticate, LIST a fake INBOX, and FETCH a message body streamed
// as a multi-chunk IMAP literal. It also supports two test-injectable failure
// modes: rejecting LOGIN/AUTHENTICATE outright, and "hanging" on a configured
// command name so cancellation-path tests can assert the caller unwinds
// cleanly instead of blocking forever.
type fakeIMAPServer struct {
	t    *testing.T
	ln   net.Listener
	addr string

	mu             sync.Mutex
	rejectLogin    bool
	hangCmds       map[string]bool
	folders        []fakeFolder
	selectedFolder string
	capabilities   []string

	closed    chan struct{}
	closeOnce sync.Once
	wg        sync.WaitGroup
}

// fakeFolder describes one mailbox the fake server can report via LIST and
// answer STATUS/SELECT/EXAMINE requests about, for tests that need more than
// the default single-INBOX topology (T009 ListFolders and beyond).
type fakeFolder struct {
	// Name is the mailbox name as reported by LIST (raw, no UTF-7 encoding
	// applied by the harness itself — tests supply already-encoded names if
	// they want to exercise that).
	Name string
	// Delimiter is the hierarchy separator reported by LIST, e.g. "/".
	Delimiter string
	// Attributes are the IMAP mailbox attributes reported by LIST, e.g.
	// []string{`\HasNoChildren`} or []string{`\Noselect`, `\HasChildren`}.
	Attributes []string
	// UIDValidity, Exists, Unseen are reported by STATUS (and by SELECT/
	// EXAMINE's EXISTS/UIDVALIDITY untagged responses) when this folder is
	// addressed.
	UIDValidity uint32
	Exists      uint32
	Unseen      uint32
	// Messages configures this folder's FETCH/UID FETCH responses (T010:
	// Session.ListMessages tests). When nil/empty, handleFetch falls back to
	// the harness's original hard-coded single-message behavior so existing
	// tests that don't configure Messages (fake_server_self_test.go's
	// TestFakeServer_* and T009's folders_test.go, once T014 lands) keep
	// passing unchanged.
	Messages []fakeMessage
}

// fakeMessage describes one message a fake folder's FETCH/UID FETCH handler
// can report, carrying just enough envelope/flag/size/body data for
// Session.ListMessages tests (T010) to assert mapping into MessageSummary.
type fakeMessage struct {
	// UID is the message's IMAP UID. The message's IMAP sequence number is
	// implied by its 1-based position within the owning fakeFolder.Messages
	// slice (this harness does not model expunged/gappy sequence numbers).
	UID uint32
	// From/To are envelope address lists, each entry formatted as either
	// "Name <user@host>" or plain "user@host".
	From []string
	To   []string
	// Subject is the envelope subject.
	Subject string
	// Date is the envelope date.
	Date time.Time
	// MessageID is the envelope Message-ID (without surrounding angle
	// brackets; they are added when formatting the wire response).
	MessageID string
	// Flags are the message's IMAP flags, e.g. []string{`\Seen`}.
	Flags []string
	// Body is the literal content returned for BODY[]/BODY.PEEK[]. Its
	// length also determines RFC822.SIZE unless Size is explicitly set.
	Body string
	// Size overrides the reported RFC822.SIZE; if zero, len(Body) is used.
	Size uint32
}

// size returns the RFC822 size to report for m: the explicit Size override
// if set, else the length of Body.
func (m fakeMessage) size() uint32 {
	if m.Size != 0 {
		return m.Size
	}
	return uint32(len(m.Body))
}

// fakeServerOption configures a fakeIMAPServer at construction time.
type fakeServerOption func(*fakeIMAPServer)

// withRejectLogin makes every LOGIN/AUTHENTICATE attempt fail with a tagged
// NO response, simulating invalid/expired credentials (the
// ErrReauthRequired path).
func withRejectLogin() fakeServerOption {
	return func(s *fakeIMAPServer) {
		s.rejectLogin = true
	}
}

// withHangCommand configures the server to never respond to the named IMAP
// command (case-insensitive, e.g. "FETCH"). The connection simply stops
// producing output for that command until the server is Close()'d or the
// client gives up, simulating a stuck server for cancellation tests.
func withHangCommand(cmd string) fakeServerOption {
	cmd = strings.ToUpper(strings.TrimSpace(cmd))
	return func(s *fakeIMAPServer) {
		s.hangCmds[cmd] = true
	}
}

// withFolders configures the fake server's LIST/STATUS/SELECT/EXAMINE
// handlers to report the given folder topology instead of the default
// single hard-coded INBOX. Passing an empty/nil slice is equivalent to not
// supplying the option at all (default single-INBOX behavior).
func withFolders(folders []fakeFolder) fakeServerOption {
	return func(s *fakeIMAPServer) {
		s.folders = folders
	}
}

// withCapabilities overrides the fake server's CAPABILITY response with the
// given list of capability tokens (space-joined verbatim into the untagged
// "* CAPABILITY ..." line), instead of the harness's default hard-coded set
// ("IMAP4rev1 AUTH=PLAIN IDLE UIDPLUS MOVE", which notably does NOT include
// CONDSTORE). This lets capability-degradation tests (tasks.md T012,
// research.md §6) configure a server that DOES advertise an extension like
// CONDSTORE, while every test that doesn't supply this option keeps
// observing the original default set unchanged. Passing an empty/nil slice
// is equivalent to not supplying the option at all.
func withCapabilities(caps []string) fakeServerOption {
	return func(s *fakeIMAPServer) {
		s.capabilities = caps
	}
}

// newFakeIMAPServer starts listening on 127.0.0.1:0 and begins accepting
// connections in the background. The caller must defer s.Close().
func newFakeIMAPServer(t *testing.T, opts ...fakeServerOption) *fakeIMAPServer {
	t.Helper()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("fakeIMAPServer: listen: %v", err)
	}

	s := &fakeIMAPServer{
		t:        t,
		ln:       ln,
		addr:     ln.Addr().String(),
		hangCmds: make(map[string]bool),
		closed:   make(chan struct{}),
	}
	for _, opt := range opts {
		opt(s)
	}

	s.wg.Add(1)
	go s.acceptLoop()

	return s
}

// Addr returns the "host:port" the caller should dial.
func (s *fakeIMAPServer) Addr() string {
	return s.addr
}

// Close stops accepting new connections, unblocks any hung command
// goroutines, and waits for background goroutines to finish.
func (s *fakeIMAPServer) Close() {
	s.closeOnce.Do(func() {
		close(s.closed)
		_ = s.ln.Close()
	})
	s.wg.Wait()
}

func (s *fakeIMAPServer) acceptLoop() {
	defer s.wg.Done()
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			select {
			case <-s.closed:
				return
			default:
				return
			}
		}
		s.wg.Add(1)
		go s.handleConn(conn)
	}
}

func (s *fakeIMAPServer) handleConn(conn net.Conn) {
	defer s.wg.Done()
	defer conn.Close()

	// Unblock this connection's blocking reads/writes when the server is
	// closed, so Close() never hangs waiting on a stuck-by-design
	// connection (the hang-command tests rely on this).
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-s.closed:
			_ = conn.Close()
		case <-done:
		}
	}()

	w := bufio.NewWriter(conn)
	r := bufio.NewReader(conn)

	writeLine(w, "* OK [CAPABILITY IMAP4rev1] fakeIMAPServer ready")
	w.Flush()

	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			continue
		}

		tag, cmd, rest := parseCommandLine(line)
		cmdUpper := strings.ToUpper(cmd)

		s.mu.Lock()
		shouldHang := s.hangCmds[cmdUpper]
		s.mu.Unlock()
		if shouldHang {
			// Never respond; block until the server (or the peer) closes
			// the connection.
			<-s.closed
			return
		}

		switch cmdUpper {
		case "CAPABILITY":
			s.mu.Lock()
			caps := s.capabilities
			s.mu.Unlock()
			if len(caps) == 0 {
				writeLine(w, "* CAPABILITY IMAP4rev1 AUTH=PLAIN IDLE UIDPLUS MOVE")
			} else {
				writeLine(w, "* CAPABILITY "+strings.Join(caps, " "))
			}
			writeLine(w, tag+" OK CAPABILITY completed")
			w.Flush()

		case "LOGIN":
			s.mu.Lock()
			reject := s.rejectLogin
			s.mu.Unlock()
			if reject {
				writeLine(w, tag+" NO [AUTHENTICATIONFAILED] LOGIN failed")
			} else {
				writeLine(w, tag+" OK [CAPABILITY IMAP4rev1] LOGIN completed")
			}
			w.Flush()

		case "AUTHENTICATE":
			s.handleAuthenticate(r, w, tag, rest)

		case "LIST":
			s.handleList(w, tag)

		case "SELECT", "EXAMINE":
			folder := s.resolveFolder(firstToken(rest))
			s.mu.Lock()
			s.selectedFolder = folder.Name
			s.mu.Unlock()
			writeLine(w, fmt.Sprintf("* %d EXISTS", folder.Exists))
			writeLine(w, "* 0 RECENT")
			writeLine(w, fmt.Sprintf(`* OK [UIDVALIDITY %d] UIDs valid`, folder.UIDValidity))
			writeLine(w, `* OK [UIDNEXT 2] Predicted next UID`)
			writeLine(w, `* FLAGS (\Seen \Answered \Flagged \Deleted \Draft)`)
			writeLine(w, `* OK [PERMANENTFLAGS (\Seen \Answered \Flagged \Deleted \Draft \*)] Limited`)
			writeLine(w, tag+" OK [READ-WRITE] "+cmdUpper+" completed")
			w.Flush()

		case "STATUS":
			s.handleStatus(w, tag, rest)

		case "FETCH", "UID":
			s.handleFetch(w, tag, cmdUpper, rest)

		case "NOOP":
			writeLine(w, tag+" OK NOOP completed")
			w.Flush()

		case "LOGOUT":
			writeLine(w, "* BYE fakeIMAPServer logging out")
			writeLine(w, tag+" OK LOGOUT completed")
			w.Flush()
			return

		default:
			writeLine(w, tag+" BAD unrecognized command")
			w.Flush()
		}
	}
}

// handleAuthenticate implements just enough of SASL AUTHENTICATE PLAIN to
// let a client that prefers AUTHENTICATE over LOGIN complete a handshake:
// server issues a continuation ("+ \r\n"), client sends one base64 line,
// server accepts/rejects.
func (s *fakeIMAPServer) handleAuthenticate(r *bufio.Reader, w *bufio.Writer, tag, rest string) {
	mechanism := strings.ToUpper(strings.TrimSpace(rest))
	if mechanism != "" && mechanism != "PLAIN" {
		writeLine(w, tag+" NO unsupported SASL mechanism")
		w.Flush()
		return
	}

	writeLine(w, "+ ")
	w.Flush()

	// Consume the client's single-line SASL response.
	if _, err := r.ReadString('\n'); err != nil {
		return
	}

	s.mu.Lock()
	reject := s.rejectLogin
	s.mu.Unlock()
	if reject {
		writeLine(w, tag+" NO [AUTHENTICATIONFAILED] AUTHENTICATE failed")
	} else {
		writeLine(w, tag+" OK [CAPABILITY IMAP4rev1] AUTHENTICATE completed")
	}
	w.Flush()
}

// defaultFakeFolder is the single-INBOX topology used when no withFolders
// option is supplied, matching the harness's original hard-coded behavior.
func defaultFakeFolder() fakeFolder {
	return fakeFolder{
		Name:        "INBOX",
		Delimiter:   "/",
		Attributes:  []string{`\HasNoChildren`},
		UIDValidity: 1,
		Exists:      1,
		Unseen:      0,
	}
}

// handleList writes one untagged LIST response per configured folder (or
// the single default INBOX line if no folders were configured), followed by
// a tagged OK.
func (s *fakeIMAPServer) handleList(w *bufio.Writer, tag string) {
	s.mu.Lock()
	folders := s.folders
	s.mu.Unlock()

	if len(folders) == 0 {
		folders = []fakeFolder{defaultFakeFolder()}
	}

	for _, f := range folders {
		writeLine(w, fmt.Sprintf(`* LIST (%s) "%s" %s`, joinAttrs(f.Attributes), f.Delimiter, f.Name))
	}
	writeLine(w, tag+" OK LIST completed")
	w.Flush()
}

// handleStatus writes an untagged STATUS response reporting the configured
// (or default) MESSAGES/UNSEEN/UIDVALIDITY for the folder named in rest,
// followed by a tagged OK.
func (s *fakeIMAPServer) handleStatus(w *bufio.Writer, tag, rest string) {
	name := firstToken(rest)
	folder := s.resolveFolder(name)
	writeLine(w, fmt.Sprintf(`* STATUS %q (MESSAGES %d UNSEEN %d UIDVALIDITY %d)`,
		folder.Name, folder.Exists, folder.Unseen, folder.UIDValidity))
	writeLine(w, tag+" OK STATUS completed")
	w.Flush()
}

// resolveFolder looks up the configured folder matching name (as it would
// appear unquoted), falling back to the default single-INBOX folder if no
// folders are configured or no match is found.
func (s *fakeIMAPServer) resolveFolder(name string) fakeFolder {
	name = unquoteIMAPString(name)

	s.mu.Lock()
	folders := s.folders
	s.mu.Unlock()

	if len(folders) == 0 {
		return defaultFakeFolder()
	}
	for _, f := range folders {
		if f.Name == name {
			return f
		}
	}
	return defaultFakeFolder()
}

// joinAttrs formats a folder's IMAP attributes for a LIST response body,
// e.g. []string{`\Noselect`, `\HasChildren`} -> `\Noselect \HasChildren`.
func joinAttrs(attrs []string) string {
	return strings.Join(attrs, " ")
}

// unquoteIMAPString strips a single layer of surrounding double quotes from
// s, if present; otherwise returns s unchanged. Sufficient for this
// harness's simplistic (non-literal-aware) command parsing.
func unquoteIMAPString(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		return s[1 : len(s)-1]
	}
	return s
}

// firstToken extracts the leading whitespace-delimited token from rest,
// honoring a quoted first token (which may itself contain spaces), and
// ignoring anything after it (e.g. STATUS's parenthesized item list). This
// is deliberately simplistic, matching parseCommandLine's approach.
func firstToken(rest string) string {
	rest = strings.TrimSpace(rest)
	if rest == "" {
		return ""
	}
	if rest[0] == '"' {
		if end := strings.Index(rest[1:], `"`); end >= 0 {
			return rest[:end+2]
		}
		return rest
	}
	if idx := strings.IndexAny(rest, " ("); idx >= 0 {
		return rest[:idx]
	}
	return rest
}

// handleFetch responds to FETCH/UID FETCH. verb is "FETCH" (sequence-number
// addressed) or "UID" (rest starts with "FETCH <uidset> (...)"). rest is the
// remainder of the command line after the verb.
//
// When the currently-selected folder (tracked via SELECT/EXAMINE, see
// s.selectedFolder) has configured fakeFolder.Messages, this iterates them
// (sequence number = 1-based position in the slice), filters by the
// requested sequence/UID set (parsed minimally by matchesSet below — this is
// deliberately not a full IMAP sequence-set grammar, just enough to support
// "N", "N:M", "N:*", and comma-separated combinations of those, which is all
// T010's ListMessages/FetchWindow pagination tests need), and emits one
// untagged FETCH response per match containing only the data items actually
// present in the request's parenthesized item list (ENVELOPE, FLAGS,
// RFC822.SIZE, BODY[]/BODY.PEEK[]).
//
// When no Messages are configured for the selected folder (including the
// case where no folders were configured at all), it falls back to the
// harness's original hard-coded single fake message (UID 1, streamed as a
// multi-chunk BODY[] literal) so existing tests that predate T010 keep
// passing unchanged.
func (s *fakeIMAPServer) handleFetch(w *bufio.Writer, tag, verb, rest string) {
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

	s.mu.Lock()
	selected := s.selectedFolder
	s.mu.Unlock()
	folder := s.resolveFolder(selected)

	if len(folder.Messages) == 0 {
		s.writeFetchResponse(w, 1, fakeMessage{
			UID:  1,
			Body: "Subject: fake\r\n\r\nHello, streaming world! This is a fake IMAP body.\r\n",
		}, false, false, false, true)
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
		if !matchesSet(setTok, value) {
			continue
		}
		s.writeFetchResponse(w, seq, m, wantEnvelope, wantFlags, wantSize, wantBody)
	}

	writeLine(w, tag+" OK FETCH completed")
	w.Flush()
}

// matchesSet reports whether value falls within any comma-separated member
// of set, where each member is "N" (exact match), "N:M", or "N:*" (M/"*"
// meaning unbounded above). An empty or unparseable set matches everything,
// so a minimal/malformed request degrades to "return everything" rather than
// silently returning nothing.
func matchesSet(set string, value uint32) bool {
	set = strings.TrimSpace(set)
	if set == "" {
		return true
	}
	for _, member := range strings.Split(set, ",") {
		member = strings.TrimSpace(member)
		if member == "" {
			continue
		}
		lo, hi, ok := parseSetMember(member)
		if !ok {
			continue
		}
		if value >= lo && value <= hi {
			return true
		}
	}
	return false
}

// parseSetMember parses one "N", "N:M", or "N:*" sequence/UID-set member
// into an inclusive [lo, hi] range.
func parseSetMember(member string) (lo, hi uint32, ok bool) {
	if idx := strings.Index(member, ":"); idx >= 0 {
		loStr, hiStr := member[:idx], member[idx+1:]
		loVal, err := strconv.ParseUint(loStr, 10, 32)
		if err != nil {
			return 0, 0, false
		}
		if hiStr == "*" {
			return uint32(loVal), ^uint32(0), true
		}
		hiVal, err := strconv.ParseUint(hiStr, 10, 32)
		if err != nil {
			return 0, 0, false
		}
		return uint32(loVal), uint32(hiVal), true
	}
	if member == "*" {
		return 0, ^uint32(0), true
	}
	val, err := strconv.ParseUint(member, 10, 32)
	if err != nil {
		return 0, 0, false
	}
	return uint32(val), uint32(val), true
}

// writeFetchResponse writes one untagged "* <seq> FETCH (...)" response for
// m, including only the data items requested via the want* flags. wantBody
// streams m.Body as a multi-chunk IMAP literal (matching the harness's
// original streaming behavior) so tests can assert incremental reads rather
// than one buffered gulp.
func (s *fakeIMAPServer) writeFetchResponse(w *bufio.Writer, seq uint32, m fakeMessage, wantEnvelope, wantFlags, wantSize, wantBody bool) {
	var b strings.Builder
	fmt.Fprintf(&b, "UID %d", m.UID)
	if wantEnvelope {
		b.WriteString(" ENVELOPE ")
		b.WriteString(formatEnvelope(m))
	}
	if wantFlags {
		fmt.Fprintf(&b, " FLAGS (%s)", strings.Join(m.Flags, " "))
	}
	if wantSize {
		fmt.Fprintf(&b, " RFC822.SIZE %d", m.size())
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
		const chunkSize = 8
		for i := 0; i < len(body); i += chunkSize {
			end := i + chunkSize
			if end > len(body) {
				end = len(body)
			}
			w.WriteString(body[i:end])
			w.Flush()
			time.Sleep(time.Millisecond)
		}
		writeLine(w, ")")
	} else {
		writeLine(w, ")")
	}
	w.Flush()
}

// formatEnvelope renders m's envelope fields as an IMAP ENVELOPE literal per
// RFC 3501 §7.4.2: (date subject from sender reply-to to cc bcc in-reply-to
// message-id). This harness only models From/To (Sender/Reply-To mirror
// From, Cc/Bcc/In-Reply-To are always NIL), which is all T010's tests need.
func formatEnvelope(m fakeMessage) string {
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
	msgID := "NIL"
	if m.MessageID != "" {
		msgID = fmt.Sprintf("%q", "<"+m.MessageID+">")
	}
	return fmt.Sprintf("(%s %s %s %s %s %s NIL NIL NIL %s)",
		dateStr, subject, from, from, from, to, msgID)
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

func writeLine(w *bufio.Writer, s string) {
	w.WriteString(s)
	w.WriteString("\r\n")
}

// parseCommandLine splits a raw IMAP request line "<tag> <command> <rest...>"
// into its three parts. It is deliberately simplistic (no literal/quoted
// string parsing) since fakeIMAPServer only needs to dispatch on the command
// name for the handlers above.
func parseCommandLine(line string) (tag, cmd, rest string) {
	fields := strings.SplitN(line, " ", 3)
	tag = "*"
	if len(fields) > 0 {
		tag = fields[0]
	}
	if len(fields) > 1 {
		cmd = fields[1]
	}
	if len(fields) > 2 {
		rest = fields[2]
	}
	return tag, cmd, rest
}
