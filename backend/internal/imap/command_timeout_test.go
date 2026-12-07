package imap

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"github.com/eigenpost/webmail/backend/internal/imap/imaptest"
)

// shortenCommandTimeout sets commandTimeout to d for the rest of the test.
// Sessions read it when they connect, so call it before Connect. Tests
// using it must not run in parallel.
func shortenCommandTimeout(t *testing.T, d time.Duration) {
	t.Helper()
	old := commandTimeout
	commandTimeout = d
	t.Cleanup(func() { commandTimeout = old })
}

// within runs fn and fails the test if it has not returned within limit,
// so a hang shows up as a failure rather than a stuck test.
func within(t *testing.T, limit time.Duration, fn func() error) (time.Duration, error) {
	t.Helper()
	done := make(chan error, 1)
	start := time.Now()
	go func() { done <- fn() }()
	select {
	case err := <-done:
		return time.Since(start), err
	case <-time.After(limit):
		t.Fatalf("still blocked after %v: no command deadline", limit)
		return 0, nil
	}
}

// TestSession_CommandTimeout_WarmSession covers the command timeout on an established
// session: a server that keeps the connection open but stops answering
// (a paused container) must fail the command with ErrUnavailable within
// the command timeout, not hang until the caller gives up, and the session
// must be left unusable so the pool discards it.
func TestSession_CommandTimeout_WarmSession(t *testing.T) {
	const timeout = 200 * time.Millisecond
	tests := []struct {
		name string
		hang string // command verb the server stops answering
		run  func(ctx context.Context, s *Session) error
	}{
		{"LIST", "LIST", func(ctx context.Context, s *Session) error {
			_, _, err := s.ListFolders(ctx)
			return err
		}},
		{"SELECT", "SELECT", func(ctx context.Context, s *Session) error {
			s.ResetSelection()
			_, _, err := s.ListMessages(ctx, "INBOX", FetchWindow{Limit: 10})
			return err
		}},
		{"UID SEARCH", "UID", func(ctx context.Context, s *Session) error {
			_, _, err := s.ListMessages(ctx, "INBOX", FetchWindow{Limit: 10})
			return err
		}},
		{"UID STORE", "UID", func(ctx context.Context, s *Session) error {
			return s.runCommand(ctx, func(c *imapclient.Client) error {
				var set imap.UIDSet
				set.AddNum(1)
				return c.Store(set, &imap.StoreFlags{Op: imap.StoreFlagsAdd, Flags: []imap.Flag{imap.FlagSeen}}, nil).Close()
			})
		}},
		{"NOOP", "NOOP", func(ctx context.Context, s *Session) error {
			return s.Ping(ctx)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			shortenCommandTimeout(t, timeout)
			srv := newFakeIMAPServer(t, withFolders([]fakeFolder{inboxWithMessages(fakeMessage{UID: 1, Body: "x"})}))
			s := &Session{}
			// Stop the server first: it unblocks anything still hanging.
			defer s.Close(context.Background())
			defer srv.Close()

			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if err := s.Connect(ctx, testSessionConfig(srv.Addr())); err != nil {
				t.Fatalf("Connect() error = %v", err)
			}
			// Warm: a folder selected, commands answered.
			if _, _, err := s.ListMessages(ctx, "INBOX", FetchWindow{Limit: 10}); err != nil {
				t.Fatalf("ListMessages() before the stall: %v", err)
			}

			srv.HangCommand(tt.hang)
			elapsed, err := within(t, 5*time.Second, func() error { return tt.run(ctx, s) })

			var unavailable *ErrUnavailable
			if !errors.As(err, &unavailable) {
				t.Fatalf("error = %v, want ErrUnavailable", err)
			}
			if !errors.Is(err, errCommandTimeout) {
				t.Errorf("error = %v, want it to name the command timeout", err)
			}
			if isCtxErr(err) {
				t.Errorf("error = %v; the caller's context did not end", err)
			}
			// A read retries once on a fresh connection, which stalls too.
			if elapsed > 4*timeout {
				t.Errorf("took %v, want about one or two command timeouts (%v)", elapsed, timeout)
			}
			if s.Usable() {
				t.Fatal("Usable() = true after a command timed out; the pool would reuse a dead connection")
			}
			if !s.ConnectionFailed() {
				t.Fatal("ConnectionFailed() = false after the server stopped answering")
			}
		})
	}
}

