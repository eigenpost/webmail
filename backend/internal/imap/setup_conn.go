package imap

import (
	"bytes"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"strings"
	"sync"
	"time"
)

// setupConn is the connection go-imap talks through. It feeds the bytes
// read from the server to rec, and it holds the two deadlines Eigenpost adds
// to go-imap's own:
//
//   - During setup it caps every read and write deadline go-imap sets at
//     the handshake deadline, remembering what go-imap asked for so
//     endSetup can restore it.
//   - While armed (a command is running, see Session.awaitLocked), every
//     read and write must make progress within idle: the deadline is
//     renewed to now+idle as each starts, and a write that sent data
//     renews the read side too. go-imap only bounds reads inside a
//     response (30 s) and a literal (5 min in total); waiting for a
//     response to start has no deadline, so a silent server would hang the
//     command forever. Disarmed (between commands, and while IDLE waits),
//     go-imap's own deadlines apply.
//
// While armed it also runs the session's stall timer (Session.OnStall): one
// time.AfterFunc per command, pushed back by every read or write that moves
// data, stopped on disarm. No goroutine runs unless it fires.
type setupConn struct {
	net.Conn
	rec  *greetingRecorder
	idle time.Duration // the command deadline: commandTimeout at connect

	mu      sync.Mutex
	limit   time.Time // zero once setup has ended
	read    time.Time // last read deadline go-imap asked for
	write   time.Time // last write deadline go-imap asked for
	armed   bool      // a command is running
	expired bool      // a read or write hit the command deadline since arm
	dead    error     // the error that hit it; the connection is finished
	// ioErr is the first error a read or write of the socket returned. A
	// connection whose client stopped while ioErr is nil was ended by a
	// response the client could not decode, not by the socket failing.
	ioErr error

	stall      stallHook   // the hook of the command armed now
	stallTimer *time.Timer // runs stall.fn after stall.after without progress; nil when off
}

func (c *setupConn) Read(p []byte) (int, error) {
	if err := c.renew(); err != nil {
		return 0, err
	}
	n, err := c.Conn.Read(p)
	if n > 0 {
		c.rec.Write(p[:n])
		c.progress()
	}
	c.noteTimeout(err)
	c.noteIOErr(err)
	return n, err
}

// noteIOErr records the first error the socket returned.
func (c *setupConn) noteIOErr(err error) {
	if err == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ioErr == nil {
		c.ioErr = err
	}
}

// socketFailed reports whether a read or write of the socket has failed.
func (c *setupConn) socketFailed() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ioErr != nil
}

// noteTimeout records err if it is an armed read or write hitting the
// command deadline.
func (c *setupConn) noteTimeout(err error) {
	if err == nil || !errors.Is(err, os.ErrDeadlineExceeded) {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.armed && c.limit.IsZero() {
		c.expired = true
		c.dead = err
	}
}

// Write sends to the server. While armed, a write gets idle to make
// progress, and data going out counts as progress for the reads too: a
// server is silent by right while an APPEND literal is still uploading.
func (c *setupConn) Write(p []byte) (int, error) {
	if err := c.renewWrite(); err != nil {
		return 0, err
	}
	n, err := c.Conn.Write(p)
	c.noteTimeout(err)
	c.noteIOErr(err)
	if n > 0 {
		c.progress()
		// The server may answer the moment the command is out, and an answer go-imap cannot
		// decode makes it close the socket before the deadline is renewed here. The write itself
		// went through, so a socket already closed is left for the read loop to explain;
		// reporting it here would pass an unreadable answer off as a dropped connection.
		if rerr := c.renew(); rerr != nil && err == nil && !errors.Is(rerr, net.ErrClosed) {
			err = rerr
		}
	}
	return n, err
}

// progress pushes the stall timer back: data moved.
func (c *setupConn) progress() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.armed && c.stallTimer != nil {
		c.stallTimer.Reset(c.stall.after)
	}
}

// renewWrite restarts the write side of the command deadline when armed.
func (c *setupConn) renewWrite() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.armed {
		return nil
	}
	return c.Conn.SetWriteDeadline(c.writeDeadlineLocked())
}

// renew restarts the command deadline when armed: a read gets idle to
// make progress, however long the command has been running. Once a read
// has hit the deadline the connection is finished: later reads fail at
// once (go-imap's decoder retries a failed read, which would otherwise
// wait out the deadline again for each attempt).
func (c *setupConn) renew() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.dead != nil {
		return c.dead
	}
	if !c.armed {
		return nil
	}
	return c.Conn.SetReadDeadline(c.readDeadlineLocked())
}

// readDeadlineLocked is the read deadline in force: now+idle while armed,
// else what go-imap asked for; capped at the setup limit either way.
func (c *setupConn) readDeadlineLocked() time.Time {
	if c.armed {
		return c.clampLocked(time.Now().Add(c.idle))
	}
	return c.clampLocked(c.read)
}

