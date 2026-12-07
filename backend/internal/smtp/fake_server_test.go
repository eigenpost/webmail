package smtp

import (
	"errors"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	sasl "github.com/emersion/go-sasl"
	gosmtp "github.com/emersion/go-smtp"
)

// fakeSMTPServer is a minimal in-process SMTP server used by this package's
// unit tests, built on go-smtp's own server-side Server/Backend/
// Session types rather than a hand-rolled wire protocol (unlike the IMAP
// package's fakeIMAPServer, which predates a usable server-side go-imap
// helper for this purpose) — go-smtp's server package is a real, wire-
// protocol-correct SMTP server, so a real *gosmtp.Client can dial it exactly
// like a production server.
//
// It supports two test-injectable failure modes: rejecting AUTH outright
// (the ErrReauthRequired path), and "hanging" on a configured command name
// (AUTH/MAIL/RCPT/DATA) so cancellation-path tests can assert the caller
// unwinds cleanly instead of blocking forever. It also supports scripting a
// per-recipient accept/reject outcome for RCPT TO, and captures the raw
// bytes written during DATA for message-composition assertions.
type fakeSMTPServer struct {
	t    *testing.T
	ln   net.Listener
	addr string
	srv  *gosmtp.Server

	mu              sync.Mutex
	rejectAuth      bool
	open            bool   // takes mail without AUTH (withoutAuth)
	authAttempts    int    // AUTH commands received
	xoauth2Token    string // the one token XOAUTH2 accepts (withXOAuth2Token)
	hangCmds        map[string]bool
	recipientReject map[string]string // address -> rejection reason
	lastData        []byte
	lastFrom        string   // envelope sender of the last MAIL FROM
	lastRcpts       []string // envelope recipients accepted since the last MAIL FROM
	mailCmds        int      // MAIL FROM commands received
	completedData   int      // DATA commands that ended with the terminating "."

	// dataEnded receives one value each time a DATA command finishes on the
	// server side, completed or not, so tests can wait for the outcome.
	dataEnded chan struct{}

	closed    chan struct{}
	closeOnce sync.Once
	srvDone   chan struct{}
}

// fakeServerOption configures a fakeSMTPServer at construction time.
type fakeServerOption func(*fakeSMTPServer)

// withRejectAuth makes every AUTH attempt fail, simulating invalid/expired
// credentials (the ErrReauthRequired path).
func withRejectAuth() fakeServerOption {
	return func(s *fakeSMTPServer) {
		s.rejectAuth = true
	}
}

// withoutAuth makes the server take mail from a client that never signed in,
// as a relay for its own network does.
func withoutAuth() fakeServerOption {
	return func(s *fakeSMTPServer) {
		s.open = true
	}
}

// authCount reports how many AUTH commands the server has received.
func (s *fakeSMTPServer) authCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.authAttempts
}

// withXOAuth2Token offers XOAUTH2 besides PLAIN, accepting only token.
func withXOAuth2Token(token string) fakeServerOption {
	return func(s *fakeSMTPServer) {
		s.xoauth2Token = token
	}
}

// withHangCommand configures the server to never respond to the named SMTP
// command (case-insensitive; one of "AUTH", "MAIL", "RCPT", "DATA"). The
// session simply blocks handling that command until the server is Close()'d,
// simulating a stuck server for cancellation tests.
func withHangCommand(cmd string) fakeServerOption {
	cmd = strings.ToUpper(strings.TrimSpace(cmd))
	return func(s *fakeSMTPServer) {
		s.hangCmds[cmd] = true
	}
}

// withRecipientOutcome scripts per-recipient RCPT TO responses: any address
// present in outcome is rejected with the given reason (a 550 SMTPError);
// any address not present is accepted. Passing nil/empty accepts everyone.
func withRecipientOutcome(outcome map[string]string) fakeServerOption {
	return func(s *fakeSMTPServer) {
		for addr, reason := range outcome {
			s.recipientReject[addr] = reason
		}
	}
}

// newFakeSMTPServer starts listening on 127.0.0.1:0 and begins accepting
// connections in the background. The caller must defer s.Close().
func newFakeSMTPServer(t *testing.T, opts ...fakeServerOption) *fakeSMTPServer {
	t.Helper()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("fakeSMTPServer: listen: %v", err)
	}

	s := &fakeSMTPServer{
		t:               t,
		ln:              ln,
		addr:            ln.Addr().String(),
		hangCmds:        make(map[string]bool),
		recipientReject: make(map[string]string),
		closed:          make(chan struct{}),
		srvDone:         make(chan struct{}),
		dataEnded:       make(chan struct{}, 8),
	}
	for _, opt := range opts {
		opt(s)
	}

	srv := gosmtp.NewServer(&fakeSMTPBackend{srv: s})
	srv.Domain = "localhost"
	srv.AllowInsecureAuth = true
	srv.ReadTimeout = 30 * time.Second
	srv.WriteTimeout = 30 * time.Second
	srv.MaxRecipients = 50
	srv.MaxMessageBytes = 32 * 1024 * 1024
	s.srv = srv

	go func() {
		defer close(s.srvDone)
		_ = srv.Serve(ln)
	}()

	return s
}

// Addr returns the "host:port" the caller should dial.
func (s *fakeSMTPServer) Addr() string {
	return s.addr
}

