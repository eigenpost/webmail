//go:build integration

package imap

// Integration test suite for tasks.md T022, exercising the real Session/
// Engine implementation (session.go, folders.go, messages.go, body.go)
// against a real IMAP server (Greenmail, started via
// backend/docker-compose.test.yml) rather than the in-process fake server
// harness used by folders_test.go/messages_test.go/body_test.go/
// session_test.go.
//
// This file is guarded by the `integration` build tag (see quickstart.md
// §2's `-tags integration` invocation) so it is excluded from the default
// `go test ./...` loop: running it requires a real IMAP server reachable at
// IMAPIO_TEST_IMAP_HOST/_PORT with IMAPIO_TEST_IMAP_USER/_PASS credentials,
// which is not available in every dev/CI environment. Each test skips
// cleanly (via integrationConfig's t.Skip) rather than failing when those
// env vars are unset, so `go test -tags integration ./...` is still safe to
// run without Docker/a live server present — it just skips.

import (
	"context"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2/imapclient"
)

// integrationConfig reads the IMAPIO_TEST_IMAP_* env vars documented in
// quickstart.md §2 and returns a SessionConfig ready to pass to
// Session.Connect. It skips the calling test (rather than failing) when the
// required env vars aren't set, so this suite is safe to run in
// environments without a live IMAP server as long as the `integration`
// build tag isn't part of the default test run.
func integrationConfig(t *testing.T) SessionConfig {
	t.Helper()

	host := os.Getenv("IMAPIO_TEST_IMAP_HOST")
	portStr := os.Getenv("IMAPIO_TEST_IMAP_PORT")
	user := os.Getenv("IMAPIO_TEST_IMAP_USER")
	pass := os.Getenv("IMAPIO_TEST_IMAP_PASS")

	if host == "" || portStr == "" || user == "" || pass == "" {
		t.Skip("set IMAPIO_TEST_IMAP_HOST/_PORT/_USER/_PASS to run integration tests against a real IMAP server (see quickstart.md §2)")
	}

	port, err := strconv.Atoi(portStr)
	if err != nil {
		t.Fatalf("invalid IMAPIO_TEST_IMAP_PORT %q: %v", portStr, err)
	}

	return SessionConfig{
		AccountID: "integration-test",
		Host:      host,
		Port:      port,
		// Greenmail's plain IMAP port (3143) per docker-compose.test.yml
		// does not offer TLS/STARTTLS; TLSModeNone is dev/local-test only
		// per engine.go's TLSMode doc.
		TLSMode:  TLSModeNone,
		Username: user,
		Secret:   pass,
	}
}

// connectIntegrationSession connects a fresh *Session for one test and
// registers a cleanup to close it, following the same Session/Connect
// pattern used against the fake server in session_test.go/folders_test.go/
// etc., just pointed at a real server via integrationConfig.
func connectIntegrationSession(ctx context.Context, t *testing.T) *Session {
	t.Helper()

	cfg := integrationConfig(t)

	s := &Session{}
	if err := s.Connect(ctx, cfg); err != nil {
		t.Fatalf("Connect() error = %v, want nil (is the Greenmail container from backend/docker-compose.test.yml running and reachable at %s:%d?)", err, cfg.Host, cfg.Port)
	}
	t.Cleanup(func() {
		_ = s.Close(context.Background())
	})

	return s
}

// appendMessage APPENDs a raw RFC 5322 message into folder on s, failing the
// test on any error. It is used by TestEngine_Integration_MessageList and
// TestEngine_Integration_StreamedFetch to self-seed a message rather than
// depending on out-of-band seeding: as of this writing,
// backend/docker-compose.test.yml's GREENMAIL_OPTS only provisions the
// test@example.com account (-Dgreenmail.users=...) — it does not seed any
// messages into INBOX, and quickstart.md documents no separate seeding
// step. Self-seeding via APPEND (go-imap/v2's imapclient.Client.Append,
// confirmed against the vendored github.com/emersion/go-imap/v2 source)
// makes these tests self-contained and independent of undocumented server
// setup, rather than merely tolerating "maybe there are messages, maybe
// there aren't."
func appendMessage(ctx context.Context, t *testing.T, s *Session, folder string, body []byte) {
	t.Helper()

	err := s.runCommand(ctx, func(c *imapclient.Client) error {
		cmd := c.Append(folder, int64(len(body)), nil)
		if _, werr := cmd.Write(body); werr != nil {
			_ = cmd.Close()
			return fmt.Errorf("append: write: %w", werr)
		}
		if cerr := cmd.Close(); cerr != nil {
			return fmt.Errorf("append: close: %w", cerr)
		}
		_, werr := cmd.Wait()
		return werr
	})
	if err != nil {
		t.Fatalf("appendMessage(%q): %v", folder, err)
	}
}

// TestEngine_Integration_FolderList connects to a real IMAP server (per
// quickstart.md §2's env-var-driven invocation) and asserts ListFolders
// reports INBOX, per quickstart.md's "Expected: connects, lists folders
// (INBOX present)".
func TestEngine_Integration_FolderList(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	s := connectIntegrationSession(ctx, t)

	folders, err := s.ListFolders(ctx)
	if err != nil {
		t.Fatalf("ListFolders() error = %v, want nil", err)
	}

	found := false
	for _, f := range folders {
		if strings.EqualFold(f.Name, "INBOX") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("ListFolders() = %+v, want a folder named INBOX", folders)
	}
}

