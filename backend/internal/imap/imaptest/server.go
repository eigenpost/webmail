package imaptest

import (
	"bufio"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// Server is a minimal in-process IMAP server for unit tests, so they never
// need a live mail server.
//
// It implements just enough of the raw IMAP4rev1 wire protocol to let a real
// go-imap/v2 imapclient.Client (or a raw net.Dial in the simplest cases)
// connect, authenticate, LIST a fake INBOX, and FETCH a message body streamed
// as a multi-chunk IMAP literal. It also supports two test-injectable failure
// modes: rejecting LOGIN/AUTHENTICATE outright, and "hanging" on a configured
// command name so cancellation-path tests can assert the caller unwinds
// cleanly instead of blocking forever.
type Server struct {
	t    testing.TB
	ln   net.Listener
	addr string

	mu          sync.Mutex
	rejectLogin bool
	// password, when set, is the only secret LOGIN accepts (SetPassword).
	password string
	// token, when set, is the only access token AUTHENTICATE XOAUTH2
	// accepts (SetToken); XOAUTH2 is refused while it is empty.
	token        string
	hangCmds     map[string]bool
	folders      []Folder
	capabilities []string
	// fetchedUIDs records, in order, the UID of every message actually
	// included in a FETCH/UID FETCH response written by writeFetchResponse
	// (across every command on this server, ListMessages and Search alike).
	// Search's windowing tests (search_test.go) use this to
	// assert that FETCH is only ever issued for the windowed subset of a
	// search's matched UIDs, not the full match set.
	fetchedUIDs []uint32
	// commandLog records every command verb this server received, in order
	// ("UID EXPUNGE" vs plain "EXPUNGE" kept distinct), so tests can assert
	// a command was never issued (e.g. no mailbox-wide EXPUNGE on Drafts).
	commandLog []string
	// commandLines records every full command line (literals excluded).
	commandLines []string
	// plainAuths records the decoded response of every AUTHENTICATE PLAIN,
	// "authzid\x00authcid\x00password" (Authentications).
	plainAuths []string
	// greeting overrides the server greeting line (WithGreeting).
	greeting string
	// id is the answer to ID, nil to refuse the command (WithID).
	id map[string]string
	// rejectAuthzID refuses AUTHENTICATE PLAIN with an authorization
	// identity (WithRejectAuthzID).
	rejectAuthzID bool
	// appendFails makes APPEND respond NO (WithAppendFailure).
	appendFails bool
	// copyFails makes COPY/UID COPY respond NO (WithCopyFailure).
	copyFails bool
	// copyUIDSets makes COPYUID cover multi-message moves (WithCopyUIDSets).
	copyUIDSets bool
	// fromSearchQuirk makes SEARCH respond BAD when a FROM value contains a
	// space, ":", ",", ";" or "(" (WithGreenmailFromSearchQuirk).
	fromSearchQuirk bool
	// headerFieldsQuirk makes HEADER.FIELDS sections come back empty and
	// leaves In-Reply-To out of ENVELOPE (WithGreenmailHeaderQuirk).
	headerFieldsQuirk bool
	// liveStatusUIDNext makes STATUS report each folder's current UIDNEXT
	// (WithLiveStatusUIDNext).
	liveStatusUIDNext bool
	// failCmds holds command verbs (as logged, e.g. "UID SORT") answered
	// with a tagged NO instead of being handled (WithFailCommand).
	failCmds map[string]bool

	// conns are the open client connections (conns.go); maxOpen is the
	// highest len(conns) seen; refuse makes new connections close at once.
	conns map[*connState]bool
	// uidNext is the next UID per folder name, so UIDs are never reused.
	uidNext map[string]uint32
	// modSeq is the server-wide highest mod-sequence handed out.
	modSeq  uint64
	maxOpen int
	refuse  bool
	// resume is non-nil while the server is paused (SetPaused) and closed
	// when it resumes.
	resume chan struct{}
	// dropNext holds command verbs whose next occurrence closes the
	// connection instead of being answered (DropNextCommand).
	dropNext map[string]bool
	// delays holds command verbs (as logged) answered only after a pause
	// (SetCommandDelay), as a slow but working server would.
	delays map[string]time.Duration
	// snapshotViews freezes each connection's view of its selected folder at
	// SELECT time (WithSnapshotViews).
	snapshotViews bool
	// stallBody makes a BODY[] literal stop halfway (WithStallMidBody).
	stallBody bool
	// bodyChunkDelay is the pause between the small chunks a BODY[]
	// literal is written in (WithBodyChunkDelay); zero means 1ms.
	bodyChunkDelay time.Duration
	// sectionPause holds every BODY[<part>] and BODY[] literal at its halfway point
	// until it is closed (WithSectionPause); nil means no pause.
	sectionPause <-chan struct{}
	// permanentFlags, when non-nil, replaces the PERMANENTFLAGS list SELECT
	// reports (SetPermanentFlags).
	permanentFlags []string

	closed    chan struct{}
	closeOnce sync.Once
	wg        sync.WaitGroup
}

// Folder describes one mailbox the fake server can report via LIST and
// answer STATUS/SELECT/EXAMINE requests about, for tests that need more than
// the default single-INBOX topology.
type Folder struct {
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
	// StatusUIDNext, when non-zero, is added to STATUS answers as UIDNEXT.
	// Zero leaves it out, as a server that doesn't answer it would.
	StatusUIDNext uint32
	// Messages configures this folder's FETCH/UID FETCH responses. When
	// nil/empty, handleFetch falls back to the harness's original hard-coded
	// single-message behavior so tests that don't configure Messages
	// (fake_server_self_test.go's TestFakeServer_*, folders_test.go) keep
	// passing unchanged.
	Messages []Message
	// Subscribed tracks this folder's subscription state, toggled by
	// SUBSCRIBE/UNSUBSCRIBE and surfaced dynamically as a
	// "\Subscribed" attribute on LIST responses -- kept
	// separate from the static Attributes slice above since it is the one
	// piece of folder state this harness mutates via a dedicated
	// SUBSCRIBE/UNSUBSCRIBE command pair, rather than being part of a test's
	// initial WithFolders topology.
	Subscribed bool
	// StatusNonExistent makes handleStatus respond "NO [NONEXISTENT]" for
	// this folder instead of a normal STATUS response, regardless of its
	// Attributes -- reproduces a real Gmail quirk (its "[Gmail]" namespace
	// container is listed without \Noselect, yet STATUS on it fails
	// NONEXISTENT), for folders_test.go's ListFolders coverage of that case.
	StatusNonExistent bool
	// SelectFails makes SELECT/EXAMINE answer "NO [NONEXISTENT]" for this
	// folder although LIST reports it, as a server listing a mailbox it
	// won't open would (all-folders search skips such folders).
	SelectFails bool
	// SpecialUseOnRequest are SPECIAL-USE attributes (e.g. `\Drafts`)
	// reported only when the LIST command's RETURN clause includes
	// SPECIAL-USE -- Gmail's behavior once any RETURN option is sent.
	SpecialUseOnRequest []string
	// RealFetch disables handleFetch's hard-coded single-message fallback
	// for this folder: an empty Messages slice then really means "no
	// messages" (a FETCH for any UID returns nothing). Set automatically
	// for folders created via CREATE or written to via APPEND,
	// where a phantom UID 1 would make a missing draft look present.
	RealFetch bool
}

// Message describes one message a fake folder's FETCH/UID FETCH handler
// can report, carrying just enough envelope/flag/size/body data for
// Session.ListMessages tests to assert mapping into MessageSummary.
type Message struct {
	// UID is the message's IMAP UID. The message's IMAP sequence number is
	// implied by its 1-based position within the owning Folder.Messages
	// slice (this harness does not model expunged/gappy sequence numbers).
	UID uint32
	// From/To are envelope address lists, each entry formatted as either
	// "Name <user@host>" or plain "user@host".
	From []string
	To   []string
	// RawTo, when set, is written as the ENVELOPE's To address list
	// exactly as given, in place of To: a test can send an address list
	// the client cannot decode, as some servers do for odd headers.
	RawTo string
	// Subject is the envelope subject.
	Subject string
	// ContentType is the Content-Type header's value, for HEADER searches;
	// it is not otherwise reported.
	ContentType string
	// Date is the envelope date, also used as the internal date by the
	// SINCE, BEFORE and ON search keys.
	Date time.Time
	// MessageID is the envelope Message-ID (without surrounding angle
	// brackets; they are added when formatting the wire response).
	MessageID string
	// InReplyTo is the envelope In-Reply-To, written as is (e.g.
	// "<a@example.org>"); empty means NIL. WithGreenmailHeaderQuirk always
	// writes NIL.
	InReplyTo string
	// Flags are the message's IMAP flags, e.g. []string{`\Seen`}.
	Flags []string
	// Body is the literal content returned for BODY[]/BODY.PEEK[]. Its
	// length also determines RFC822.SIZE unless Size is explicitly set.
	Body string
	// Size overrides the reported RFC822.SIZE; if zero, len(Body) is used.
	Size uint32
	// ModSeq is the message's CONDSTORE mod-sequence (RFC 7162), raised on
	// every flag change.
	ModSeq uint64
	// InternalDate is reported by INTERNALDATE and set by APPEND's date;
	// zero falls back to Date.
	InternalDate time.Time
}

// DateTimeLayout is IMAP's date-time, as INTERNALDATE and APPEND write it.
const DateTimeLayout = "_2-Jan-2006 15:04:05 -0700"

// internalDate is the date INTERNALDATE reports for m.
func (m Message) internalDate() time.Time {
	if !m.InternalDate.IsZero() {
		return m.InternalDate
	}
	return m.Date
}

// size returns the RFC822 size to report for m: the explicit Size override
// if set, else the length of Body.
func (m Message) size() uint32 {
	if m.Size != 0 {
		return m.Size
	}
	return uint32(len(m.Body))
}

// effectiveCapabilitiesLocked returns s.capabilities, or
// DefaultCapabilities when no override was configured -- the single
// source of truth both the CAPABILITY command handler and any other
// capability-gated behavior in this harness (e.g. whether to emit a COPYUID
// response code) must consult, so the two can never silently disagree the
// way an inline duplicate of the default list would risk. Callers must hold
// s.mu.
func (s *Server) effectiveCapabilitiesLocked() []string {
	if len(s.capabilities) == 0 {
		return DefaultCapabilities
	}
	return s.capabilities
}

// NewServer starts listening on 127.0.0.1:0 and begins accepting
// connections in the background. The caller must defer s.Close().
func NewServer(t testing.TB, opts ...Option) *Server {
	t.Helper()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Server: listen: %v", err)
	}

	s := &Server{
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
func (s *Server) Addr() string {
	return s.addr
}

// FetchedUIDs returns a copy of every UID that has been included in a
// FETCH/UID FETCH response so far (see Server.fetchedUIDs).
func (s *Server) FetchedUIDs() []uint32 {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]uint32, len(s.fetchedUIDs))
	copy(out, s.fetchedUIDs)
	return out
}

