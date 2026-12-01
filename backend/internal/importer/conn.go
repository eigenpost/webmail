package importer

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/emersion/go-sasl"
)

const (
	// dialTimeout bounds reaching a server and its TLS handshake.
	dialTimeout = 30 * time.Second
	// idleTimeout is how long any one read or write may wait. The client reads
	// all the time, between commands too, so it is far above any pause this
	// package makes between commands on one connection.
	idleTimeout = 10 * time.Minute
	// logoutTimeout bounds saying goodbye; the connection closes either way.
	logoutTimeout = 5 * time.Second
)

// idleConn gives every read and write idleTimeout to make progress, so a
// server that goes silent ends the connection instead of holding it forever.
type idleConn struct {
	net.Conn
}

func (c idleConn) Read(p []byte) (int, error) {
	if err := c.SetReadDeadline(time.Now().Add(idleTimeout)); err != nil {
		return 0, err
	}
	return c.Conn.Read(p)
}

func (c idleConn) Write(p []byte) (int, error) {
	if err := c.SetWriteDeadline(time.Now().Add(idleTimeout)); err != nil {
		return 0, err
	}
	return c.Conn.Write(p)
}

// session is one IMAP connection, signed in once connect returns it.
type session struct {
	client *imapclient.Client
	conn   net.Conn
	// stop cancels closing the connection when the import's context ends.
	stop   func() bool
	logger *slog.Logger
	// greeting is the server's first line, as it came.
	greeting *greetingConn
}

// greetingConn keeps the first line the server sends, which often names it.
type greetingConn struct {
	net.Conn

	mu   sync.Mutex
	line []byte
	done bool
}

// maxGreeting is the most of the greeting kept; a server's name is near its start.
const maxGreeting = 1024

func (c *greetingConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.done {
		got := p[:n]
		if i := bytes.IndexByte(got, '\n'); i >= 0 {
			got, c.done = got[:i], true
		}
		c.line = append(c.line, got[:min(len(got), maxGreeting-len(c.line))]...)
		if len(c.line) >= maxGreeting {
			c.done = true
		}
	}
	return n, err
}

// text is the greeting as read so far.
func (c *greetingConn) text() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return strings.TrimRight(string(c.line), "\r")
}

// connect reaches ep and signs in with cred. When ctx ends, the connection is
// closed, which ends any command waiting on it. A refused sign-in is
// errRefused; anything else means the server couldn't be used.
func connect(ctx context.Context, dial DialFunc, ep Endpoint, cred credential, logger *slog.Logger) (*session, error) {
	s, err := open(ctx, dial, ep, logger)
	if err != nil {
		return nil, err
	}
	if err := s.login(cred); err != nil {
		return nil, errors.Join(err, s.close())
	}
	return s, nil
}

// open reaches ep and reads its greeting, signing in to nothing.
func open(ctx context.Context, dial DialFunc, ep Endpoint, logger *slog.Logger) (*session, error) {
	if dial == nil {
		dial = (&net.Dialer{}).DialContext
	}
	dialCtx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()
	raw, err := dial(dialCtx, "tcp", net.JoinHostPort(ep.Host, strconv.Itoa(ep.Port)))
	if err != nil {
		return nil, err
	}
	if ep.TLS == "tls" {
		tc := tls.Client(raw, &tls.Config{ServerName: ep.Host, NextProtos: []string{"imap"}})
		if err := tc.HandshakeContext(dialCtx); err != nil {
			return nil, errors.Join(err, closeConn(raw))
		}
		raw = tc
	}
	greeting := &greetingConn{Conn: idleConn{Conn: raw}}
	stop := context.AfterFunc(ctx, func() {
		if err := raw.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
			logger.Debug("import: closing a connection on stop", "error", err)
		}
	})
	var client *imapclient.Client
	if ep.TLS == "starttls" {
		client, err = imapclient.NewStartTLS(greeting, &imapclient.Options{TLSConfig: &tls.Config{ServerName: ep.Host}})
		if err != nil {
			stop()
			return nil, errors.Join(err, closeConn(raw))
		}
	} else {
		client = imapclient.New(greeting, nil)
	}
	s := &session{client: client, conn: raw, stop: stop, logger: logger, greeting: greeting}
	if err := client.WaitGreeting(); err != nil {
		return nil, errors.Join(err, s.close())
	}
	return s, nil
}

// errRefused is a server refusing the sign-in.
var errRefused = errors.New("import: sign-in refused")

// login signs in: as SASL PLAIN when there is an authorization identity or
// the server refuses LOGIN, else with LOGIN, which every server takes.
func (s *session) login(cred credential) error {
	var err error
	if cred.authzid != "" || s.client.Caps().Has(imap.CapLoginDisabled) {
		err = s.client.Authenticate(sasl.NewPlainClient(cred.authzid, cred.username, cred.password))
	} else {
		err = s.client.Login(cred.username, cred.password).Wait()
	}
	var refusal *imap.Error
	if errors.As(err, &refusal) {
		// The server's words may repeat the login name, never the password; still, only the code goes on.
		return fmt.Errorf("%w (%s)", errRefused, refusal.Code)
	}
	return err
}

// close says goodbye and closes the connection.
func (s *session) close() error {
	s.stop()
	if err := s.conn.SetDeadline(time.Now().Add(logoutTimeout)); err != nil && !errors.Is(err, net.ErrClosed) {
		s.logger.Debug("import: deadline for logout", "error", err)
	}
	if err := s.client.Logout().Wait(); err != nil {
		// A server gone or a connection closed on stop has nothing more to say.
		s.logger.Debug("import: logout", "error", err)
	}
	return closeConn(s.client)
}

func closeConn(c interface{ Close() error }) error {
	if err := c.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
		return fmt.Errorf("import: close: %w", err)
	}
	return nil
}