// Close stops accepting new connections, unblocks any hung command
// goroutines, and waits for the server to fully stop.
//
// It closes s.ln directly (in addition to s.srv.Close()) because
// newFakeSMTPServer hands the listener to gosmtp.Server.Serve in a
// background goroutine, which only registers the listener into the
// server's internal bookkeeping once that goroutine actually runs. Calling
// Close immediately after newFakeSMTPServer returns (as the "server
// unreachable" test case does) can otherwise race ahead of that
// registration, so srv.Close() would find no listeners to close and the
// accept loop would block on Accept() forever once it does start — closing
// s.ln ourselves unblocks it unconditionally regardless of that timing.
func (s *fakeSMTPServer) Close() {
	s.closeOnce.Do(func() {
		close(s.closed)
		_ = s.ln.Close()
		_ = s.srv.Close()
	})
	<-s.srvDone
}

// waitIfHang blocks until the server is closed if cmd was configured via
// withHangCommand; otherwise it returns immediately.
func (s *fakeSMTPServer) waitIfHang(cmd string) {
	s.mu.Lock()
	hang := s.hangCmds[cmd]
	s.mu.Unlock()
	if !hang {
		return
	}
	<-s.closed
}

// fakeSMTPBackend implements gosmtp.Backend, handing out one fakeSMTPSession
// per connection.
type fakeSMTPBackend struct {
	srv *fakeSMTPServer
}

func (b *fakeSMTPBackend) NewSession(c *gosmtp.Conn) (gosmtp.Session, error) {
	b.srv.mu.Lock()
	open := b.srv.open
	b.srv.mu.Unlock()
	return &fakeSMTPSession{srv: b.srv, authed: open}, nil
}

// fakeSMTPSession implements gosmtp.Session and gosmtp.AuthSession.
type fakeSMTPSession struct {
	srv    *fakeSMTPServer
	authed bool
}

func (sess *fakeSMTPSession) AuthMechanisms() []string {
	if sess.srv.xoauth2Token != "" {
		return []string{sasl.Plain, "XOAUTH2"}
	}
	return []string{sasl.Plain}
}

func (sess *fakeSMTPSession) Auth(mech string) (sasl.Server, error) {
	sess.srv.mu.Lock()
	sess.srv.authAttempts++
	sess.srv.mu.Unlock()
	if mech == "XOAUTH2" {
		return &fakeXOAuth2Server{sess: sess}, nil
	}
	return sasl.NewPlainServer(func(identity, username, password string) error {
		sess.srv.waitIfHang("AUTH")

		sess.srv.mu.Lock()
		reject := sess.srv.rejectAuth
		sess.srv.mu.Unlock()
		if reject {
			return errors.New("invalid credentials")
		}
		sess.authed = true
		return nil
	}), nil
}

// mailCount reports how many MAIL FROM commands the server has received.
func (s *fakeSMTPServer) mailCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.mailCmds
}

// envelope reports the sender and accepted recipients of the last
// transaction.
func (s *fakeSMTPServer) envelope() (from string, rcpts []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastFrom, append([]string(nil), s.lastRcpts...)
}

// data returns the DATA section of the last completed message.
func (s *fakeSMTPServer) data() []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]byte(nil), s.lastData...)
}

// completedMessages reports how many messages the server accepted with a
// complete DATA section (terminated by ".").
func (s *fakeSMTPServer) completedMessages() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.completedData
}

func (sess *fakeSMTPSession) Mail(from string, opts *gosmtp.MailOptions) error {
	sess.srv.mu.Lock()
	sess.srv.mailCmds++
	sess.srv.lastFrom = from
	sess.srv.lastRcpts = nil
	sess.srv.mu.Unlock()
	sess.srv.waitIfHang("MAIL")
	if !sess.authed {
		return gosmtp.ErrAuthRequired
	}
	return nil
}

func (sess *fakeSMTPSession) Rcpt(to string, opts *gosmtp.RcptOptions) error {
	sess.srv.waitIfHang("RCPT")
	if !sess.authed {
		return gosmtp.ErrAuthRequired
	}

	sess.srv.mu.Lock()
	reason, rejected := sess.srv.recipientReject[to]
	if !rejected {
		sess.srv.lastRcpts = append(sess.srv.lastRcpts, to)
	}
	sess.srv.mu.Unlock()
	if rejected {
		return &gosmtp.SMTPError{
			Code:    550,
			Message: reason,
		}
	}
	return nil
}

func (sess *fakeSMTPSession) Data(r io.Reader) error {
	sess.srv.waitIfHang("DATA")
	if !sess.authed {
		return gosmtp.ErrAuthRequired
	}

	defer func() {
		select {
		case sess.srv.dataEnded <- struct{}{}:
		default:
		}
	}()

	b, err := io.ReadAll(r)
	if err != nil {
		return err
	}

	sess.srv.mu.Lock()
	sess.srv.lastData = b
	sess.srv.completedData++
	sess.srv.mu.Unlock()

	return nil
}

func (sess *fakeSMTPSession) Reset() {}

func (sess *fakeSMTPSession) Logout() error {
	return nil
}

// fakeXOAuth2Server is the server side of XOAUTH2 as Gmail and Microsoft
// run it: a refused token gets a JSON status challenge, and the client's
// empty answer to it ends in the refusal.
type fakeXOAuth2Server struct {
	sess    *fakeSMTPSession
	refused bool
}

func (f *fakeXOAuth2Server) Next(response []byte) ([]byte, bool, error) {
	if f.refused {
		return nil, true, errors.New("invalid token")
	}
	if response == nil {
		return []byte{}, false, nil
	}
	f.sess.srv.waitIfHang("AUTH")
	token := ""
	for _, part := range strings.Split(string(response), "\x01") {
		if t, ok := strings.CutPrefix(part, "auth=Bearer "); ok {
			token = t
		}
	}
	if token == "" || token != f.sess.srv.xoauth2Token {
		f.refused = true
		return []byte(`{"status":"401","schemes":"bearer"}`), false, nil
	}
	f.sess.authed = true
	return nil, true, nil
}