// writeDeadlineLocked is readDeadlineLocked for writes.
func (c *setupConn) writeDeadlineLocked() time.Time {
	if c.armed {
		return c.clampLocked(time.Now().Add(c.idle))
	}
	return c.clampLocked(c.write)
}

// arm starts the command deadline, and the stall timer when stall is set.
// It also applies to a read already in progress (go-imap's read loop
// waiting for the next response). A nil receiver (no wrapper known for the
// connection) does nothing.
func (c *setupConn) arm(stall stallHook) error {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.armed, c.expired = true, false
	c.stopStallLocked()
	if stall.fn != nil && stall.after > 0 {
		c.stall = stall
		c.stallTimer = time.AfterFunc(stall.after, stall.fn)
	}
	return c.Conn.SetDeadline(c.readDeadlineLocked())
}

// stopStallLocked stops the stall timer, if one runs.
func (c *setupConn) stopStallLocked() {
	if c.stallTimer != nil {
		c.stallTimer.Stop()
		c.stallTimer = nil
	}
	c.stall = stallHook{}
}

// disarm ends the command deadline and restores go-imap's own, so an idle
// pooled connection or an IDLE wait has none. Safe on a nil receiver.
func (c *setupConn) disarm() error {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.armed = false
	c.stopStallLocked()
	if err := c.Conn.SetReadDeadline(c.readDeadlineLocked()); err != nil {
		return err
	}
	return c.Conn.SetWriteDeadline(c.writeDeadlineLocked())
}

// timedOut reports whether a read or write hit the command deadline since
// the last arm. Safe on a nil receiver (no deadline: false).
func (c *setupConn) timedOut() bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.expired
}

// clampLocked returns t, or the setup limit if that comes first.
func (c *setupConn) clampLocked(t time.Time) time.Time {
	if c.limit.IsZero() || (!t.IsZero() && t.Before(c.limit)) {
		return t
	}
	return c.limit
}

func (c *setupConn) SetDeadline(t time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.read, c.write = t, t
	if err := c.Conn.SetReadDeadline(c.readDeadlineLocked()); err != nil {
		return err
	}
	return c.Conn.SetWriteDeadline(c.writeDeadlineLocked())
}

func (c *setupConn) SetReadDeadline(t time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.read = t
	return c.Conn.SetReadDeadline(c.readDeadlineLocked())
}

func (c *setupConn) SetWriteDeadline(t time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.write = t
	return c.Conn.SetWriteDeadline(c.writeDeadlineLocked())
}

// startSetup caps all I/O at limit until endSetup.
func (c *setupConn) startSetup(limit time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.limit = limit
	return c.Conn.SetDeadline(limit)
}

// endSetup lifts the cap and restores the deadlines go-imap last asked
// for. It fails if the cap has already expired.
func (c *setupConn) endSetup() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !time.Now().Before(c.limit) {
		return errHandshakeTimeout
	}
	c.limit = time.Time{}
	if err := c.Conn.SetReadDeadline(c.readDeadlineLocked()); err != nil {
		return err
	}
	return c.Conn.SetWriteDeadline(c.writeDeadlineLocked())
}

// abort closes the socket, ending any blocked read or write.
func (c *setupConn) abort() {
	if err := c.Conn.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
		slog.Debug("imap: abort connection", "error", err)
	}
}

// explain names a setup failure caused by the handshake deadline: go-imap
// reports a timed-out read only as text, so this checks the clock against
// the cap instead of the error's type.
func (c *setupConn) explain(err error) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.limit.IsZero() && !time.Now().Before(c.limit) {
		return fmt.Errorf("%w: %w", errHandshakeTimeout, err)
	}
	return err
}

// greetingRecorder keeps the first line the server sends (its greeting),
// if it is an untagged response ("* ..."), and nothing after it.
type greetingRecorder struct {
	mu   sync.Mutex
	buf  []byte
	done bool
}

func (g *greetingRecorder) Write(p []byte) (int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.done {
		return len(p), nil
	}
	if i := bytes.IndexByte(p, '\n'); i >= 0 {
		g.buf = append(g.buf, p[:i]...)
		g.done = true
		if !bytes.HasPrefix(g.buf, []byte("* ")) {
			g.buf = nil
		}
		return len(p), nil
	}
	if len(g.buf)+len(p) > 1024 { // not a sane greeting; stop recording
		g.buf, g.done = nil, true
		return len(p), nil
	}
	g.buf = append(g.buf, p...)
	return len(p), nil
}

// Line returns the recorded greeting, or "" if none was seen.
func (g *greetingRecorder) Line() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.done {
		return ""
	}
	return strings.TrimRight(string(g.buf), "\r")
}
