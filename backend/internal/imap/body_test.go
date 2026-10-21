package imap

import (
	"context"
	"io"
	"testing"
	"time"
)

// TestFetchBodyPart_Streaming is a test for Session.FetchBodyPart against the
// fake IMAP server harness, per tasks.md T011.
//
// NOTE (2026-07-25): FetchBodyPart is not implemented yet — it lands in T016
// (backend/internal/imap/body.go). Per tasks.md's TDD instruction ("Write
// these first; they should fail until the corresponding implementation task
// lands"), this file is written now against the contract
// (contracts/engine.go.md: `FetchBodyPart(ctx context.Context, folder
// string, uid uint32, partPath string) (io.ReadCloser, BodyPartMeta,
// error)`) even though `(*Session).FetchBodyPart` does not exist yet.
// Because Go compiles a package as a whole, this causes the entire
// internal/imap package to fail to build/vet/test (not just this file)
// until T016 lands — that is expected and is the intended "red" state of
// this test, matching T009's folders_test.go and T010's messages_test.go
// before T014/T015 landed respectively.
//
// This test reuses T010's fake_server_test.go harness unchanged: its
// writeFetchResponse already streams a fakeMessage.Body as a multi-chunk
// IMAP literal (8-byte chunks, 1ms pause between chunks) whenever BODY[] /
// BODY.PEEK[] is requested, which is exactly the streaming behavior needed
// to prove FetchBodyPart does not fully buffer the part before returning.
// No fake-server extension was needed for this task.
func TestFetchBodyPart_Streaming(t *testing.T) {
	// Body is long enough to span many 8-byte literal chunks (>40 chunks),
	// giving the incremental-read assertion below plenty of margin against
	// flakiness from a single lucky large read.
	const body = "Subject: fake\r\n\r\nThis is a fairly long fake message body used to prove that " +
		"FetchBodyPart streams incrementally from the network rather than reading the " +
		"whole IMAP literal into memory before returning the io.ReadCloser to the caller. " +
		"Padding padding padding padding padding padding padding padding.\r\n"

	srv := newFakeIMAPServer(t, withFolders([]fakeFolder{
		{
			Name:        "INBOX",
			Delimiter:   "/",
			Attributes:  []string{`\HasNoChildren`},
			UIDValidity: 1,
			Exists:      1,
			Messages: []fakeMessage{
				{UID: 7, Subject: "fake", Body: body},
			},
		},
	}))
	defer srv.Close()

	s := &Session{}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := s.Connect(ctx, testSessionConfig(srv.Addr())); err != nil {
		t.Fatalf("Connect() error = %v, want nil", err)
	}
	defer s.Close(context.Background())

	rc, meta, err := s.FetchBodyPart(ctx, "INBOX", 7, 0, "")
	if err != nil {
		t.Fatalf("FetchBodyPart() error = %v, want nil", err)
	}
	if rc == nil {
		t.Fatalf("FetchBodyPart() returned nil io.ReadCloser, want non-nil")
	}
	defer rc.Close()

	// Wrap the returned reader to count individual Read() invocations, and
	// read it incrementally via small buffers (never io.ReadAll) so we
	// observe the caller-visible Read-call granularity rather than letting
	// a helper coalesce everything into one syscall-driving loop.
	counting := &readCallCounter{r: rc}

	var got []byte
	buf := make([]byte, 4) // deliberately small to encourage many Read calls
	for {
		n, rerr := counting.Read(buf)
		if n > 0 {
			got = append(got, buf[:n]...)
		}
		if rerr != nil {
			if rerr != io.EOF {
				t.Fatalf("Read() error = %v, want nil or io.EOF", rerr)
			}
			break
		}
	}

	if string(got) != body {
		t.Fatalf("FetchBodyPart() streamed content = %q, want %q", string(got), body)
	}

	// Key streaming assertion: consuming the body took multiple Read calls,
	// not one Read call returning the entire literal. This proves
	// FetchBodyPart did not read the full part into memory up front and
	// hand back a single in-memory buffer disguised as an io.ReadCloser.
	if counting.calls < 2 {
		t.Fatalf("FetchBodyPart() reader was fully consumed in %d Read call(s), want >= 2 (streaming, not full-buffer read)", counting.calls)
	}

	// BodyPartMeta assertions.
	//
	// Assumption (MIMEType): the fake server's FETCH harness does not model
	// BODYSTRUCTURE at all (see fake_server_test.go's writeFetchResponse,
	// which only ever emits UID/ENVELOPE/FLAGS/RFC822.SIZE/BODY[] items).
	// BODYSTRUCTURE parsing isn't scoped into any task visible from here, so
	// FetchBodyPart has no server-reported MIME type to work with when
	// fetching the whole body (partPath == ""). Per this package's "no
	// protocol leakage, decoding is a caller/API-layer concern" stance
	// (engine.go.md), the reasonable default for the whole-message case is
	// "message/rfc822" (the RFC 2046 media type for an entire message),
	// rather than guessing a leaf MIME type the server never advertised.
	if meta.MIMEType != "message/rfc822" {
		t.Errorf("BodyPartMeta.MIMEType = %q, want %q (whole-body default; see test comment)", meta.MIMEType, "message/rfc822")
	}

	// Assumption (Size): RFC822.SIZE is available from this harness (T010)
	// and FetchBodyPart requests it, so Size should reflect the actual body
	// length rather than falling back to the -1 "unknown" sentinel
	// documented on BodyPartMeta.Size for the case where BODYSTRUCTURE
	// wasn't available.
	if meta.Size != int64(len(body)) {
		t.Errorf("BodyPartMeta.Size = %d, want %d (len(body))", meta.Size, len(body))
	}

	// Assumption (Encoding): nothing in this harness configures a
	// Content-Transfer-Encoding, and BODYSTRUCTURE (the only IMAP source for
	// that field) is not modeled here. The reasonable default when no
	// transfer encoding was reported is "7bit" (RFC 2045's default transfer
	// encoding when none is specified), signaling "raw bytes, no decoding
	// needed" rather than an empty/ambiguous string.
	if meta.Encoding != "7bit" {
		t.Errorf("BodyPartMeta.Encoding = %q, want %q (default when server reports none; see test comment)", meta.Encoding, "7bit")
	}

	if err := rc.Close(); err != nil {
		t.Errorf("second Close() error = %v, want nil", err)
	}
}

