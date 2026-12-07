package imaptest

import (
	"bufio"
	"net"
	"strings"
	"time"
)

// connState is one client connection's own state: its selected folder and
// whether it is currently idling (RFC 2177).
type connState struct {
	conn     net.Conn
	w        *bufio.Writer
	selected string
	// view is the set of UIDs this connection can see in its selected
	// folder, frozen at SELECT (WithSnapshotViews); nil means everything.
	view map[uint32]bool
	// idling is guarded by Server.mu, and so are writes to w while it is
	// true (PushUnilateral writes from another goroutine).
	idling bool
}

func (s *Server) register(cs *connState) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conns == nil {
		s.conns = make(map[*connState]bool)
	}
	s.conns[cs] = true
	if len(s.conns) > s.maxOpen {
		s.maxOpen = len(s.conns)
	}
}

func (s *Server) unregister(cs *connState) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.conns, cs)
}

func (s *Server) refusing() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.refuse
}

// OpenConnections returns the number of client connections open right now.
func (s *Server) OpenConnections() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.conns)
}

// MaxOpenConnections returns the highest number of connections that were
// open at the same time.
func (s *Server) MaxOpenConnections() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.maxOpen
}

// DropConnections closes every client socket, as a server restart or a
// network failure would.
func (s *Server) DropConnections() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for cs := range s.conns {
		s.closeQuietly(cs.conn, "dropped connection")
	}
}

// SetRefuseConnections makes new connections close right after accept
// (before the greeting), as a throttling provider would, until set back.
func (s *Server) SetRefuseConnections(refuse bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refuse = refuse
}

// SetPaused freezes the server, as `docker pause` would, until set back:
// new connections are accepted but get no greeting, and established ones
// get no answer (nor IDLE notifications); nothing is closed. Commands
// received meanwhile are answered once the server resumes.
func (s *Server) SetPaused(paused bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case paused && s.resume == nil:
		s.resume = make(chan struct{})
	case !paused && s.resume != nil:
		close(s.resume)
		s.resume = nil
	}
}

// waitResumed blocks while the server is paused. It returns false if the
// server was closed meanwhile.
func (s *Server) waitResumed() bool {
	s.mu.Lock()
	resume := s.resume
	s.mu.Unlock()
	if resume == nil {
		return true
	}
	select {
	case <-resume:
		return true
	case <-s.closed:
		return false
	}
}

// SetPassword makes LOGIN accept only password from now on, as a server
// whose account password was changed would; "" accepts any password.
// Sessions already logged in stay open.
func (s *Server) SetPassword(password string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.password = password
}

// SetToken makes AUTHENTICATE XOAUTH2 accept only token from now on; ""
// refuses every token. Sessions already signed in stay open.
func (s *Server) SetToken(token string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.token = token
}

// Logins returns how many LOGIN and AUTHENTICATE commands were received.
func (s *Server) Logins() int {
	n := 0
	for _, c := range s.Commands() {
		if c == "LOGIN" || c == "AUTHENTICATE" {
			n++
		}
	}
	return n
}

// CountCommand returns how many times verb (e.g. "SELECT", "UID FETCH") was
// received.
func (s *Server) CountCommand(verb string) int {
	n := 0
	for _, c := range s.Commands() {
		if c == verb {
			n++
		}
	}
	return n
}

// handleIdle answers IDLE (RFC 2177): a continuation, then untagged data
// pushed by PushUnilateral until the client sends DONE. It returns false
// when the connection ended.
func (s *Server) handleIdle(cs *connState, r *bufio.Reader, w *bufio.Writer, tag string) bool {
	s.mu.Lock()
	writeLine(w, "+ idling")
	w.Flush()
	cs.idling = true
	s.mu.Unlock()

	line, err := r.ReadString('\n')

	s.mu.Lock()
	cs.idling = false
	s.mu.Unlock()
	if err != nil || !s.waitResumed() {
		return false
	}
	if !strings.EqualFold(strings.TrimSpace(line), "DONE") {
		writeLine(w, tag+" BAD expected DONE")
		w.Flush()
		return true
	}
	writeLine(w, tag+" OK IDLE terminated")
	w.Flush()
	return true
}

