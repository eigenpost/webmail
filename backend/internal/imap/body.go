package imap

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/quotedprintable"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

// FetchBodyPart streams one message's body straight from the IMAP
// literal, never buffering it (research.md §4; specs/017 research.md R2):
//
//   - partPath "" or "-": the whole message, BODY.PEEK[], as stored
//     (message/rfc822, the literal's size);
//   - otherwise the part at partPath as the message's BODYSTRUCTURE
//     numbers it (structure.go's paths): BODY.PEEK[<path>], its transfer
//     encoding removed while streaming (base64, quoted-printable; other
//     encodings pass through). A path the structure doesn't list,
//     including a container, is ErrNotFound. Meta carries the part's type
//     (with its charset for text), its file name, and its size only when
//     the encoding is an identity one (else -1: unknown until decoded).
//
// Peek throughout: never sets \Seen. A non-zero uidValidity is checked
// like SetFlags' (ErrUIDValidityChanged).
//
// Locking discipline (see contracts/engine.go.md and research.md §2): the
// returned reader is still pulling bytes off the wire after this method
// returns, and s.mu serializes commands onto the one connection, so the
// streaming FETCH acquires s.mu and, on success, transfers the still-held
// lock to the returned *bodyPartReader, which releases it in Close. Every
// error path unlocks before returning. Callers MUST Close the returned
// io.ReadCloser -- until they do, this session cannot serve another
// command.
func (s *Session) FetchBodyPart(ctx context.Context, folder string, uid, uidValidity uint32, partPath string) (io.ReadCloser, BodyPartMeta, error) {
	if err := ctx.Err(); err != nil {
		return nil, BodyPartMeta{}, err
	}

	if partPath == "" || partPath == "-" {
		if uidValidity != 0 {
			if err := s.selectForBody(ctx, folder, uidValidity); err != nil {
				return nil, BodyPartMeta{}, err
			}
		}
		rc, err := s.streamSection(ctx, folder, uid, nil)
		if err != nil {
			return nil, BodyPartMeta{}, err
		}
		meta := BodyPartMeta{MIMEType: "message/rfc822", Encoding: "7bit", Size: rc.literal.Size()}
		s.logger().Debug("imap: fetched body part", "accountID", s.AccountID, "folder", folder, "uid", uid, "size", meta.Size)
		return rc, meta, nil
	}

	if err := s.selectForBody(ctx, folder, uidValidity); err != nil {
		return nil, BodyPartMeta{}, err
	}
	part, err := s.lookupPart(ctx, folder, uid, partPath)
	if err != nil {
		return nil, BodyPartMeta{}, err
	}
	section, err := sectionNumbers(part.path)
	if err != nil {
		return nil, BodyPartMeta{}, fmt.Errorf("imap: fetch body part: %w", err)
	}
	rc, err := s.streamSection(ctx, folder, uid, section)
	if err != nil {
		return nil, BodyPartMeta{}, err
	}

	desc := part.describe()
	encoding := strings.ToLower(strings.TrimSpace(part.part.Encoding))
	if encoding == "" {
		encoding = "7bit"
	}
	meta := BodyPartMeta{
		MIMEType: partContentType(desc.Type, desc.Charset),
		Encoding: encoding,
		Size:     -1,
		Filename: desc.Filename,
	}
	decoded, identity := transferDecoder(encoding, rc)
	if identity {
		meta.Size = rc.literal.Size()
	}
	s.logger().Debug("imap: fetched body part", "accountID", s.AccountID, "folder", folder, "uid", uid, "part", part.path, "encoding", encoding, "size", meta.Size)
	return &decodedPartReader{Reader: decoded, body: rc}, meta, nil
}

// selectForBody is selectForAction for FetchBodyPart, its errors wrapped.
func (s *Session) selectForBody(ctx context.Context, folder string, uidValidity uint32) error {
	selectErr, staleErr := s.selectForAction(ctx, folder, uidValidity)
	switch {
	case selectErr != nil:
		return fmt.Errorf("imap: fetch body part: select %q: %w", folder, selectErr)
	case staleErr != nil:
		return fmt.Errorf("imap: fetch body part: %w", staleErr)
	}
	return nil
}