// Close stops accepting new connections, unblocks any hung command
// goroutines, and waits for background goroutines to finish.
func (s *Server) Close() {
	s.closeOnce.Do(func() {
		close(s.closed)
		s.closeQuietly(s.ln, "listener")
	})
	s.wg.Wait()
}

// closeQuietly closes c, reporting a failure through the test log. A
// socket that is already closed is not a failure: the fake closes the same
// connection from several teardown paths (DropConnections, server Close,
// handler exit). Callers run before Close returns, so the test is still
// live for Logf.
func (s *Server) closeQuietly(c io.Closer, what string) {
	if err := c.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
		s.t.Logf("imaptest: close %s: %v", what, err)
	}
}

func (s *Server) acceptLoop() {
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

func (s *Server) handleConn(conn net.Conn) {
	defer s.wg.Done()
	defer s.closeQuietly(conn, "connection")

	if s.refusing() {
		return
	}

	// Unblock this connection's blocking reads/writes when the server is
	// closed, so Close() never hangs waiting on a stuck-by-design
	// connection (the hang-command tests rely on this).
	// Counted in s.wg (handleConn's own count keeps it above zero) so that
	// it, and its Logf, finish before Close returns.
	done := make(chan struct{})
	defer close(done)
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		select {
		case <-s.closed:
			s.closeQuietly(conn, "connection on server close")
		case <-done:
		}
	}()

	w := bufio.NewWriter(conn)
	r := bufio.NewReader(conn)
	cs := &connState{conn: conn, w: w}
	s.register(cs)
	defer s.unregister(cs)

	if !s.waitResumed() {
		return
	}
	s.mu.Lock()
	greeting := s.greeting
	s.mu.Unlock()
	if greeting == "" {
		greeting = "* OK [CAPABILITY IMAP4rev1] Server ready"
	}
	writeLine(w, greeting)
	w.Flush()

	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		if !s.waitResumed() {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			continue
		}

		tag, cmd, rest := parseCommandLine(line)
		cmdUpper := strings.ToUpper(cmd)

		logged := cmdUpper
		if cmdUpper == "UID" {
			logged = "UID " + strings.ToUpper(firstToken(rest))
		}
		s.mu.Lock()
		s.commandLog = append(s.commandLog, logged)
		s.commandLines = append(s.commandLines, line)
		drop := s.dropNext[logged]
		delete(s.dropNext, logged)
		s.mu.Unlock()
		if drop {
			return // closes the socket without answering (DropNextCommand)
		}

		s.mu.Lock()
		shouldHang := s.hangCmds[cmdUpper]
		delay := s.delays[logged]
		s.mu.Unlock()
		if delay > 0 {
			select {
			case <-time.After(delay):
			case <-s.closed:
				return
			}
		}
		if shouldHang {
			// Never respond; block until the server (or the peer) closes
			// the connection.
			<-s.closed
			return
		}

		s.mu.Lock()
		shouldFail := s.failCmds[logged]
		s.mu.Unlock()
		if shouldFail {
			writeLine(w, tag+" NO [SERVERBUG] command failed (WithFailCommand)")
			w.Flush()
			continue
		}

		switch cmdUpper {
		case "CAPABILITY":
			s.mu.Lock()
			caps := s.effectiveCapabilitiesLocked()
			s.mu.Unlock()
			writeLine(w, "* CAPABILITY "+strings.Join(caps, " "))
			writeLine(w, tag+" OK CAPABILITY completed")
			w.Flush()

		case "LOGIN":
			s.mu.Lock()
			reject := s.rejectLogin || (s.password != "" && loginPassword(rest) != s.password)
			s.mu.Unlock()
			if reject {
				writeLine(w, tag+" NO [AUTHENTICATIONFAILED] LOGIN failed")
			} else {
				writeLine(w, tag+" OK [CAPABILITY IMAP4rev1] LOGIN completed")
			}
			w.Flush()

		case "AUTHENTICATE":
			s.handleAuthenticate(r, w, tag, rest)

		case "ID":
			s.mu.Lock()
			id := s.id
			s.mu.Unlock()
			if id == nil {
				writeLine(w, tag+" BAD unrecognized command")
			} else {
				keys := make([]string, 0, len(id))
				for k := range id {
					keys = append(keys, k)
				}
				sort.Strings(keys)
				fields := make([]string, 0, 2*len(keys))
				for _, k := range keys {
					fields = append(fields, strconv.Quote(k), strconv.Quote(id[k]))
				}
				writeLine(w, "* ID ("+strings.Join(fields, " ")+")")
				writeLine(w, tag+" OK ID completed")
			}
			w.Flush()

		case "LIST":
			s.handleList(w, tag, rest)

		case "SELECT", "EXAMINE":
			if !s.folderExists(firstToken(rest)) {
				cs.selected, cs.view = "", nil
				writeLine(w, tag+" NO [NONEXISTENT] Unknown Mailbox")
				w.Flush()
				continue
			}
			folder := s.resolveFolder(firstToken(rest))
			cs.selected = folder.Name
			s.takeSnapshot(cs, folder)
			writeLine(w, fmt.Sprintf("* %d EXISTS", selectExists(folder)))
			writeLine(w, "* 0 RECENT")
			writeLine(w, fmt.Sprintf(`* OK [UIDVALIDITY %d] UIDs valid`, folder.UIDValidity))
			if modSeq, ok := s.highestModSeq(); ok {
				writeLine(w, fmt.Sprintf(`* OK [HIGHESTMODSEQ %d] Highest`, modSeq))
			}
			writeLine(w, fmt.Sprintf(`* OK [UIDNEXT %d] Predicted next UID`, s.uidNextOf(folder)))
			writeLine(w, `* FLAGS (\Seen \Answered \Flagged \Deleted \Draft)`)
			writeLine(w, "* OK [PERMANENTFLAGS ("+s.permanentFlagList()+")] Limited")
			writeLine(w, tag+" OK [READ-WRITE] "+cmdUpper+" completed")
			w.Flush()

		case "STATUS":
			s.handleStatus(w, tag, rest)

		case "FETCH":
			s.handleFetch(cs, w, tag, cmdUpper, rest)

		case "SEARCH":
			s.handleSearch(cs, w, tag, false, rest)

		case "SORT":
			s.handleSort(cs, w, tag, false, rest)

		case "UID":
			s.handleUID(cs, w, tag, rest)

		case "STORE":
			s.handleStore(cs, w, tag, false, rest)

		case "COPY":
			s.handleCopyOrMove(cs, w, tag, false, false, rest)

		case "MOVE":
			s.handleCopyOrMove(cs, w, tag, false, true, rest)

		case "EXPUNGE":
			s.handleExpunge(cs, w, tag, false, "")

		case "CREATE":
			s.handleCreate(w, tag, rest)

		case "APPEND":
			if !s.handleAppend(cs, r, w, tag, rest) {
				return
			}

		case "RENAME":
			s.handleRename(cs, w, tag, rest)

		case "DELETE":
			s.handleDelete(w, tag, rest)

		case "SUBSCRIBE":
			s.handleSubscribe(w, tag, rest)

		case "UNSUBSCRIBE":
			s.handleUnsubscribe(w, tag, rest)

		case "IDLE":
			if !s.handleIdle(cs, r, w, tag) {
				return
			}

		case "NOOP":
			writeLine(w, tag+" OK NOOP completed")
			w.Flush()

		case "LOGOUT":
			writeLine(w, "* BYE Server logging out")
			writeLine(w, tag+" OK LOGOUT completed")
			w.Flush()
			return

		default:
			writeLine(w, tag+" BAD unrecognized command")
			w.Flush()
		}
	}
}

