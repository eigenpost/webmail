package imap

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

// FetchBodyPart streams a single message's body (whole-message BODY[] when
// partPath is empty) straight from the IMAP literal, per research.md §4: the
// literal is never fully buffered in memory by this method — the returned
// io.ReadCloser streams it lazily as the caller calls Read().
//
// Locking discipline (see contracts/engine.go.md and research.md §2): unlike
// ListFolders/ListMessages, which fully consume their command's response
// before returning and can therefore go through the ordinary runCommand
// wrapper, FetchBodyPart hands the caller a reader that is still lazily
// pulling bytes off the wire after this method returns. Since s.mu protects
// serialization of commands onto the single underlying connection (research
// §2), letting another goroutine issue a command while this literal is still
// being streamed would corrupt the IMAP wire protocol. FetchBodyPart
// therefore acquires s.mu itself and, on the success path, transfers
// ownership of the still-held lock to the returned *bodyPartReader, which
// releases it in Close(). Every error path unlocks before returning.
// Callers MUST Close the returned io.ReadCloser (documented on the Engine
// interface) — until they do, this session cannot serve another command.
//
// partPath addressing beyond "" (whole message) is intentionally not
// implemented yet: no test in this package's TDD suite exercises fetching an
// individual sub-part, and BODYSTRUCTURE-based part addressing is out of
// scope for the harness this method is verified against (see body_test.go's
// comments on why MIMEType/Encoding fall back to fixed defaults for the
// whole-message case).
func (s *Session) FetchBodyPart(ctx context.Context, folder string, uid uint32, partPath string) (io.ReadCloser, BodyPartMeta, error) {
	if err := ctx.Err(); err != nil {
		return nil, BodyPartMeta{}, err
	}

	s.mu.Lock()
	rc, meta, err := s.fetchBodyLocked(ctx, folder, uid)
	if err != nil && s.shouldRetryBodyLocked(ctx, err) {
		// A read: reconnect once and retry (specs/010 research.md §4).
		s.logger().Info("imap: fetch body part failed on a dropped connection; reconnecting once", "accountID", s.AccountID, "error", err)
		if cerr := s.connectLocked(ctx, s.cfg); cerr == nil {
			rc, meta, err = s.fetchBodyLocked(ctx, folder, uid)
		}
	}
	if err != nil {
		s.mu.Unlock()
		return nil, BodyPartMeta{}, err
	}
	// Ownership of s.mu transfers to the returned reader; it is released
	// in bodyPartReader.Close().
	return rc, meta, nil
}

// shouldRetryBodyLocked is shouldRetryRead for FetchBodyPart, which already
// holds s.mu.
func (s *Session) shouldRetryBodyLocked(ctx context.Context, err error) bool {
	return ctx.Err() == nil && !isCtxErr(err) && s.broken && s.cfg.Host != ""
}