// lookupPart fetches uid's BODYSTRUCTURE and returns its part at
// partPath, classified as the structure route lists it. A missing UID, or
// a path that isn't one of the listed (non-container) parts, is
// ErrNotFound.
func (s *Session) lookupPart(ctx context.Context, folder string, uid uint32, partPath string) (classifiedPart, error) {
	var set imap.UIDSet
	set.AddNum(imap.UID(uid))
	options := &imap.FetchOptions{
		UID:           true,
		BodyStructure: &imap.FetchItemBodyStructure{Extended: true},
	}
	var buffers []*imapclient.FetchMessageBuffer
	err := s.runReadCommand(ctx, func(c *imapclient.Client) error {
		bufs, err := c.Fetch(set, options).Collect()
		if err != nil {
			return err
		}
		buffers = bufs
		return nil
	})
	if err != nil {
		if isCtxErr(err) {
			return classifiedPart{}, fmt.Errorf("imap: fetch body part %q: %w", folder, err)
		}
		s.logger().Error("imap: fetch body part: BODYSTRUCTURE failed", "accountID", s.AccountID, "folder", folder, "uid", uid, "error", err)
		return classifiedPart{}, fmt.Errorf("imap: fetch body part %q: %w", folder, &ErrUnavailable{Err: err})
	}

	for _, b := range buffers {
		if uint32(b.UID) != uid {
			continue
		}
		parts, _, _ := classifyParts(b.BodyStructure)
		for _, p := range parts {
			if p.path == partPath {
				return p, nil
			}
		}
		return classifiedPart{}, fmt.Errorf("imap: fetch body part: %w", &ErrNotFound{Folder: folder, UID: uid, Part: partPath})
	}
	return classifiedPart{}, fmt.Errorf("imap: fetch body part: %w", &ErrNotFound{Folder: folder, UID: uid})
}

// sectionNumbers turns a part path from classifyParts ("2.1") into the
// section part numbers go-imap sends.
func sectionNumbers(path string) ([]int, error) {
	fields := strings.Split(path, ".")
	nums := make([]int, 0, len(fields))
	for _, f := range fields {
		n, err := strconv.Atoi(f)
		if err != nil || n < 1 {
			return nil, fmt.Errorf("invalid part path %q", path)
		}
		nums = append(nums, n)
	}
	return nums, nil
}

// partContentType is the Content-Type to serve a part with: its media
// type, with its charset for text parts. A type or charset that can't be
// written as a header value falls back to the type alone, then to
// application/octet-stream.
func partContentType(mediaType, charsetName string) string {
	if charsetName != "" && strings.HasPrefix(mediaType, "text/") {
		if ct := mime.FormatMediaType(mediaType, map[string]string{"charset": charsetName}); ct != "" {
			return ct
		}
	}
	if ct := mime.FormatMediaType(mediaType, nil); ct != "" {
		return ct
	}
	return "application/octet-stream"
}

// transferDecoder wraps r to remove the Content-Transfer-Encoding encoding
// as it streams. identity reports that the bytes pass through unchanged
// (7bit, 8bit, binary, or an encoding this package doesn't know, served
// as stored), so their length is the literal's.
func transferDecoder(encoding string, r io.Reader) (decoded io.Reader, identity bool) {
	switch encoding {
	case "base64":
		return base64.NewDecoder(base64.StdEncoding, &base64Filter{r: r}), false
	case "quoted-printable":
		return quotedprintable.NewReader(r), false
	}
	return r, true
}

// base64Filter passes on only the base64 alphabet and padding, dropping
// line breaks, spaces and other stray bytes mail software leaves in
// base64 bodies, and pads a body whose final group is short, so
// encoding/base64 decodes what other mail clients decode.
type base64Filter struct {
	r io.Reader
	// count is how many alphabet and padding bytes were passed on, for the
	// final padding.
	count int
	// pad is the padding still to emit after the source ended.
	pad int
	// err is the error the source ended with, returned once the padding
	// is out.
	err error
}

func (f *base64Filter) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	for {
		if f.err != nil {
			n := 0
			for ; n < len(p) && f.pad > 0; n++ {
				p[n] = '='
				f.pad--
			}
			if f.pad > 0 {
				return n, nil
			}
			return n, f.err
		}
		n, err := f.r.Read(p)
		kept := 0
		for _, c := range p[:n] {
			if isBase64Byte(c) {
				p[kept] = c
				kept++
			}
		}
		f.count += kept
		if err != nil {
			f.err = err
			if errors.Is(err, io.EOF) && f.count%4 >= 2 {
				f.pad = 4 - f.count%4
			}
		}
		if kept > 0 {
			// Any error, and the padding, follow on the next call.
			return kept, nil
		}
	}
}

// isBase64Byte reports whether c is in the base64 alphabet or is padding.
func isBase64Byte(c byte) bool {
	switch {
	case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9':
		return true
	}
	return c == '+' || c == '/' || c == '='
}

// decodedPartReader is a part's decoded stream; Close releases the
// session through the underlying literal reader.
type decodedPartReader struct {
	io.Reader
	body *bodyPartReader
}