// TestFetchBodyPart_NotFound covers the case where the requested UID does
// not exist in the selected folder.
//
// Ambiguity note (Engine-layer error taxonomy): contracts/rest-api.md
// documents "404 Not Found if uid/partPath doesn't resolve to an existing
// part" as REST-layer behavior, but errors.go's current sentinel taxonomy
// (ErrReauthRequired, ErrUnavailable, ErrUnsupported) has no "not found"
// member — none of the three cleanly fits "the UID is simply absent from
// this folder" (it isn't an auth failure, a connectivity failure, or a
// missing server capability). This mirrors the ambiguity flagged for the
// REST layer around T013. Absent a dedicated ErrNotFound type in this
// package, this test only asserts that FetchBodyPart returns a non-nil
// error and a nil io.ReadCloser for an unknown UID; it deliberately does
// NOT assert errors.As against any specific sentinel type, since none of
// the existing ones is semantically correct and inventing one is outside
// this test-only task's scope (T011 is TEST-FIRST; introducing a new
// exported error type is an implementation-shape decision for T016).
func TestFetchBodyPart_NotFound(t *testing.T) {
	srv := newFakeIMAPServer(t, withFolders([]fakeFolder{
		{
			Name:        "INBOX",
			Delimiter:   "/",
			Attributes:  []string{`\HasNoChildren`},
			UIDValidity: 1,
			Exists:      1,
			Messages: []fakeMessage{
				{UID: 1, Subject: "only-message", Body: "only body"},
			},
		},
	}))
	defer srv.Close()

	s := &Session{}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := s.Connect(ctx, testSessionConfig(srv.Addr())); err != nil {
		t.Fatalf("Connect() error = %v, want nil", err)
	}
	defer s.Close(context.Background())

	rc, _, err := s.FetchBodyPart(ctx, "INBOX", 999, 0, "")
	if err == nil {
		if rc != nil {
			rc.Close()
		}
		t.Fatalf("FetchBodyPart() with unknown UID error = nil, want a non-nil error")
	}
	if rc != nil {
		rc.Close()
		t.Fatalf("FetchBodyPart() with unknown UID returned a non-nil io.ReadCloser alongside an error, want nil")
	}
}