// PushUnilateral writes an untagged line (e.g. "* 5 EXISTS") to every
// connection that is idling, and returns how many received it.
func (s *Server) PushUnilateral(line string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	if s.resume != nil {
		return 0 // a paused server sends nothing
	}
	for cs := range s.conns {
		if !cs.idling {
			continue
		}
		writeLine(cs.w, line)
		cs.w.Flush()
		n++
	}
	return n
}

// IdlingConnections returns how many connections are idling right now.
func (s *Server) IdlingConnections() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for cs := range s.conns {
		if cs.idling {
			n++
		}
	}
	return n
}

// AppendFromOutside adds m to folder with no client command, as another
// mail client delivering or saving a message would. m.UID is assigned (and
// returned) when zero.
func (s *Server) AppendFromOutside(folder string, m Message) uint32 {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := s.findFolderIndexLocked(folder)
	if idx < 0 {
		s.t.Fatalf("imaptest: AppendFromOutside: no folder %q", folder)
	}
	if m.UID == 0 {
		m.UID = s.nextUIDLocked(idx)
	} else if s.uidNext == nil || s.uidNext[folder] <= m.UID {
		if s.uidNext == nil {
			s.uidNext = make(map[string]uint32)
		}
		s.uidNext[folder] = m.UID + 1
	}
	s.folders[idx].Messages = append(s.folders[idx].Messages, m)
	s.folders[idx].Exists = uint32(len(s.folders[idx].Messages))
	s.folders[idx].RealFetch = true
	s.bumpModSeqLocked(idx, len(s.folders[idx].Messages)-1)
	return m.UID
}

// RemoveFromOutside removes uid from folder with no client command, as
// another client's delete-and-expunge would. It reports whether uid existed.
func (s *Server) RemoveFromOutside(folder string, uid uint32) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := s.findFolderIndexLocked(folder)
	if idx < 0 {
		return false
	}
	msgs := s.folders[idx].Messages
	for i, m := range msgs {
		if m.UID == uid {
			s.folders[idx].Messages = append(append([]Message(nil), msgs[:i]...), msgs[i+1:]...)
			s.folders[idx].Exists = uint32(len(s.folders[idx].Messages))
			s.folders[idx].RealFetch = true
			return true
		}
	}
	return false
}

// SetFlagsFromOutside replaces uid's flags in folder with no client command.
// It reports whether uid existed.
func (s *Server) SetFlagsFromOutside(folder string, uid uint32, flags []string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := s.findFolderIndexLocked(folder)
	if idx < 0 {
		return false
	}
	for i, m := range s.folders[idx].Messages {
		if m.UID == uid {
			s.folders[idx].Messages[i].Flags = append([]string(nil), flags...)
			s.bumpModSeqLocked(idx, i)
			return true
		}
	}
	return false
}

// SetUIDValidity changes folder's UIDVALIDITY, as a server does when the
// folder is recreated; connections see it on their next SELECT. It reports
// whether folder exists.
func (s *Server) SetUIDValidity(folder string, uidValidity uint32) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := s.findFolderIndexLocked(folder)
	if idx < 0 {
		return false
	}
	s.folders[idx].UIDValidity = uidValidity
	return true
}

// SetPermanentFlags replaces the PERMANENTFLAGS list every later SELECT
// reports (default `\Seen \Answered \Flagged \Deleted \Draft \*`), e.g.
// without `\*` for a server that keeps no new keywords.
func (s *Server) SetPermanentFlags(flags []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.permanentFlags = append([]string{}, flags...)
}

// permanentFlagList is the PERMANENTFLAGS list's content for SELECT.
func (s *Server) permanentFlagList() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.permanentFlags == nil {
		return `\Seen \Answered \Flagged \Deleted \Draft \*`
	}
	return strings.Join(s.permanentFlags, " ")
}

// SetFolders replaces the folder topology.
func (s *Server) SetFolders(folders []Folder) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.folders = folders
}

// HangCommand makes the server stop answering cmd from now on (see
// WithHangCommand).
func (s *Server) HangCommand(cmd string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hangCmds[strings.ToUpper(strings.TrimSpace(cmd))] = true
}