func (r *decodedPartReader) Close() error {
	return r.body.Close()
}

// streamSection issues the streaming FETCH of uid's section (nil: the
// whole message) with s.mu held, reconnecting once when the connection
// had dropped (specs/010 research.md §4). On success the returned reader
// owns s.mu.
func (s *Session) streamSection(ctx context.Context, folder string, uid uint32, section []int) (*bodyPartReader, error) {
	s.mu.Lock()
	rc, err := s.fetchBodyLocked(ctx, folder, uid, section)
	if err != nil && s.shouldRetryBodyLocked(ctx, err) {
		s.logger().Info("imap: fetch body part failed on a dropped connection; reconnecting once", "accountID", s.AccountID, "error", err)
		if cerr := s.connectLocked(ctx, s.cfg); cerr == nil {
			rc, err = s.fetchBodyLocked(ctx, folder, uid, section)
		}
	}
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	// Ownership of s.mu transfers to the returned reader; it is released
	// in bodyPartReader.Close().
	return rc, nil
}

// shouldRetryBodyLocked is shouldRetryRead for FetchBodyPart, which already
// holds s.mu.
func (s *Session) shouldRetryBodyLocked(ctx context.Context, err error) bool {
	return ctx.Err() == nil && !isCtxErr(err) && s.broken && s.cfg.Host != ""
}