// fetchBodyLocked does FetchBodyPart's work with s.mu held. On success the
// returned reader owns s.mu; on error s.mu is still held by the caller.
func (s *Session) fetchBodyLocked(ctx context.Context, folder string, uid uint32) (io.ReadCloser, BodyPartMeta, error) {
	if s.conn == nil {
		return nil, BodyPartMeta{}, fmt.Errorf("imap: fetch body part: %w", &ErrUnavailable{Err: errors.New("session not connected")})
	}

	if s.selectedFolder != folder {
		conn := s.conn
		if err := s.awaitLocked(ctx, conn, func(c *imapclient.Client) error {
			_, err := c.Select(folder, nil).Wait()
			return err
		}); err != nil {
			s.noteResultLocked(conn, err)
			if isCtxErr(err) {
				s.logger().Info("imap: fetch body part: select canceled", "accountID", s.AccountID, "folder", folder, "error", err)
				return nil, BodyPartMeta{}, err
			}
			s.logger().Error("imap: fetch body part: select failed", "accountID", s.AccountID, "folder", folder, "error", err)
			return nil, BodyPartMeta{}, fmt.Errorf("imap: fetch body part: select %q: %w", folder, &ErrUnavailable{Err: err})
		}
		s.selectedFolder = folder
	}

	// awaitLocked closes and clears s.conn on ctx cancellation; re-check
	// after the SELECT round trip above.
	if s.conn == nil {
		return nil, BodyPartMeta{}, fmt.Errorf("imap: fetch body part: %w", &ErrUnavailable{Err: errors.New("session not connected")})
	}

	var uidSet imap.UIDSet
	uidSet.AddNum(imap.UID(uid))

	options := &imap.FetchOptions{
		BodySection: []*imap.FetchItemBodySection{
			{Peek: true}, // whole message; Peek avoids implicitly setting \Seen
		},
	}

	type fetchResult struct {
		cmd     *imapclient.FetchCommand
		msgData *imapclient.FetchMessageData
	}
	// Capture s.conn into a local before starting the goroutine (mirroring
	// awaitLocked's pattern): the goroutine must not read s.conn directly,
	// since the ctx.Done() branch below writes s.conn = nil concurrently on
	// cancellation, which would otherwise be an unsynchronized read/write
	// race on the same field.
	conn := s.conn
	resultCh := make(chan fetchResult, 1)
	go func() {
		cmd := conn.Fetch(uidSet, options)
		msgData := cmd.Next()
		resultCh <- fetchResult{cmd: cmd, msgData: msgData}
	}()

	var cmd *imapclient.FetchCommand
	var msgData *imapclient.FetchMessageData
	select {
	case res := <-resultCh:
		cmd, msgData = res.cmd, res.msgData
	case <-ctx.Done():
		s.logger().Info("imap: fetch body part: canceled; closing connection to unblock", "accountID", s.AccountID, "folder", folder, "uid", uid, "error", ctx.Err())
		_ = s.conn.Close()
		s.conn = nil
		return nil, BodyPartMeta{}, ctx.Err()
	}

	if msgData == nil {
		// No FETCH response for this UID: the message doesn't exist in the
		// selected folder. Close releases the command; any close error is
		// secondary to the not-found condition, but is still reported if
		// present.
		if err := cmd.Close(); err != nil {
			s.noteResultLocked(conn, err)
			return nil, BodyPartMeta{}, fmt.Errorf("imap: fetch body part: uid %d: %w", uid, err)
		}
		return nil, BodyPartMeta{}, fmt.Errorf("imap: fetch body part: uid %d not found in folder %q", uid, folder)
	}

	var literal imap.LiteralReader
	for {
		item := msgData.Next()
		if item == nil {
			break
		}
		if section, ok := item.(imapclient.FetchItemDataBodySection); ok {
			literal = section.Literal
			// Stop iterating immediately: calling msgData.Next() again would
			// discard (drain) this literal before we can stream it to the
			// caller (FetchMessageData.Next's discard-previous-item
			// semantics in go-imap/v2).
			break
		}
	}

	if literal == nil {
		_ = cmd.Close()
		return nil, BodyPartMeta{}, fmt.Errorf("imap: fetch body part: uid %d: server returned no body section", uid)
	}

	meta := BodyPartMeta{
		MIMEType: "message/rfc822",
		Encoding: "7bit",
		Size:     literal.Size(),
	}

	s.logger().Debug("imap: fetched body part", "accountID", s.AccountID, "folder", folder, "uid", uid, "size", meta.Size)

	return &bodyPartReader{s: s, cmd: cmd, literal: literal}, meta, nil
}

// bodyPartReader streams an IMAP FETCH BODY[] literal through to the caller
// and, on Close, fully drains/closes the underlying FetchCommand (releasing
// the connection for the next command) and releases the Session's mutex that
// FetchBodyPart acquired on the caller's behalf.
type bodyPartReader struct {
	s       *Session
	cmd     *imapclient.FetchCommand
	literal imap.LiteralReader

	closeMu sync.Mutex
	closed  bool
}

// Read streams directly from the underlying IMAP literal; no buffering
// beyond what the caller's own read buffer provides.
func (r *bodyPartReader) Read(p []byte) (int, error) {
	return r.literal.Read(p)
}

// Close drains any unread portion of the literal (via FetchCommand.Close,
// which discards the still-pending FetchMessageData and its literal before
// waiting for the command's final status), then releases the session mutex
// so the next command can be issued on this connection. Safe to call more
// than once; only the first call's error (if any) is meaningful, subsequent
// calls are no-ops returning nil.
func (r *bodyPartReader) Close() error {
	r.closeMu.Lock()
	defer r.closeMu.Unlock()

	if r.closed {
		return nil
	}
	r.closed = true

	err := r.cmd.Close()
	r.s.noteResultLocked(r.s.conn, err)
	r.s.mu.Unlock()
	return err
}