// handleAuthenticate implements just enough of SASL AUTHENTICATE PLAIN and
// XOAUTH2 to let a client that prefers AUTHENTICATE over LOGIN complete a
// handshake: an initial response given on the command line (SASL-IR) or
// after a continuation ("+ "), then accept or reject.
func (s *Server) handleAuthenticate(r *bufio.Reader, w *bufio.Writer, tag, rest string) {
	fields := strings.Fields(rest)
	mechanism := ""
	if len(fields) > 0 {
		mechanism = strings.ToUpper(fields[0])
	}
	if mechanism != "" && mechanism != "PLAIN" && mechanism != "XOAUTH2" {
		writeLine(w, tag+" NO unsupported SASL mechanism")
		w.Flush()
		return
	}

	var response string
	if len(fields) > 1 {
		response = fields[1]
	} else {
		writeLine(w, "+ ")
		w.Flush()
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		response = strings.TrimRight(line, "\r\n")
	}

	s.mu.Lock()
	reject := s.rejectLogin
	token := s.token
	if mechanism == "PLAIN" {
		if raw, err := base64.StdEncoding.DecodeString(response); err == nil {
			s.plainAuths = append(s.plainAuths, string(raw))
			if authzid, _, _ := strings.Cut(string(raw), "\x00"); s.rejectAuthzID && authzid != "" {
				reject = true
			}
		}
	}
	s.mu.Unlock()
	if mechanism == "XOAUTH2" && !reject {
		reject = token == "" || xoauth2Token(response) != token
		if reject {
			// As Gmail and Microsoft do: a JSON status as a challenge, an
			// empty answer from the client, then the refusal.
			writeLine(w, "+ "+base64.StdEncoding.EncodeToString([]byte(`{"status":"401","schemes":"bearer"}`)))
			w.Flush()
			if _, err := r.ReadString('\n'); err != nil {
				return
			}
		}
	}
	if reject {
		writeLine(w, tag+" NO [AUTHENTICATIONFAILED] AUTHENTICATE failed")
	} else {
		writeLine(w, tag+" OK [CAPABILITY IMAP4rev1] AUTHENTICATE completed")
	}
	w.Flush()
}