// fetchBodyLocked does streamSection's work with s.mu held. On success the
// returned reader owns s.mu; on error s.mu is still held by the caller.
func (s *Session) fetchBodyLocked(ctx context.Context, folder string, uid uint32, section []int) (*bodyPartReader, error) {
	if s.conn == nil {
		return nil, fmt.Errorf("imap: fetch body part: %w", &ErrUnavailable{Err: errors.New("session not connected")})
	}

	if s.selectedFolder != folder {
		conn := s.conn
		var data *imap.SelectData
		if err := s.awaitLocked(ctx, conn, func(c *imapclient.Client) error {
			d, err := c.Select(folder, nil).Wait()
			if err != nil {
				return err
			}
			data = d
			return nil
		}); err != nil {
			s.noteResultLocked(conn, err)
			if isCtxErr(err) {
				s.logger().Info("imap: fetch body part: select canceled", "accountID", s.AccountID, "folder", folder, "error", err)
				return nil, err
			}
			s.logger().Error("imap: fetch body part: select failed", "accountID", s.AccountID, "folder", folder, "error", err)
			return nil, fmt.Errorf("imap: fetch body part: select %q: %w", folder, selectFailure(folder, err))
		}
		s.selectedFolder = folder
		s.selectedUIDValidity = data.UIDValidity
	}

	// awaitLocked closes and clears s.conn on ctx cancellation; re-check
	// after the SELECT round trip above.
	if s.conn == nil {
		return nil, fmt.Errorf("imap: fetch body part: %w", &ErrUnavailable{Err: errors.New("session not connected")})
	}

	var uidSet imap.UIDSet
	uidSet.AddNum(imap.UID(uid))

	options := &imap.FetchOptions{
		BodySection: []*imap.FetchItemBodySection{
			// nil Part: the whole message. Peek avoids implicitly setting
			// \Seen.
			{Part: section, Peek: true},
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
	// The command deadline runs from the FETCH until the reader is closed:
	// each read of the literal must make progress within commandTimeout,
	// however long the whole download takes. On success the reader lifts
	// it in Close.
	wire := s.wireFor(conn)
	if err := wire.arm(s.stall); err != nil {
		s.noteResultLocked(conn, err)
		return nil, fmt.Errorf("imap: fetch body part: %w", &ErrUnavailable{Err: err})
	}
	streaming := false
	defer func() {
		if !streaming {
			s.disarm(wire)
		}
	}()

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
		closeClient(s.logger(), s.conn, "imap: fetch body part: close after cancel", "accountID", s.AccountID)
		s.conn = nil
		return nil, ctx.Err()
	}

	if msgData == nil {
		// No FETCH response for this UID: the message doesn't exist in the
		// selected folder. Close releases the command; any close error is
		// secondary to the not-found condition, but is still reported if
		// present.
		if err := cmd.Close(); err != nil {
			if wire.timedOut() {
				err = s.commandTimedOut(conn, err)
			}
			s.noteResultLocked(conn, err)
			return nil, fmt.Errorf("imap: fetch body part: uid %d: %w", uid, err)
		}
		return nil, fmt.Errorf("imap: fetch body part: %w", &ErrNotFound{Folder: folder, UID: uid})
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
		if err := cmd.Close(); err != nil {
			if wire.timedOut() {
				err = s.commandTimedOut(conn, err)
			}
			s.noteResultLocked(conn, err)
			return nil, fmt.Errorf("imap: fetch body part: uid %d: %w", uid, err)
		}
		return nil, fmt.Errorf("imap: fetch body part: uid %d: server returned no body section", uid)
	}

	streaming = true
	return &bodyPartReader{s: s, client: conn, wire: wire, cmd: cmd, literal: literal}, nil
}

// bodyPartReader streams an IMAP FETCH BODY[] literal through to the caller
// and, on Close, releases the connection for the next command and the
// Session's mutex that FetchBodyPart acquired on the caller's behalf.
type bodyPartReader struct {
	s       *Session
	client  *imapclient.Client
	wire    *setupConn // holds the command deadline until Close
	cmd     *imapclient.FetchCommand
	literal imap.LiteralReader

	// read and eof track how much of the literal the caller consumed, so
	// Close knows whether the connection is back at a command boundary.
	read int64
	eof  bool
	// failed is the error a read of the literal ended with, if not EOF.
	// go-imap hands the decoder back to its read loop once a literal read
	// fails, so the literal must not be read again after that.
	failed error

	closeMu sync.Mutex
	closed  bool
}

// Read streams directly from the underlying IMAP literal; no buffering
// beyond what the caller's own read buffer provides. A read that got
// nothing from the server for commandTimeout fails with ErrUnavailable.
func (r *bodyPartReader) Read(p []byte) (int, error) {
	if r.failed != nil {
		return 0, r.failed
	}
	n, err := r.literal.Read(p)
	r.read += int64(n)
	switch {
	case errors.Is(err, io.EOF):
		r.eof = true
	case err != nil:
		if r.wire.timedOut() {
			err = &ErrUnavailable{Err: fmt.Errorf("%w: %w", errCommandTimeout, err)}
		}
		r.failed = err
	}
	return n, err
}

// Close releases the session. After a full read it finishes the FETCH
// (FetchCommand.Close reads the closing parenthesis and tagged status) and
// the connection stays usable. After an early close (the caller stopped,
// say a client disconnected mid-download) it does not drain the rest of
// the literal, which on a stalled server could take forever: it aborts the
// connection and marks the session unusable, so the pool discards it
// (specs/011 research.md R5). Safe to call more than once; later calls are
// no-ops returning nil.
func (r *bodyPartReader) Close() error {
	r.closeMu.Lock()
	defer r.closeMu.Unlock()

	if r.closed {
		return nil
	}
	r.closed = true
	defer r.s.mu.Unlock()

	if !r.eof && r.read < r.literal.Size() {
		r.abort()
		// The connection is gone; only the stall timer is left to stop.
		r.s.disarm(r.wire)
		return nil
	}

	err := r.cmd.Close()
	if err != nil && r.wire.timedOut() {
		err = r.s.commandTimedOut(r.client, err)
	}
	r.s.disarm(r.wire)
	r.s.noteResultLocked(r.client, err)
	return err
}

// abort closes the connection mid-literal and forgets it. Errors from the
// dying connection are expected here and only logged: the caller chose to
// stop reading, and the connection is discarded either way.
func (r *bodyPartReader) abort() {
	s := r.s
	s.logger().Info("imap: body stream closed early; dropping the connection", "accountID", s.AccountID, "read", r.read, "size", r.literal.Size())

	// Client.Close closes the socket and then waits for go-imap's read
	// loop, which is parked until this literal is consumed; so close in
	// the background and consume what is left, which fails as soon as the
	// socket is closed. Only once the read loop has exited (Close
	// returned) is the FetchCommand released: before that, its discard
	// would read the shared buffer alongside the read loop.
	// After a failed read the read loop is no longer parked (go-imap
	// resumed it), so the literal is not touched again.
	closed := make(chan error, 1)
	go func() { closed <- r.client.Close() }()
	if r.failed == nil {
		if _, err := io.Copy(io.Discard, r.literal); err != nil {
			s.logger().Debug("imap: body stream: discard after abort", "accountID", s.AccountID, "error", err)
		}
	}
	if err := <-closed; err != nil && !errors.Is(err, net.ErrClosed) {
		s.logger().Debug("imap: body stream: close after abort", "accountID", s.AccountID, "error", err)
	}
	if err := r.cmd.Close(); err != nil {
		s.logger().Debug("imap: body stream: fetch after abort", "accountID", s.AccountID, "error", err)
	}

	if s.conn == r.client {
		s.conn = nil
	}
	s.selectedFolder = ""
	s.selectedUIDValidity = 0
	s.broken = true
	s.lastUsed = time.Now()
}
