package imaptest

import (
	"bufio"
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

// Server is a minimal in-process IMAP server used by this package's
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
type Server struct {
	t    testing.TB
	ln   net.Listener
	addr string

	mu          sync.Mutex
	rejectLogin bool
	// password, when set, is the only secret LOGIN accepts (SetPassword).
	password     string
	hangCmds     map[string]bool
	folders      []Folder
	capabilities []string
	// fetchedUIDs records, in order, the UID of every message actually
	// included in a FETCH/UID FETCH response written by writeFetchResponse
	// (across every command on this server, ListMessages and Search alike).
	// Search's windowing tests (search_test.go, tasks.md T004) use this to
	// assert that FETCH is only ever issued for the windowed subset of a
	// search's matched UIDs, not the full match set.
	fetchedUIDs []uint32
	// commandLog records every command verb this server received, in order
	// ("UID EXPUNGE" vs plain "EXPUNGE" kept distinct), so tests can assert
	// a command was never issued (specs/009 tasks.md T021/T031: no
	// mailbox-wide EXPUNGE on Drafts).
	commandLog []string
	// commandLines records every full command line (literals excluded).
	commandLines []string
	// greeting overrides the server greeting line (WithGreeting).
	greeting string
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
// the default single-INBOX topology (T009 ListFolders and beyond).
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
	// Messages configures this folder's FETCH/UID FETCH responses (T010:
	// Session.ListMessages tests). When nil/empty, handleFetch falls back to
	// the harness's original hard-coded single-message behavior so existing
	// tests that don't configure Messages (fake_server_self_test.go's
	// TestFakeServer_* and T009's folders_test.go, once T014 lands) keep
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
}

// size returns the RFC822 size to report for m: the explicit Size override
// if set, else the length of Body.
func (m Message) size() uint32 {
	if m.Size != 0 {
		return m.Size
	}
	return uint32(len(m.Body))
}

// Option configures a Server at construction time.
type Option func(*Server)

// WithGreenmailFromSearchQuirk reproduces Greenmail 2.1.0 (probed live):
// a SEARCH whose FROM value contains a space, ":", ",", ";" or "(" fails as
// a whole with BAD, even when FROM is only one branch of an OR.
func WithGreenmailFromSearchQuirk() Option {
	return func(s *Server) {
		s.fromSearchQuirk = true
	}
}

// WithGreenmailHeaderQuirk reproduces Greenmail 2.1.0 as the conversation
// index met it: every BODY[HEADER.FIELDS (...)] section comes
// back as an empty literal and ENVELOPE's In-Reply-To is always NIL, while
// BODY[HEADER] still carries the whole header.
func WithGreenmailHeaderQuirk() Option {
	return func(s *Server) {
		s.headerFieldsQuirk = true
	}
}

// WithCopyUIDSets makes UID COPY and UID MOVE of several messages answer
// COPYUID with UID sets, as real servers do. Without it only single-message
// commands carry COPYUID.
func WithCopyUIDSets() Option {
	return func(s *Server) { s.copyUIDSets = true }
}

// WithGreeting replaces the server's greeting line, e.g. to identify as
// GreenMail.
func WithGreeting(line string) Option {
	return func(s *Server) {
		s.greeting = line
	}
}

// WithAppendFailure makes every APPEND respond NO, after consuming the
// literal, for specs/009's "APPEND fails" cases.
func WithAppendFailure() Option {
	return func(s *Server) {
		s.appendFails = true
	}
}

// WithCopyFailure makes every COPY/UID COPY respond NO without copying
// anything (MOVE is unaffected), for the move fallback's "COPY failed" case
// (specs/011 research.md R1).
func WithCopyFailure() Option {
	return func(s *Server) {
		s.copyFails = true
	}
}

// WithRejectLogin makes every LOGIN/AUTHENTICATE attempt fail with a tagged
// NO response, simulating invalid/expired credentials (the
// ErrReauthRequired path).
func WithRejectLogin() Option {
	return func(s *Server) {
		s.rejectLogin = true
	}
}

// WithHangCommand configures the server to never respond to the named IMAP
// command (case-insensitive, e.g. "FETCH"). The connection simply stops
// producing output for that command until the server is Close()'d or the
// client gives up, simulating a stuck server for cancellation tests.
func WithHangCommand(cmd string) Option {
	cmd = strings.ToUpper(strings.TrimSpace(cmd))
	return func(s *Server) {
		s.hangCmds[cmd] = true
	}
}

// WithFailCommand makes the server answer every occurrence of cmd (a
// verb as the command log records it, e.g. "UID SORT") with a tagged NO,
// as a server that advertises an extension but fails it would.
func WithFailCommand(cmd string) Option {
	cmd = strings.ToUpper(strings.TrimSpace(cmd))
	return func(s *Server) {
		if s.failCmds == nil {
			s.failCmds = make(map[string]bool)
		}
		s.failCmds[cmd] = true
	}
}

// WithStallMidBody makes the server send only the first half of every
// BODY[] literal and then go silent until the server is Close()'d, as a
// stalled server would mid-download.
func WithStallMidBody() Option {
	return func(s *Server) {
		s.stallBody = true
	}
}

// WithBodyChunkDelay makes the server pause d between the 8-byte chunks of
// every BODY[] literal (default 1ms), as a slow but steadily progressing
// server would on a large download.
func WithBodyChunkDelay(d time.Duration) Option {
	return func(s *Server) {
		s.bodyChunkDelay = d
	}
}

// WithSectionPause makes the server send the first half of every
// BODY[<part>] and whole-message BODY[] literal, then wait until release
// is closed (or the server is Close()'d) before sending the rest, so a
// test can prove the client hands out a part's bytes before the server has
// finished sending it. Under it a BODY[] literal is paced like a section
// (64 KiB chunks past 4 KiB), not in 8-byte chunks.
func WithSectionPause(release <-chan struct{}) Option {
	return func(s *Server) {
		s.sectionPause = release
	}
}

// WithFolders configures the fake server's LIST/STATUS/SELECT/EXAMINE
// handlers to report the given folder topology instead of the default
// single hard-coded INBOX. Passing an empty/nil slice is equivalent to not
// supplying the option at all (default single-INBOX behavior).
func WithFolders(folders []Folder) Option {
	return func(s *Server) {
		s.folders = folders
	}
}

// WithLiveStatusUIDNext makes STATUS answer UIDNEXT with the folder's
// current next UID, the one SELECT reports, so a client polling STATUS sees
// mail added with AppendFromOutside. A folder's StatusUIDNext still wins
// when set.
func WithLiveStatusUIDNext() Option {
	return func(s *Server) { s.liveStatusUIDNext = true }
}

// WithCapabilities overrides the fake server's CAPABILITY response with the
// given list of capability tokens (space-joined verbatim into the untagged
// "* CAPABILITY ..." line), instead of the harness's default hard-coded set
// ("IMAP4rev1 AUTH=PLAIN IDLE UIDPLUS MOVE", which notably does NOT include
// CONDSTORE). This lets capability-degradation tests (tasks.md T012,
// research.md §6) configure a server that DOES advertise an extension like
// CONDSTORE, while every test that doesn't supply this option keeps
// observing the original default set unchanged. Passing an empty/nil slice
// is equivalent to not supplying the option at all.
func WithCapabilities(caps []string) Option {
	return func(s *Server) {
		s.capabilities = caps
	}
}

// DefaultCapabilities is what the harness reports (and any capability
// check below observes) when no WithCapabilities override is supplied --
// callers must hold s.mu.
var DefaultCapabilities = []string{"IMAP4rev1", "AUTH=PLAIN", "IDLE", "UIDPLUS", "MOVE"}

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

// handleAuthenticate implements just enough of SASL AUTHENTICATE PLAIN to
// let a client that prefers AUTHENTICATE over LOGIN complete a handshake:
// server issues a continuation ("+ \r\n"), client sends one base64 line,
// server accepts/rejects.
func (s *Server) handleAuthenticate(r *bufio.Reader, w *bufio.Writer, tag, rest string) {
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
// subscribed bookkeeping. This distinction is what a live quickstart.md
// run against Greenmail caught: Session.ListFolders (folders.go) must not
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

// handleSearch responds to SEARCH/UID SEARCH (isUID selects which). rest is
// everything after the verb, e.g. `OR (SUBJECT "kw") (FROM "kw") OR (FROM
// "kw") (BODY "kw")` -- the wire form go-imap/v2's imapclient encodes for an
// imap.SearchCriteria built from Header{Subject,From}/Body fields combined
// via Or (see search.go's searchCriteriaFor). Supports the
// HEADER/SUBJECT/FROM/TO/BODY/TEXT/ALL, flag and keyword, SINCE/BEFORE/ON,
// LARGER/SMALLER and UID search keys, "(" ")" grouping, NOT and OR, which
// is all Session.Search (search.go) and this package's tests need --
// deliberately not a full IMAP search-key grammar. Writes one untagged
// "* SEARCH <n1> <n2> ..." response (sequence numbers for plain SEARCH, UIDs
// for UID SEARCH, per RFC 3501 §7.2.5), preserving the matched messages'
// order within the currently-selected folder's Folder.Messages slice.
func (s *Server) handleSearch(cs *connState, w *bufio.Writer, tag string, isUID bool, rest string) {
	s.mu.Lock()
	quirk := s.fromSearchQuirk
	s.mu.Unlock()
	if quirk {
		for _, m := range greenmailFromValueRe.FindAllStringSubmatch(rest, -1) {
			if strings.ContainsAny(m[1], " :,;(") {
				writeLine(w, tag+" BAD Search command not supported")
				w.Flush()
				return
			}
		}
	}

	// RETURN (COUNT), RFC 4731: the only ESEARCH form any caller sends.
	const returnCount = "RETURN (COUNT)"
	countOnly := strings.HasPrefix(strings.ToUpper(strings.TrimSpace(rest)), returnCount)
	if countOnly {
		rest = strings.TrimSpace(rest)[len(returnCount):]
	}

	tokens := tokenizeSearchKeys(rest)
	pred, _, err := parseSearchKeySeq(tokens, 0)
	if err != nil {
		writeLine(w, tag+" BAD "+err.Error())
		w.Flush()
		return
	}

	selected := cs.selected
	folder := s.visible(cs, s.resolveFolder(selected))

	var matches []uint32
	for i, m := range folder.Messages {
		if !pred(m) {
			continue
		}
		if isUID {
			matches = append(matches, m.UID)
		} else {
			matches = append(matches, uint32(i+1))
		}
	}

	if countOnly {
		uidTag := ""
		if isUID {
			uidTag = " UID"
		}
		writeLine(w, fmt.Sprintf(`* ESEARCH (TAG %q)%s COUNT %d`, tag, uidTag, len(matches)))
		writeLine(w, tag+" OK SEARCH completed")
		w.Flush()
		return
	}

	var b strings.Builder
	b.WriteString("* SEARCH")
	for _, v := range matches {
		fmt.Fprintf(&b, " %d", v)
	}
	writeLine(w, b.String())

	verb := "SEARCH"
	if isUID {
		verb = "UID SEARCH"
	}
	writeLine(w, tag+" OK "+verb+" completed")
	w.Flush()
}

// handleSort responds to UID SORT (isUID selects which; plain SORT is not
// exercised by any current caller but handled the same way for symmetry
// with handleSearch). Only supports the exact shape Session.ListMessages
// actually sends (messages.go's sortedUIDsNewestFirst): sort criteria
// "(REVERSE DATE)" and search criteria "ALL" -- deliberately not a full SORT
// grammar, matching handleSearch's own "deliberately not a full IMAP
// search-key grammar" convention. Writes one untagged "* SORT <n1> <n2> ..."
// response (sequence numbers or UIDs per isUID), with the currently-selected
// folder's messages ordered by Message.Date descending.
func (s *Server) handleSort(cs *connState, w *bufio.Writer, tag string, isUID bool, rest string) {
	rest = strings.TrimSpace(rest)
	const wantPrefix = "(reverse date) utf-8 all"
	if !strings.EqualFold(rest, wantPrefix) {
		writeLine(w, tag+" BAD unsupported SORT criteria (fake server only supports (REVERSE DATE) UTF-8 ALL)")
		w.Flush()
		return
	}

	selected := cs.selected
	folder := s.visible(cs, s.resolveFolder(selected))

	ordered := make([]Message, len(folder.Messages))
	copy(ordered, folder.Messages)
	sort.SliceStable(ordered, func(i, j int) bool {
		return ordered[i].Date.After(ordered[j].Date)
	})

	var b strings.Builder
	b.WriteString("* SORT")
	for _, m := range ordered {
		if isUID {
			fmt.Fprintf(&b, " %d", m.UID)
		} else {
			// Sequence number of this message within its original
			// (unsorted) position, matching handleSearch's own sequence-
			// number convention (1-based index into folder.Messages).
			for origIdx, orig := range folder.Messages {
				if orig.UID == m.UID {
					fmt.Fprintf(&b, " %d", origIdx+1)
					break
				}
			}
		}
	}
	writeLine(w, b.String())

	verb := "SORT"
	if isUID {
		verb = "UID SORT"
	}
	writeLine(w, tag+" OK "+verb+" completed")
	w.Flush()
}

// searchPredicate reports whether a Message matches one parsed IMAP
// search key (or combination thereof).
type searchPredicate func(Message) bool

// searchToken is one token from tokenizeSearchKeys: either a bare atom
// (keyword like OR/HEADER/SUBJECT, or a paren) or a quoted string value.
type searchToken struct {
	text   string
	quoted bool
}

// tokenizeSearchKeys splits a raw SEARCH command's argument string into
// atoms, parens, and quoted-string values. It only needs to understand
// double-quoted strings (go-imap/v2's imapwire.Encoder.String always quotes
// short ASCII values, which is all this harness's tests send) -- it does not
// handle IMAP literal syntax ("{n}\r\n...").
func tokenizeSearchKeys(s string) []searchToken {
	var tokens []searchToken
	n := len(s)
	i := 0
	for i < n {
		c := s[i]
		switch {
		case c == ' ' || c == '\t':
			i++
		case c == '(' || c == ')':
			tokens = append(tokens, searchToken{text: string(c)})
			i++
		case c == '"':
			j := i + 1
			for j < n {
				if s[j] == '\\' && j+1 < n {
					j += 2
					continue
				}
				if s[j] == '"' {
					break
				}
				j++
			}
			raw := s[i+1 : j]
			tokens = append(tokens, searchToken{text: unescapeQuoted(raw), quoted: true})
			i = j + 1
		default:
			j := i
			for j < n && s[j] != ' ' && s[j] != '\t' && s[j] != '(' && s[j] != ')' {
				j++
			}
			tokens = append(tokens, searchToken{text: s[i:j]})
			i = j
		}
	}
	return tokens
}

// unescapeQuoted reverses imapwire.Encoder.Quoted's backslash-escaping of
// '"' and '\\' within a quoted string's raw contents.
func unescapeQuoted(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '\\' && i+1 < len(s) {
			i++
			b.WriteByte(s[i])
			continue
		}
		b.WriteByte(c)
	}
	return b.String()
}

// parseSearchKeySeq parses a (possibly empty) sequence of search keys
// starting at pos, implicitly AND-ing them together (RFC 3501 §6.4.4: a
// space-separated list of search keys is their intersection), stopping at
// end of input or at an unconsumed ")" (used by parseParenGroup/OR to find
// the end of one grouped operand). Returns the combined predicate and the
// position just past the last consumed token.
func parseSearchKeySeq(tokens []searchToken, pos int) (searchPredicate, int, error) {
	var preds []searchPredicate
	for pos < len(tokens) && !(tokens[pos].text == ")" && !tokens[pos].quoted) {
		pred, next, err := parseSearchKey(tokens, pos)
		if err != nil {
			return nil, pos, err
		}
		preds = append(preds, pred)
		pos = next
	}
	return func(m Message) bool {
		for _, p := range preds {
			if !p(m) {
				return false
			}
		}
		return true
	}, pos, nil
}

// parseSearchKey parses exactly one search key at pos (HEADER/SUBJECT/FROM/
// TO/BODY/TEXT/ALL/OR/a parenthesized group) and returns its predicate and
// the position just past it.
func parseSearchKey(tokens []searchToken, pos int) (searchPredicate, int, error) {
	if pos >= len(tokens) {
		return nil, pos, fmt.Errorf("Server: SEARCH: unexpected end of search key")
	}
	tok := tokens[pos]
	if tok.quoted {
		return nil, pos, fmt.Errorf("Server: SEARCH: unexpected string %q, want a search key", tok.text)
	}

	switch strings.ToUpper(tok.text) {
	case "(":
		return parseParenGroup(tokens, pos)
	case "OR":
		left, next, err := parseParenGroup(tokens, pos+1)
		if err != nil {
			return nil, pos, err
		}
		right, next2, err := parseParenGroup(tokens, next)
		if err != nil {
			return nil, pos, err
		}
		return func(m Message) bool {
			return left(m) || right(m)
		}, next2, nil
	case "SEEN", "ANSWERED", "DELETED", "DRAFT", "FLAGGED":
		flag := `\` + strings.ToUpper(tok.text[:1]) + strings.ToLower(tok.text[1:])
		return func(m Message) bool { return hasFlag(m, flag) }, pos + 1, nil
	case "UNSEEN", "UNANSWERED", "UNDELETED", "UNDRAFT", "UNFLAGGED":
		flag := `\` + strings.ToUpper(tok.text[2:3]) + strings.ToLower(tok.text[3:])
		return func(m Message) bool { return !hasFlag(m, flag) }, pos + 1, nil
	case "NOT":
		inner, next, err := parseSearchKey(tokens, pos+1)
		if err != nil {
			return nil, pos, err
		}
		return func(m Message) bool { return !inner(m) }, next, nil
	case "KEYWORD", "UNKEYWORD":
		flag, next, err := searchKeyStringArg(tokens, pos)
		if err != nil {
			return nil, pos, err
		}
		want := strings.EqualFold(tok.text, "KEYWORD")
		return func(m Message) bool { return hasFlag(m, flag) == want }, next, nil
	case "SINCE", "BEFORE", "ON":
		value, next, err := searchKeyStringArg(tokens, pos)
		if err != nil {
			return nil, pos, err
		}
		day, err := time.Parse("2-Jan-2006", value)
		if err != nil {
			return nil, pos, fmt.Errorf("Server: SEARCH: %s: bad date %q", tok.text, value)
		}
		key := strings.ToUpper(tok.text)
		return func(m Message) bool {
			y, mo, d := m.Date.Date()
			got := time.Date(y, mo, d, 0, 0, 0, 0, time.UTC)
			switch key {
			case "SINCE":
				return !got.Before(day)
			case "BEFORE":
				return got.Before(day)
			default:
				return got.Equal(day)
			}
		}, next, nil
	case "LARGER", "SMALLER":
		value, next, err := searchKeyStringArg(tokens, pos)
		if err != nil {
			return nil, pos, err
		}
		n, err := strconv.ParseUint(value, 10, 32)
		if err != nil {
			return nil, pos, fmt.Errorf("Server: SEARCH: %s: bad size %q", tok.text, value)
		}
		larger := strings.EqualFold(tok.text, "LARGER")
		return func(m Message) bool {
			if larger {
				return uint64(m.size()) > n
			}
			return uint64(m.size()) < n
		}, next, nil
	case "UID":
		if pos+1 >= len(tokens) {
			return nil, pos, fmt.Errorf("Server: SEARCH: UID needs a set")
		}
		set := tokens[pos+1].text
		return func(m Message) bool { return MatchesSet(set, m.UID) }, pos + 2, nil
	case "HEADER":
		field, value, next, err := searchKeyStringArgs(tokens, pos, 2)
		if err != nil {
			return nil, pos, err
		}
		return headerSearchPredicate(field, value), next, nil
	case "SUBJECT":
		value, next, err := searchKeyStringArg(tokens, pos)
		if err != nil {
			return nil, pos, err
		}
		return headerSearchPredicate("subject", value), next, nil
	case "FROM":
		value, next, err := searchKeyStringArg(tokens, pos)
		if err != nil {
			return nil, pos, err
		}
		return headerSearchPredicate("from", value), next, nil
	case "TO":
		value, next, err := searchKeyStringArg(tokens, pos)
		if err != nil {
			return nil, pos, err
		}
		return headerSearchPredicate("to", value), next, nil
	case "CC", "BCC":
		// Not modeled by Message -- never matches, rather than erroring,
		// since this harness's tests never exercise these fields.
		_, next, err := searchKeyStringArg(tokens, pos)
		if err != nil {
			return nil, pos, err
		}
		return func(Message) bool { return false }, next, nil
	case "BODY":
		value, next, err := searchKeyStringArg(tokens, pos)
		if err != nil {
			return nil, pos, err
		}
		return bodySearchPredicate(value), next, nil
	case "TEXT":
		value, next, err := searchKeyStringArg(tokens, pos)
		if err != nil {
			return nil, pos, err
		}
		return textSearchPredicate(value), next, nil
	case "ALL":
		return func(Message) bool { return true }, pos + 1, nil
	default:
		return nil, pos, fmt.Errorf("Server: SEARCH: unsupported search key %q", tok.text)
	}
}

// parseParenGroup expects tokens[pos] == "(", parses the sequence of search
// keys up to (and consuming) the matching ")", and returns the combined
// predicate.
// hasFlag reports whether m carries flag, compared without case as IMAP does.
func hasFlag(m Message, flag string) bool {
	for _, f := range m.Flags {
		if strings.EqualFold(f, flag) {
			return true
		}
	}
	return false
}

func parseParenGroup(tokens []searchToken, pos int) (searchPredicate, int, error) {
	if pos >= len(tokens) || tokens[pos].quoted || tokens[pos].text != "(" {
		return nil, pos, fmt.Errorf("Server: SEARCH: expected '(' at position %d", pos)
	}
	inner, next, err := parseSearchKeySeq(tokens, pos+1)
	if err != nil {
		return nil, pos, err
	}
	if next >= len(tokens) || tokens[next].quoted || tokens[next].text != ")" {
		return nil, pos, fmt.Errorf("Server: SEARCH: expected ')' at position %d", next)
	}
	return inner, next + 1, nil
}

// searchKeyStringArg reads a single string-valued argument (e.g. SUBJECT's
// value) following tokens[pos] (the keyword itself).
func searchKeyStringArg(tokens []searchToken, pos int) (value string, next int, err error) {
	if pos+1 >= len(tokens) {
		return "", pos, fmt.Errorf("Server: SEARCH: %q: missing value", tokens[pos].text)
	}
	return tokens[pos+1].text, pos + 2, nil
}

// searchKeyStringArgs reads n string-valued arguments following tokens[pos]
// (the keyword itself, e.g. HEADER's field then value), returning the first
// two as field/value (only HEADER uses n == 2 today).
func searchKeyStringArgs(tokens []searchToken, pos, n int) (field, value string, next int, err error) {
	if pos+n >= len(tokens) {
		return "", "", pos, fmt.Errorf("Server: SEARCH: %q: missing arguments", tokens[pos].text)
	}
	return tokens[pos+1].text, tokens[pos+2].text, pos + 1 + n, nil
}

// headerSearchPredicate matches a case-insensitive substring of value
// against the named header field on a Message. Only subject/from/to are
// modeled (Message's fields); any other field name never matches.
func headerSearchPredicate(field, value string) searchPredicate {
	field = strings.ToLower(strings.TrimSpace(field))
	needle := strings.ToLower(value)
	return func(m Message) bool {
		switch field {
		case "subject":
			return strings.Contains(strings.ToLower(m.Subject), needle)
		case "from":
			return searchAddressListContainsFold(m.From, needle)
		case "to":
			return searchAddressListContainsFold(m.To, needle)
		case "message-id":
			return strings.Contains(strings.ToLower(m.MessageID), needle)
		case "content-type":
			return strings.Contains(strings.ToLower(m.ContentType), needle)
		default:
			return false
		}
	}
}

// bodySearchPredicate matches a case-insensitive substring of value against
// a Message's Body.
func bodySearchPredicate(value string) searchPredicate {
	needle := strings.ToLower(value)
	return func(m Message) bool {
		return strings.Contains(strings.ToLower(m.Body), needle)
	}
}

// textSearchPredicate matches a case-insensitive substring of value against
// a Message's Subject, From, To, or Body (the full-message TEXT key).
func textSearchPredicate(value string) searchPredicate {
	needle := strings.ToLower(value)
	return func(m Message) bool {
		if strings.Contains(strings.ToLower(m.Subject), needle) {
			return true
		}
		if strings.Contains(strings.ToLower(m.Body), needle) {
			return true
		}
		if searchAddressListContainsFold(m.From, needle) {
			return true
		}
		if searchAddressListContainsFold(m.To, needle) {
			return true
		}
		return false
	}
}

// searchAddressListContainsFold reports whether any entry of addrs contains
// needle as a case-insensitive substring (needle is already lowercased).
func searchAddressListContainsFold(addrs []string, needle string) bool {
	for _, a := range addrs {
		if strings.Contains(strings.ToLower(a), needle) {
			return true
		}
	}
	return false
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
// rejects the name" contract case (contracts/search-folder-api.md's 409
// conflict).
func (s *Server) handleCreate(w *bufio.Writer, tag, rest string) {
	name := unquoteIMAPString(firstToken(rest))

	s.mu.Lock()
	if s.findFolderIndexLocked(name) >= 0 {
		s.mu.Unlock()
		writeLine(w, tag+" NO [ALREADYEXISTS] mailbox already exists")
		w.Flush()
		return
	}
	s.folders = append(s.folders, Folder{
		Name:        name,
		Delimiter:   "/",
		Attributes:  []string{`\HasNoChildren`},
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
// subsequent LIST (RETURN (SUBSCRIBED), tasks.md T017) reports "\Subscribed"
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

// handleAppend responds to APPEND <mailbox> [(flags)] [date] {n} / {n+}
// (specs/009 tasks.md T007). rest is everything after the verb. It reads the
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
		UID:       uid,
		Subject:   rawHeaderValue(headers, "Subject"),
		MessageID: strings.Trim(rawHeaderValue(headers, "Message-Id"), "<>"),
		Flags:     flags,
		Body:      string(raw),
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