// readCallCounter wraps an io.Reader and counts how many times Read was
// invoked, so tests can assert on Read-call granularity (streaming vs.
// single full-buffer read) without relying on timing.
type readCallCounter struct {
	r     io.Reader
	calls int
}

func (c *readCallCounter) Read(p []byte) (int, error) {
	c.calls++
	return c.r.Read(p)
}

// bodyFolder is an INBOX holding one message with the given body at UID 7.
func bodyFolder(body string) fakeServerOption {
	return withFolders([]fakeFolder{{
		Name:        "INBOX",
		Delimiter:   "/",
		Attributes:  []string{`\HasNoChildren`},
		UIDValidity: 1,
		Exists:      1,
		Messages:    []fakeMessage{{UID: 7, Subject: "fake", Body: body}},
	}})
}

const longBody = "Subject: fake\r\n\r\n" +
	"A body long enough that half of it is well past the first small read, " +
	"so the reader is closed with most of the literal still on the wire.\r\n"

// TestFetchBodyPart_EarlyCloseOnStalledServer covers B17: the server sends
// half the literal and stalls. Closing the reader early must return at once
// (not drain the rest of the literal) and leave the session unusable, so
// the pool discards it instead of handing out a connection mid-literal.
func TestFetchBodyPart_EarlyCloseOnStalledServer(t *testing.T) {
	srv := newFakeIMAPServer(t, bodyFolder(longBody), withStallMidBody())
	s := &Session{}
	// Deferred in this order so a failing run stops the server (unblocking
	// a stuck Close) before closing the session, which waits for it.
	defer s.Close(context.Background())
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.Connect(ctx, testSessionConfig(srv.Addr())); err != nil {
		t.Fatalf("Connect() error = %v", err)
	}

	rc, _, err := s.FetchBodyPart(ctx, "INBOX", 7, 0, "")
	if err != nil {
		t.Fatalf("FetchBodyPart() error = %v", err)
	}
	buf := make([]byte, 8)
	if _, err := io.ReadFull(rc, buf); err != nil {
		t.Fatalf("Read() error = %v", err)
	}

	closed := make(chan error, 1)
	start := time.Now()
	go func() { closed <- rc.Close() }()
	select {
	case err := <-closed:
		if err != nil {
			t.Errorf("Close() error = %v, want nil (the caller chose to stop)", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("Close() still blocked after 2s on a stalled server")
	}
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Fatalf("Close() took %v, want well under a second", elapsed)
	}
	if s.Usable() {
		t.Fatalf("Usable() = true after an early close; the connection must be discarded")
	}
}

// TestFetchBodyPart_FullReadKeepsSession: a body read to the end releases
// the session cleanly for the next command.
func TestFetchBodyPart_FullReadKeepsSession(t *testing.T) {
	srv := newFakeIMAPServer(t, bodyFolder(longBody))
	defer srv.Close()

	s := &Session{}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.Connect(ctx, testSessionConfig(srv.Addr())); err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	defer s.Close(context.Background())

	for i := range 2 {
		rc, _, err := s.FetchBodyPart(ctx, "INBOX", 7, 0, "")
		if err != nil {
			t.Fatalf("FetchBodyPart() #%d error = %v", i+1, err)
		}
		got, err := io.ReadAll(rc)
		if err != nil {
			t.Fatalf("ReadAll() #%d error = %v", i+1, err)
		}
		if string(got) != longBody {
			t.Fatalf("body #%d = %q, want %q", i+1, got, longBody)
		}
		if err := rc.Close(); err != nil {
			t.Fatalf("Close() #%d error = %v", i+1, err)
		}
		if !s.Usable() {
			t.Fatalf("Usable() = false after a full read #%d", i+1)
		}
	}
	if n := srv.Logins(); n != 1 {
		t.Fatalf("server saw %d logins, want 1 (the connection was reused)", n)
	}
}