// HasFolder reports whether a folder named name exists.
func (s *Server) HasFolder(name string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.findFolderIndexLocked(name) >= 0
}

// selectExists is the EXISTS count a SELECT reports: the real message count
// for folders whose contents are tracked (RealFetch), else the configured
// Exists.
func selectExists(f Folder) uint32 {
	if f.RealFetch {
		return uint32(len(f.Messages))
	}
	return f.Exists
}

// bumpModSeqLocked gives message i of folder idx a new, highest
// mod-sequence. Callers must hold s.mu.
func (s *Server) bumpModSeqLocked(idx, i int) {
	// HIGHESTMODSEQ is at least 1 before any change, so the first change
	// must be above it.
	s.modSeq = max(s.modSeq, 1) + 1
	s.folders[idx].Messages[i].ModSeq = s.modSeq
}

// SetCommandDelay makes the server wait d before answering every verb
// (as logged by Commands, e.g. "LIST" or "NOOP") from now on, as a slow
// but working server would; 0 removes the delay.
func (s *Server) SetCommandDelay(verb string, d time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.delays == nil {
		s.delays = make(map[string]time.Duration)
	}
	s.delays[strings.ToUpper(strings.TrimSpace(verb))] = d
}

// DropNextCommand makes the server close the connection, without
// answering, the next time it receives verb (as logged by Commands, e.g.
// "SELECT" or "UID SEARCH"). One-shot.
func (s *Server) DropNextCommand(verb string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.dropNext == nil {
		s.dropNext = make(map[string]bool)
	}
	s.dropNext[strings.ToUpper(verb)] = true
}

// WithSnapshotViews makes each connection see its selected folder as it was
// when it selected it, plus its own APPENDs: messages added by anyone else
// stay invisible until the folder is selected again. Flag changes and
// removals still show. This is how Stalwart once behaved, where a
// long-lived session missed a draft another connection had just saved.
func WithSnapshotViews() Option {
	return func(s *Server) {
		s.snapshotViews = true
	}
}

// takeSnapshot records the UIDs cs can see in folder, when snapshot views
// are on.
func (s *Server) takeSnapshot(cs *connState, folder Folder) {
	s.mu.Lock()
	on := s.snapshotViews
	s.mu.Unlock()
	if !on {
		cs.view = nil
		return
	}
	cs.view = make(map[uint32]bool, len(folder.Messages))
	for _, m := range folder.Messages {
		cs.view[m.UID] = true
	}
}

// visible filters folder's messages down to what cs can see.
func (s *Server) visible(cs *connState, folder Folder) Folder {
	if cs.view == nil {
		return folder
	}
	kept := folder.Messages[:0:0]
	for _, m := range folder.Messages {
		if cs.view[m.UID] {
			kept = append(kept, m)
		}
	}
	folder.Messages = kept
	return folder
}

// folderExists reports whether SELECT may open name: always when no folders
// were configured (the default single INBOX), else only a configured one
// without SelectFails.
func (s *Server) folderExists(name string) bool {
	name = unquoteIMAPString(name)
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.folders) == 0 {
		return true
	}
	idx := s.findFolderIndexLocked(name)
	return idx >= 0 && !s.folders[idx].SelectFails
}

// highestModSeq is the HIGHESTMODSEQ a SELECT reports, when the server
// advertises CONDSTORE.
func (s *Server) highestModSeq() (uint64, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !containsFold(s.effectiveCapabilitiesLocked(), "CONDSTORE") {
		return 0, false
	}
	return max(s.modSeq, 1), true
}

// RemoveFolderFromOutside deletes folder with no client command, as another
// client deleting or renaming it would.
func (s *Server) RemoveFolderFromOutside(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if idx := s.findFolderIndexLocked(name); idx >= 0 {
		s.folders = append(s.folders[:idx:idx], s.folders[idx+1:]...)
	}
}

// uidNextOf is the UIDNEXT a SELECT of f reports: above every UID f holds
// or has held.
func (s *Server) uidNextOf(f Folder) uint32 {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := uint32(1)
	for _, m := range f.Messages {
		next = max(next, m.UID+1)
	}
	if s.uidNext != nil {
		next = max(next, s.uidNext[f.Name])
	}
	return next
}