// TestEngine_Integration_MessageList connects to a real IMAP server,
// self-seeds one message into INBOX via APPEND (see appendMessage's doc
// comment for why), then asserts ListMessages reports it, per
// quickstart.md's "lists messages in a seeded folder".
func TestEngine_Integration_MessageList(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	s := connectIntegrationSession(ctx, t)

	subject := fmt.Sprintf("imapio-integration-test-%d", time.Now().UnixNano())
	msg := fmt.Sprintf(
		"From: sender@example.com\r\nTo: recipient@example.com\r\nSubject: %s\r\nDate: %s\r\n\r\nHello from TestEngine_Integration_MessageList.\r\n",
		subject, time.Now().UTC().Format(time.RFC1123Z),
	)
	appendMessage(ctx, t, s, "INBOX", []byte(msg))

	msgs, err := s.ListMessages(ctx, "INBOX", FetchWindow{Limit: 50})
	if err != nil {
		t.Fatalf("ListMessages() error = %v, want nil", err)
	}
	// ListMessages' contract (engine.go.md) returns a non-nil (possibly
	// empty) slice; assert that regardless of whether our seeded message
	// happens to be found below, matching the defensive posture the task
	// description calls for around folders that may otherwise be empty.
	if msgs == nil {
		t.Fatalf("ListMessages() = nil, want a non-nil (possibly empty) slice")
	}

	found := false
	for _, m := range msgs {
		if m.Envelope.Subject == subject {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("ListMessages() = %+v, want a message with subject %q (the one just appended)", msgs, subject)
	}
}

// TestEngine_Integration_StreamedFetch connects to a real IMAP server,
// self-seeds a multi-MB message into INBOX via APPEND, then FetchBodyParts
// it and asserts the fetch streams the full body via small incremental
// reads, per quickstart.md's "streams at least one message body part
// without buffering the full body" and the task's "streamed fetch of a
// multi-MB seeded message".
//
// Unlike body_test.go's TestFetchBodyPart_Streaming (which runs against the
// in-process fake server harness and can therefore assert an exact
// Read()-call-count/chunk-size granularity because the harness controls
// exactly how the literal is written to the wire), this test talks to a
// real IMAP server over a real TCP connection: OS/TCP-stack and
// image/library-level buffering are outside this package's control, so
// asserting "each Read() call only ever returns N bytes" would be flaky
// against a real server for reasons that have nothing to do with whether
// FetchBodyPart itself buffers. Instead this test asserts the two things
// that actually matter for the "no io.ReadAll-style full buffering inside
// the engine" property from the caller's point of view:
//  1. FetchBodyPart returns promptly (it does not block trying to read the
//     multi-MB body to completion server-side before returning the
//     io.ReadCloser to the caller).
//  2. Reading the returned io.ReadCloser incrementally through a small,
//     fixed-size buffer (never io.ReadAll) requires more than one Read()
//     call and still yields exactly the bytes that were appended.
func TestEngine_Integration_StreamedFetch(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	s := connectIntegrationSession(ctx, t)

	// Build a deliberately large (~3MiB) synthetic body out of repeated
	// text so this test proves streaming behavior against a real,
	// multi-MB message rather than a small fixture.
	const line = "The quick brown fox jumps over the lazy dog. Streaming integration test payload padding.\n"
	var payload strings.Builder
	for payload.Len() < 3*1024*1024 {
		payload.WriteString(line)
	}

	subject := fmt.Sprintf("imapio-integration-streamed-fetch-%d", time.Now().UnixNano())
	header := fmt.Sprintf(
		"From: sender@example.com\r\nTo: recipient@example.com\r\nSubject: %s\r\nDate: %s\r\n\r\n",
		subject, time.Now().UTC().Format(time.RFC1123Z),
	)
	body := []byte(header + payload.String())
	appendMessage(ctx, t, s, "INBOX", body)

	msgs, err := s.ListMessages(ctx, "INBOX", FetchWindow{Limit: 50})
	if err != nil {
		t.Fatalf("ListMessages() error = %v, want nil", err)
	}
	var uid uint32
	for _, m := range msgs {
		if m.Envelope.Subject == subject {
			uid = m.UID
			break
		}
	}
	if uid == 0 {
		t.Fatalf("could not find just-appended message (subject %q) via ListMessages(); got %+v", subject, msgs)
	}

	fetchStart := time.Now()
	rc, meta, err := s.FetchBodyPart(ctx, "INBOX", uid, "")
	fetchLatency := time.Since(fetchStart)
	if err != nil {
		t.Fatalf("FetchBodyPart() error = %v, want nil", err)
	}
	defer rc.Close()

	// FetchBodyPart must return promptly rather than blocking until it has
	// buffered the whole ~3MiB body; 5s is a generous bound for a local
	// Greenmail container issuing the FETCH command and returning the
	// first FetchMessageData, well short of the time it would take to
	// actually transfer/buffer the whole literal over a real connection.
	if fetchLatency > 5*time.Second {
		t.Errorf("FetchBodyPart() took %v to return before any Read(), want well under 5s (suggests it buffered the full body before returning)", fetchLatency)
	}

	if meta.Size > 0 && meta.Size != int64(len(body)) {
		t.Errorf("BodyPartMeta.Size = %d, want %d (the appended message's exact size)", meta.Size, len(body))
	}

	buf := make([]byte, 4096) // deliberately small vs. the ~3MiB body
	var got []byte
	reads := 0
	for {
		n, rerr := rc.Read(buf)
		if n > 0 {
			got = append(got, buf[:n]...)
		}
		reads++
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			t.Fatalf("Read() error = %v, want nil or io.EOF", rerr)
		}
	}

	if len(got) != len(body) {
		t.Errorf("read %d bytes total, want %d (the appended message size)", len(got), len(body))
	}
	if reads < 2 {
		t.Errorf("Read() was called only %d time(s) for a ~%dMiB body with a 4096-byte buffer; want multiple incremental reads", reads, len(body)/(1024*1024))
	}
}