// TestSession_ConnectionFailed tells a server that went away from every
// other failure: only the former counts.
func TestSession_ConnectionFailed(t *testing.T) {
	t.Parallel()
	connect := func(t *testing.T, opts ...fakeServerOption) (*fakeIMAPServer, *Session, context.Context) {
		t.Helper()
		srv := newFakeIMAPServer(t, opts...)
		s := &Session{}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		t.Cleanup(func() {
			srv.Close()
			cancel()
			if err := s.Close(context.Background()); err != nil {
				t.Logf("Close() error = %v", err)
			}
		})
		if err := s.Connect(ctx, testSessionConfig(srv.Addr())); err != nil {
			t.Fatalf("Connect() error = %v", err)
		}
		return srv, s, ctx
	}

	t.Run("NO answer", func(t *testing.T) {
		_, s, ctx := connect(t, imaptest.WithFailCommand("CREATE"))
		if err := s.CreateFolder(ctx, "", "x"); err == nil {
			t.Fatal("CreateFolder() answered NO = nil")
		}
		if s.ConnectionFailed() {
			t.Fatal("ConnectionFailed() = true after a NO answer")
		}
	})
	t.Run("caller cancels", func(t *testing.T) {
		_, s, ctx := connect(t, withHangCommand("LIST"))
		reqCtx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
		defer cancel()
		if _, _, err := s.ListFolders(reqCtx); err == nil {
			t.Fatal("ListFolders() on a hung server = nil")
		}
		if s.ConnectionFailed() {
			t.Fatal("ConnectionFailed() = true after the caller's own deadline")
		}
	})
	t.Run("dropped connection", func(t *testing.T) {
		srv, s, ctx := connect(t)
		srv.SetRefuseConnections(true)
		srv.DropConnections()
		if _, _, err := s.ListFolders(ctx); err == nil {
			t.Fatal("ListFolders() on a dropped connection = nil")
		}
		if !s.ConnectionFailed() {
			t.Fatal("ConnectionFailed() = false after the connection dropped")
		}
	})
	t.Run("success clears it", func(t *testing.T) {
		srv, s, ctx := connect(t)
		srv.DropConnections()
		// The read reconnects once and succeeds.
		if _, _, err := s.ListFolders(ctx); err != nil {
			t.Fatalf("ListFolders() after a drop with the server up = %v", err)
		}
		if s.ConnectionFailed() {
			t.Fatal("ConnectionFailed() = true after the retried command succeeded")
		}
	})
}

// TestSession_CommandTimeout_IdleSessionKept: the deadline covers commands
// only. A pooled session left quiet for longer than the command timeout is
// still usable afterwards.
func TestSession_CommandTimeout_IdleSessionKept(t *testing.T) {
	shortenCommandTimeout(t, 50*time.Millisecond)
	srv := newFakeIMAPServer(t)
	defer srv.Close()

	s := &Session{}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.Connect(ctx, testSessionConfig(srv.Addr())); err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	defer s.Close(context.Background())

	time.Sleep(200 * time.Millisecond)
	if !s.Usable() {
		t.Fatal("Usable() = false after a quiet spell with no command running")
	}
	if err := s.Ping(ctx); err != nil {
		t.Fatalf("Ping() after a quiet spell: %v", err)
	}
}

// TestWaitForChange_NotCutByCommandTimeout: IDLE waits on a quiet server
// by design; the command deadline must not end it.
func TestWaitForChange_NotCutByCommandTimeout(t *testing.T) {
	shortenCommandTimeout(t, 50*time.Millisecond)
	srv := newFakeIMAPServer(t)
	defer srv.Close()
	s, ctx := connectWatching(t, srv)
	if _, _, err := s.FolderDelta(ctx, "INBOX", nil); err != nil {
		t.Fatal(err)
	}

	changed, err := s.WaitForChange(ctx, 300*time.Millisecond)
	if err != nil || changed {
		t.Fatalf("WaitForChange() = %v, %v; want false, nil after a quiet refresh interval", changed, err)
	}
	if !s.Usable() {
		t.Fatal("Usable() = false after a quiet IDLE")
	}
	if err := s.Ping(ctx); err != nil {
		t.Fatalf("Ping() after idling: %v", err)
	}
}

