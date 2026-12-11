package sieve

import (
	"encoding/base64"
	"fmt"
	"net"
	"strings"
	"sync"
	"testing"
)

// fakeSieveServer is a hand-rolled in-process ManageSieve (RFC 5804) server
// used by this package's unit tests (no existing library provides a
// server-side fake to reuse, unlike internal/smtp's go-smtp server
// helper). It speaks enough
// of the protocol to drive the capability greeting, AUTHENTICATE,
// LISTSCRIPTS, GETSCRIPT, PUTSCRIPT, DELETESCRIPT, and SETACTIVE, plus two
// test-injectable failure modes: a malformed/absent-ManageSieve greeting
// (the ErrUnsupported "no ManageSieve support" path) and rejecting AUTH
// outright (the ErrReauthRequired path), and a forced command hang for
// cancellation-path tests.
//
// It reuses this package's own conn type (client.go) for line/literal
// framing, since ManageSieve's wire format is symmetric between client and
// server — the fake server both reads commands and writes responses through
// the exact same readLine/writeLine/literal machinery client.go uses to
// talk to a real server.
type fakeSieveServer struct {
	t    *testing.T
	ln   net.Listener
	addr string

	mu              sync.Mutex
	rejectAuth      bool
	noManageSieve   bool
	rawGreeting     string
	silent          bool
	floodCmds       map[string]string
	hangCmds        map[string]bool
	scripts         map[string]string
	active          string
	rejectPut       map[string]string
	rejectDelete    map[string]string
	rejectSetActive map[string]string
	conns           map[net.Conn]struct{}
	// accepted counts every connection the server has taken.
	accepted int
	// plain is the last SASL PLAIN response, decoded.
	plain []byte

	closed    chan struct{}
	closeOnce sync.Once
	wg        sync.WaitGroup
}

// fakeSieveOption configures a fakeSieveServer at construction time.
type fakeSieveOption func(*fakeSieveServer)

// withSieveAuthReject makes every AUTHENTICATE attempt fail, simulating
// invalid/expired credentials (the ErrReauthRequired path).
func withSieveAuthReject() fakeSieveOption {
	return func(s *fakeSieveServer) { s.rejectAuth = true }
}

// withNoManageSieveGreeting makes the server send a malformed (non-OK-
// terminated) greeting and close the connection, simulating "the server
// reachable at this address has no ManageSieve support at all" (the
// ErrUnsupported path).
func withNoManageSieveGreeting() fakeSieveOption {
	return func(s *fakeSieveServer) { s.noManageSieve = true }
}

// withSieveRawGreeting makes the server write raw (verbatim, no CRLF added)
// before its normal capability greeting, so a test can inject an oversized
// line or literal exactly as a hostile server would send it.
func withSieveRawGreeting(raw string) fakeSieveOption {
	return func(s *fakeSieveServer) { s.rawGreeting = raw }
}

// withSieveSilent makes the server accept the TCP connection and then send
// nothing at all until Close(), simulating a server that never greets.
func withSieveSilent() fakeSieveOption {
	return func(s *fakeSieveServer) { s.silent = true }
}

// withSieveFloodCommand makes the server answer the named command with the
// data line `line` repeated endlessly and no status line, until the client
// hangs up or the server is Close()'d, simulating a hostile server trying
// to exhaust the client's memory with an unbounded response.
func withSieveFloodCommand(cmd, line string) fakeSieveOption {
	cmd = strings.ToUpper(strings.TrimSpace(cmd))
	return func(s *fakeSieveServer) { s.floodCmds[cmd] = line }
}

// withSieveHangCommand configures the server to never respond to the named
// command (case-insensitive; e.g. "AUTHENTICATE", "LISTSCRIPTS"). The
// session blocks handling that command until the server is Close()'d,
// simulating a stuck server for cancellation tests.
func withSieveHangCommand(cmd string) fakeSieveOption {
	cmd = strings.ToUpper(strings.TrimSpace(cmd))
	return func(s *fakeSieveServer) { s.hangCmds[cmd] = true }
}