// xoauth2Token is the bearer token in a base64 XOAUTH2 initial response,
// "" when it has none.
func xoauth2Token(response string) string {
	raw, err := base64.StdEncoding.DecodeString(response)
	if err != nil {
		return ""
	}
	for _, part := range strings.Split(string(raw), "\x01") {
		if t, ok := strings.CutPrefix(part, "auth=Bearer "); ok {
			return t
		}
	}
	return ""
}

// defaultFolder is the single-INBOX topology used when no WithFolders
// option is supplied, matching the harness's original hard-coded behavior.
func defaultFolder() Folder {
	return Folder{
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
// a tagged OK. This harness doesn't parse LIST's own command arguments (the
// dispatch switch in handleConn discards rest for LIST entirely), so a
// RETURN (SUBSCRIBED) option has no wire
// effect to detect here -- instead, "\Subscribed" is unconditionally
// appended for any folder whose Subscribed state is true, which is
// sufficient for every test this harness serves (none configure a LIST call
// that must observe the *absence* of RETURN (SUBSCRIBED) suppressing
// "\Subscribed").
// handleList writes LIST responses for the configured folders. rest is the
// raw command text after "LIST" (e.g. `"" "*" RETURN (SUBSCRIBED)`) --
// "\Subscribed" is only included in a folder's attributes when rest
// actually contains a RETURN (SUBSCRIBED) clause (RFC 5258 LIST-EXTENDED),
// matching real IMAP server behavior: a plain LIST with no RETURN clause
// never reports subscription state, regardless of a folder's underlying
// subscribed bookkeeping. This distinction is what a live run against
// Greenmail caught: Session.ListFolders (folders.go) must not
// send a RETURN clause at all when the server hasn't advertised
// LIST-EXTENDED, and this harness needs to actually reflect that choice
// back in its response to make the distinction testable.
func (s *Server) handleList(w *bufio.Writer, tag, rest string) {
	upper := strings.ToUpper(rest)
	returnSubscribed := strings.Contains(upper, "RETURN") && strings.Contains(upper, "SUBSCRIBED")
	returnSpecialUse := strings.Contains(upper, "RETURN") && strings.Contains(upper, "SPECIAL-USE")
	// RFC 5819 LIST-STATUS: "RETURN (... STATUS (MESSAGES ...))".
	returnStatus := strings.Contains(upper, "RETURN") && strings.Contains(upper, "STATUS (")

	s.mu.Lock()
	folders := s.folders
	s.mu.Unlock()

	if len(folders) == 0 {
		folders = []Folder{defaultFolder()}
	}

	for _, f := range folders {
		attrs := f.Attributes
		if f.Subscribed && returnSubscribed {
			attrs = append(append([]string{}, attrs...), `\Subscribed`)
		}
		if returnSpecialUse {
			attrs = append(append([]string{}, attrs...), f.SpecialUseOnRequest...)
		}
		// The mailbox name is always quoted (%q, matching handleStatus's own
		// mailbox-name formatting below) rather than written as a bare atom
		// -- a name containing a space (e.g. "Old Project") is not valid
		// IMAP atom syntax and would otherwise be misparsed by the client's
		// wire decoder as multiple tokens. Go's %q escaping (backslash and
		// double-quote) matches IMAP quoted-string escaping closely enough
		// for this harness's plain-ASCII test fixture names.
		writeLine(w, fmt.Sprintf(`* LIST (%s) "%s" %q`, joinAttrs(attrs), f.Delimiter, f.Name))
		if returnStatus && !containsFold(attrs, `\Noselect`) {
			writeLine(w, fmt.Sprintf(`* STATUS %q (MESSAGES %d UNSEEN %d UIDVALIDITY %d)`, f.Name, f.Exists, f.Unseen, f.UIDValidity))
		}
	}
	writeLine(w, tag+" OK LIST completed")
	w.Flush()
}

// handleStatus writes an untagged STATUS response reporting the configured
// (or default) MESSAGES/UNSEEN/UIDVALIDITY for the folder named in rest,
// followed by a tagged OK.
func (s *Server) handleStatus(w *bufio.Writer, tag, rest string) {
	name := firstToken(rest)
	folder := s.resolveFolder(name)
	if folder.StatusNonExistent {
		writeLine(w, fmt.Sprintf(`%s NO [NONEXISTENT] Invalid folder: %s (Failure)`, tag, folder.Name))
		w.Flush()
		return
	}
	exists, unseen := folder.Exists, folder.Unseen
	if folder.RealFetch {
		exists, unseen = uint32(len(folder.Messages)), 0
		for _, m := range folder.Messages {
			if !containsFold(m.Flags, `\Seen`) {
				unseen++
			}
		}
	}
	s.mu.Lock()
	live := s.liveStatusUIDNext
	s.mu.Unlock()
	uidNext := ""
	switch {
	case folder.StatusUIDNext != 0:
		uidNext = fmt.Sprintf(" UIDNEXT %d", folder.StatusUIDNext)
	case live:
		uidNext = fmt.Sprintf(" UIDNEXT %d", s.uidNextOf(folder))
	}
	writeLine(w, fmt.Sprintf(`* STATUS %q (MESSAGES %d UNSEEN %d UIDVALIDITY %d%s)`,
		folder.Name, exists, unseen, folder.UIDValidity, uidNext))
	writeLine(w, tag+" OK STATUS completed")
	w.Flush()
}

// resolveFolder looks up the configured folder matching name (as it would
// appear unquoted), falling back to the default single-INBOX folder if no
// folders are configured or no match is found.
func (s *Server) resolveFolder(name string) Folder {
	name = unquoteIMAPString(name)

	s.mu.Lock()
	defer s.mu.Unlock()

	if len(s.folders) == 0 {
		return defaultFolder()
	}
	for _, f := range s.folders {
		if f.Name == name {
			// Copy Messages: other connections may change the folder
			// while the caller iterates it.
			f.Messages = append([]Message(nil), f.Messages...)
			return f
		}
	}
	return defaultFolder()
}

// joinAttrs formats a folder's IMAP attributes for a LIST response body,
// e.g. []string{`\Noselect`, `\HasChildren`} -> `\Noselect \HasChildren`.
func joinAttrs(attrs []string) string {
	return strings.Join(attrs, " ")
}

// loginPassword returns the password argument of a LOGIN command line
// (the last of its two arguments; test passwords hold no spaces).
func loginPassword(rest string) string {
	fields := strings.Fields(rest)
	if len(fields) == 0 {
		return ""
	}
	return unquoteIMAPString(fields[len(fields)-1])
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

// handleUID dispatches a "UID <subcommand> ..." request (rest is everything
// after the "UID" token) to the matching handler, so message-actions'
// UID STORE/UID COPY/UID MOVE/UID EXPUNGE requests (Session.SetFlags/Move)
// are handled alongside the pre-existing UID FETCH support.
func (s *Server) handleUID(cs *connState, w *bufio.Writer, tag, rest string) {
	trimmed := strings.TrimSpace(rest)
	subVerb := firstToken(trimmed)
	subVerbUpper := strings.ToUpper(subVerb)
	remainder := strings.TrimSpace(trimmed[len(subVerb):])

	switch subVerbUpper {
	case "FETCH":
		s.handleFetch(cs, w, tag, "UID", trimmed)
	case "SEARCH":
		s.handleSearch(cs, w, tag, true, remainder)
	case "SORT":
		s.handleSort(cs, w, tag, true, remainder)
	case "STORE":
		s.handleStore(cs, w, tag, true, remainder)
	case "COPY":
		s.handleCopyOrMove(cs, w, tag, true, false, remainder)
	case "MOVE":
		s.handleCopyOrMove(cs, w, tag, true, true, remainder)
	case "EXPUNGE":
		s.handleExpunge(cs, w, tag, true, remainder)
	default:
		writeLine(w, tag+" BAD unrecognized UID subcommand")
		w.Flush()
	}
}

// findFolderIndexLocked returns the index into s.folders of the folder named
// name, or -1 if not found (including when no folders are configured at
// all, i.e. the harness's default single-INBOX topology, which this set of
// handlers -- unlike LIST/STATUS/SELECT/FETCH -- does not attempt to
// synthesize a mutable stand-in for). Callers must hold s.mu.
func (s *Server) findFolderIndexLocked(name string) int {
	for i, f := range s.folders {
		if f.Name == name {
			return i
		}
	}
	return -1
}

// parseParenList extracts and space-splits the contents of the first
// "(...)" group in s, e.g. "(\\Seen \\Flagged)" -> ["\\Seen", "\\Flagged"].
// Returns nil if s has no parenthesized group.
func parseParenList(s string) []string {
	start := strings.Index(s, "(")
	if start < 0 {
		return nil
	}
	end := strings.LastIndex(s, ")")
	if end <= start {
		return nil
	}
	return strings.Fields(s[start+1 : end])
}

// containsFold reports whether list contains value using a case-insensitive
// match (IMAP flags are case-insensitive per RFC 3501).
func containsFold(list []string, value string) bool {
	for _, v := range list {
		if strings.EqualFold(v, value) {
			return true
		}
	}
	return false
}

// removeFold returns list with every element matching (case-insensitively)
// any entry in remove filtered out.
func removeFold(list []string, remove []string) []string {
	kept := make([]string, 0, len(list))
	for _, v := range list {
		if !containsFold(remove, v) {
			kept = append(kept, v)
		}
	}
	return kept
}

// MatchesSet reports whether value falls within any comma-separated member
// of set, where each member is "N" (exact match), "N:M", or "N:*" (M/"*"
// meaning unbounded above). An empty or unparseable set matches everything,
// so a minimal/malformed request degrades to "return everything" rather than
// silently returning nothing.
func MatchesSet(set string, value uint32) bool {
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

func writeLine(w *bufio.Writer, s string) {
	w.WriteString(s)
	w.WriteString("\r\n")
}

// parseCommandLine splits a raw IMAP request line "<tag> <command> <rest...>"
// into its three parts. It is deliberately simplistic (no literal/quoted
// string parsing) since Server only needs to dispatch on the command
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

// MessagesIn returns a copy of folder's current messages.
func (s *Server) MessagesIn(folder string) []Message {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := s.findFolderIndexLocked(folder)
	if idx < 0 {
		return nil
	}
	out := make([]Message, len(s.folders[idx].Messages))
	copy(out, s.folders[idx].Messages)
	return out
}

// Authentications returns every AUTHENTICATE PLAIN response received so far,
// decoded: "authzid\x00authcid\x00password".
func (s *Server) Authentications() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.plainAuths...)
}

// commands returns a copy of every command verb received so far.
func (s *Server) Commands() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, len(s.commandLog))
	copy(out, s.commandLog)
	return out
}

// greenmailFromValueRe matches the quoted value of a FROM search key, in
// either the FROM "v" or HEADER FROM "v" form.
var greenmailFromValueRe = regexp.MustCompile(`(?i)FROM "([^"]*)"`)

// changedSinceRe matches a FETCH modifier "CHANGEDSINCE <n>".
var changedSinceRe = regexp.MustCompile(`CHANGEDSINCE (\d+)`)

// lines returns a copy of every full command line received so far.
func (s *Server) Lines() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, len(s.commandLines))
	copy(out, s.commandLines)
	return out
}