// TestFetchBodyPart_SlowBodyOutlivesCommandTimeout: the body deadline is
// for no progress, not total time. A download that keeps arriving but
// takes several command timeouts in all completes.
func TestFetchBodyPart_SlowBodyOutlivesCommandTimeout(t *testing.T) {
	const timeout = 150 * time.Millisecond
	shortenCommandTimeout(t, timeout)
	// longBody is ~170 bytes: ~22 chunks of 8 bytes, 30ms apart.
	srv := newFakeIMAPServer(t, bodyFolder(longBody), imaptest.WithBodyChunkDelay(30*time.Millisecond))
	defer srv.Close()

	s := &Session{}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := s.Connect(ctx, testSessionConfig(srv.Addr())); err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	defer s.Close(context.Background())

	start := time.Now()
	rc, _, err := s.FetchBodyPart(ctx, "INBOX", 7, 0, "")
	if err != nil {
		t.Fatalf("FetchBodyPart() error = %v", err)
	}
	got, err := io.ReadAll(rc)
	if err != nil {
		t.Fatalf("ReadAll() error = %v", err)
	}
	if err := rc.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	if elapsed := time.Since(start); elapsed < 2*timeout {
		t.Fatalf("download took %v; the test needs it longer than the command timeout (%v)", elapsed, timeout)
	}
	if string(got) != longBody {
		t.Fatalf("body = %q, want %q", got, longBody)
	}
	if !s.Usable() {
		t.Fatal("Usable() = false after a full slow download")
	}
}

// TestFetchBodyPart_StalledBodyTimesOut: a body that stops arriving fails
// the read with ErrUnavailable once nothing has come for the command
// timeout, and the session is discarded.
func TestFetchBodyPart_StalledBodyTimesOut(t *testing.T) {
	const timeout = 150 * time.Millisecond
	shortenCommandTimeout(t, timeout)
	srv := newFakeIMAPServer(t, bodyFolder(longBody), withStallMidBody())
	s := &Session{}
	defer s.Close(context.Background())
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := s.Connect(ctx, testSessionConfig(srv.Addr())); err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	rc, _, err := s.FetchBodyPart(ctx, "INBOX", 7, 0, "")
	if err != nil {
		t.Fatalf("FetchBodyPart() error = %v", err)
	}
	// Runs first on a failed run: the reader holds the session until
	// closed, so s.Close above would wait for it forever.
	defer func() {
		if err := rc.Close(); err != nil {
			t.Errorf("deferred Close() error = %v", err)
		}
	}()

	var got []byte
	_, err = within(t, 5*time.Second, func() error {
		var err error
		got, err = io.ReadAll(rc)
		return err
	})
	var unavailable *ErrUnavailable
	if !errors.As(err, &unavailable) || !errors.Is(err, errCommandTimeout) {
		t.Fatalf("ReadAll() error = %v, want ErrUnavailable naming the command timeout", err)
	}
	if !strings.HasPrefix(longBody, string(got)) || len(got) == 0 {
		t.Fatalf("read %q before the stall, want a prefix of the body", got)
	}
	if _, err := within(t, 2*time.Second, rc.Close); err != nil {
		t.Errorf("Close() error = %v, want nil", err)
	}
	if s.Usable() {
		t.Fatal("Usable() = true after a stalled download")
	}
}

// TestSetupConn_UploadCountsAsProgress: while a command uploads (an APPEND
// literal) the server is silent by right, so data going out must keep the
// read side of the command deadline alive; once the upload stops, a
// silent server times out.
func TestSetupConn_UploadCountsAsProgress(t *testing.T) {
	t.Parallel()
	const idle = 100 * time.Millisecond
	client, server := net.Pipe()
	defer func() {
		if err := server.Close(); err != nil {
			t.Errorf("close server end: %v", err)
		}
	}()
	conn := &setupConn{Conn: client, rec: &greetingRecorder{}, idle: idle}
	defer func() {
		if err := conn.Close(); err != nil {
			t.Errorf("close client end: %v", err)
		}
	}()
	if err := conn.arm(stallHook{}); err != nil {
		t.Fatalf("arm() error = %v", err)
	}

	// The server end takes the upload and never answers.
	go func() {
		if _, err := io.Copy(io.Discard, server); err != nil {
			t.Logf("server end: %v", err)
		}
	}()

	// go-imap's read loop, waiting for the response.
	readDone := make(chan error, 1)
	start := time.Now()
	go func() {
		_, err := conn.Read(make([]byte, 1))
		readDone <- err
	}()

	// Upload for four deadlines' worth of time, a chunk every 40ms.
	for time.Since(start) < 4*idle {
		if _, err := conn.Write([]byte("0123456789")); err != nil {
			t.Fatalf("Write() during upload: %v", err)
		}
		select {
		case err := <-readDone:
			t.Fatalf("read ended after %v during a progressing upload: %v", time.Since(start), err)
		case <-time.After(40 * time.Millisecond):
		}
	}

	select {
	case err := <-readDone:
		if !errors.Is(err, os.ErrDeadlineExceeded) {
			t.Fatalf("Read() error = %v, want a deadline error", err)
		}
	case <-time.After(5 * idle):
		t.Fatal("Read() still blocked well after the upload stopped")
	}
	if !conn.timedOut() {
		t.Fatal("timedOut() = false after the command deadline passed")
	}
}