// withSieveScripts seeds the server's initial script set and active script
// name (empty means none active).
func withSieveScripts(scripts map[string]string, active string) fakeSieveOption {
	return func(s *fakeSieveServer) {
		for name, content := range scripts {
			s.scripts[name] = content
		}
		s.active = active
	}
}

// withPutRejection makes PUTSCRIPT for name fail with a NO response
// carrying reason, simulating a syntax error/quota/name-conflict rejection.
func withPutRejection(name, reason string) fakeSieveOption {
	return func(s *fakeSieveServer) { s.rejectPut[name] = reason }
}

// withDeleteRejection makes DELETESCRIPT for name fail with a NO response
// carrying reason.
func withDeleteRejection(name, reason string) fakeSieveOption {
	return func(s *fakeSieveServer) { s.rejectDelete[name] = reason }
}

// withSetActiveRejection makes SETACTIVE for name fail with a NO response
// carrying reason.
func withSetActiveRejection(name, reason string) fakeSieveOption {
	return func(s *fakeSieveServer) { s.rejectSetActive[name] = reason }
}

// newFakeSieveServer starts listening on 127.0.0.1:0 and begins accepting
// connections in the background. The caller must defer s.Close().
func newFakeSieveServer(t *testing.T, opts ...fakeSieveOption) *fakeSieveServer {
	t.Helper()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("fakeSieveServer: listen: %v", err)
	}

	s := &fakeSieveServer{
		t:               t,
		ln:              ln,
		addr:            ln.Addr().String(),
		hangCmds:        make(map[string]bool),
		floodCmds:       make(map[string]string),
		scripts:         make(map[string]string),
		rejectPut:       make(map[string]string),
		rejectDelete:    make(map[string]string),
		rejectSetActive: make(map[string]string),
		conns:           make(map[net.Conn]struct{}),
		closed:          make(chan struct{}),
	}
	for _, opt := range opts {
		opt(s)
	}

	s.wg.Add(1)
	go s.acceptLoop()

	return s
}

// Addr returns the "host:port" the caller should dial.
func (s *fakeSieveServer) Addr() string {
	return s.addr
}

// Close stops accepting new connections, unblocks any hung command
// goroutines and any still-open connections, and waits for all server-side
// goroutines to exit.
func (s *fakeSieveServer) Close() {
	s.closeOnce.Do(func() {
		close(s.closed)
		_ = s.ln.Close()

		s.mu.Lock()
		for nc := range s.conns {
			_ = nc.Close()
		}
		s.mu.Unlock()
	})
	s.wg.Wait()
}

// connections reports how many connections the server has taken in all, and how many are open.
func (s *fakeSieveServer) connections() (accepted, open int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.accepted, len(s.conns)
}

// hangUp ends every open connection from the server's side, as a server restarting or
// timing out idle clients does; bye says BYE first, as a polite server does.
func (s *fakeSieveServer) hangUp(bye bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for nc := range s.conns {
		if bye {
			if _, err := nc.Write([]byte("BYE \"idle\"\r\n")); err != nil {
				s.t.Logf("fakeSieveServer: write BYE: %v", err)
			}
		}
		if err := nc.Close(); err != nil {
			s.t.Logf("fakeSieveServer: hang up: %v", err)
		}
	}
}

func (s *fakeSieveServer) acceptLoop() {
	defer s.wg.Done()
	for {
		nc, err := s.ln.Accept()
		if err != nil {
			return
		}

		s.mu.Lock()
		s.conns[nc] = struct{}{}
		s.accepted++
		s.mu.Unlock()

		s.wg.Add(1)
		go s.handleConn(nc)
	}
}

func (s *fakeSieveServer) waitIfHang(cmd string) {
	s.mu.Lock()
	hang := s.hangCmds[cmd]
	s.mu.Unlock()
	if !hang {
		return
	}
	<-s.closed
}

// floodIfConfigured writes the configured flood line for cmd until a write
// fails or the server closes, and reports whether cmd was a flood command.
func (s *fakeSieveServer) floodIfConfigured(c *conn, cmd string) bool {
	s.mu.Lock()
	line, ok := s.floodCmds[cmd]
	s.mu.Unlock()
	if !ok {
		return false
	}
	for {
		select {
		case <-s.closed:
			return true
		default:
		}
		if _, err := c.w.WriteString(line + "\r\n"); err != nil {
			return true
		}
		if c.w.Buffered() > 32<<10 {
			if err := c.w.Flush(); err != nil {
				return true
			}
		}
	}
}

func (s *fakeSieveServer) handleConn(nc net.Conn) {
	defer s.wg.Done()
	defer func() {
		s.mu.Lock()
		delete(s.conns, nc)
		s.mu.Unlock()
		_ = nc.Close()
	}()

	c := newConn(nc)

	s.mu.Lock()
	noMS := s.noManageSieve
	raw := s.rawGreeting
	silent := s.silent
	s.mu.Unlock()

	if silent {
		<-s.closed
		return
	}

	if raw != "" {
		if _, err := c.w.WriteString(raw); err != nil {
			return
		}
		if err := c.w.Flush(); err != nil {
			return
		}
	}

	if noMS {
		// A reachable server that doesn't speak ManageSieve: send a line
		// that never resolves to a terminating OK/NO/BYE status, then hang
		// up, so the client's greeting read fails rather than blocking.
		_ = c.writeLine(`"NOT" "A-MANAGESIEVE-SERVER"`)
		return
	}

	if err := c.writeLine(`"IMPLEMENTATION" "fakeSieveServer"`); err != nil {
		return
	}
	if err := c.writeLine(`"SASL" "PLAIN"`); err != nil {
		return
	}
	if err := c.writeLine(`"SIEVE" "fileinto reject envelope"`); err != nil {
		return
	}
	if err := c.writeLine("OK"); err != nil {
		return
	}

	authed := false
	for {
		line, err := c.readLine()
		if err != nil {
			return
		}
		// Only trim leading whitespace here: a command's own leading
		// spaces are never meaningful, but for a command carrying a
		// literal argument (PUTSCRIPT's content), the literal's own
		// trailing bytes are appended verbatim to line by readLine and
		// MUST be preserved exactly (e.g. a script's own trailing "\n"),
		// so trailing whitespace is deliberately not touched.
		line = strings.TrimLeft(line, " \t")
		if strings.TrimSpace(line) == "" {
			continue
		}

		kw, rest, _ := strings.Cut(line, " ")
		kw = strings.ToUpper(kw)

		s.waitIfHang(kw)
		if s.floodIfConfigured(c, kw) {
			return
		}
		select {
		case <-s.closed:
			return
		default:
		}

		switch kw {
		case "LOGOUT":
			_ = c.writeLine("OK")
			return
		case "AUTHENTICATE":
			if s.handleAuthenticate(c, parseSieveArgs(rest)) {
				authed = true
			}
		case "LISTSCRIPTS":
			if s.requireAuth(c, authed) {
				s.handleListScripts(c)
			}
		case "GETSCRIPT":
			if s.requireAuth(c, authed) {
				s.handleGetScript(c, parseSieveArgs(rest))
			}
		case "PUTSCRIPT":
			if s.requireAuth(c, authed) {
				s.handlePutScript(c, parseSieveArgs(rest))
			}
		case "DELETESCRIPT":
			if s.requireAuth(c, authed) {
				s.handleDeleteScript(c, parseSieveArgs(rest))
			}
		case "SETACTIVE":
			if s.requireAuth(c, authed) {
				s.handleSetActive(c, parseSieveArgs(rest))
			}
		default:
			_ = c.writeLine(`NO "unknown command"`)
		}
	}
}

func (s *fakeSieveServer) requireAuth(c *conn, authed bool) bool {
	if !authed {
		_ = c.writeLine(`NO "authentication required"`)
		return false
	}
	return true
}

func (s *fakeSieveServer) handleAuthenticate(c *conn, args []string) bool {
	if len(args) == 0 {
		_ = c.writeLine(`NO "missing mechanism"`)
		return false
	}
	if !strings.EqualFold(args[0], "PLAIN") && !strings.EqualFold(args[0], "XOAUTH2") {
		_ = c.writeLine(`NO "unsupported mechanism"`)
		return false
	}

	s.mu.Lock()
	reject := s.rejectAuth
	s.mu.Unlock()
	if reject {
		_ = c.writeLine(`NO "authentication failed"`)
		return false
	}

	if len(args) < 2 {
		_ = c.writeLine(`NO "missing initial response"`)
		return false
	}
	plain, err := base64.StdEncoding.DecodeString(unquote(args[1]))
	if err != nil {
		_ = c.writeLine(`NO "malformed initial response"`)
		return false
	}
	s.mu.Lock()
	s.plain = plain
	s.mu.Unlock()

	_ = c.writeLine("OK")
	return true
}

func (s *fakeSieveServer) handleListScripts(c *conn) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for name := range s.scripts {
		line := quoteString(name)
		if name == s.active {
			line += " ACTIVE"
		}
		_ = c.writeLine(line)
	}
	_ = c.writeLine("OK")
}

func (s *fakeSieveServer) handleGetScript(c *conn, args []string) {
	if len(args) == 0 {
		_ = c.writeLine(`NO "missing script name"`)
		return
	}
	name := args[0]

	s.mu.Lock()
	content, ok := s.scripts[name]
	s.mu.Unlock()
	if !ok {
		_ = c.writeLine(`NO "no such script"`)
		return
	}

	_ = c.writeLine(fmt.Sprintf("{%d+}", len(content)))
	_ = c.writeLine(content)
	_ = c.writeLine("OK")
}

func (s *fakeSieveServer) handlePutScript(c *conn, args []string) {
	if len(args) < 2 {
		_ = c.writeLine(`NO "missing arguments"`)
		return
	}
	name, content := args[0], args[1]

	s.mu.Lock()
	reason, rejected := s.rejectPut[name]
	s.mu.Unlock()
	if rejected {
		_ = c.writeLine("NO " + quoteString(reason))
		return
	}

	s.mu.Lock()
	s.scripts[name] = content
	s.mu.Unlock()
	_ = c.writeLine("OK")
}

func (s *fakeSieveServer) handleDeleteScript(c *conn, args []string) {
	if len(args) == 0 {
		_ = c.writeLine(`NO "missing script name"`)
		return
	}
	name := args[0]

	s.mu.Lock()
	reason, rejected := s.rejectDelete[name]
	if rejected {
		s.mu.Unlock()
		_ = c.writeLine("NO " + quoteString(reason))
		return
	}
	if name == s.active {
		s.mu.Unlock()
		_ = c.writeLine(`NO "cannot delete the active script"`)
		return
	}
	delete(s.scripts, name)
	s.mu.Unlock()
	_ = c.writeLine("OK")
}

func (s *fakeSieveServer) handleSetActive(c *conn, args []string) {
	name := ""
	if len(args) > 0 {
		name = args[0]
	}

	s.mu.Lock()
	reason, rejected := s.rejectSetActive[name]
	if rejected {
		s.mu.Unlock()
		_ = c.writeLine("NO " + quoteString(reason))
		return
	}
	if name != "" {
		if _, ok := s.scripts[name]; !ok {
			s.mu.Unlock()
			_ = c.writeLine(`NO "no such script"`)
			return
		}
	}
	s.active = name
	s.mu.Unlock()
	_ = c.writeLine("OK")
}

// parseSieveArgs splits a ManageSieve command's argument tail into tokens:
// quoted strings (with backslash-escaping), or, once a literal has been
// resolved in place by conn.readLine (client.go), a final raw unquoted
// token running to the end of the string (e.g. PUTSCRIPT's content
// argument).
func parseSieveArgs(rest string) []string {
	var args []string
	i := 0
	for i < len(rest) {
		for i < len(rest) && rest[i] == ' ' {
			i++
		}
		if i >= len(rest) {
			break
		}
		if rest[i] == '"' {
			var sb strings.Builder
			j := i + 1
			for j < len(rest) {
				if rest[j] == '\\' && j+1 < len(rest) {
					sb.WriteByte(rest[j+1])
					j += 2
					continue
				}
				if rest[j] == '"' {
					j++
					break
				}
				sb.WriteByte(rest[j])
				j++
			}
			args = append(args, sb.String())
			i = j
		} else {
			args = append(args, rest[i:])
			break
		}
	}
	return args
}
