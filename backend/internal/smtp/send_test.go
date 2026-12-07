package smtp

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/iotest"
	"time"

	"github.com/eigenpost/webmail/backend/internal/imap"
)

// TestConnect_HappyPath proves connect() succeeds against a well-behaved
// fake server: dial, EHLO, and AUTH PLAIN all complete, yielding a live
// *gosmtp.Client the caller can issue further commands against.
func TestConnect_HappyPath(t *testing.T) {
	srv := newFakeSMTPServer(t)
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	cfg := testSMTPConfig(srv.Addr())
	client, err := connect(ctx, cfg)
	if err != nil {
		t.Fatalf("connect() error = %v, want nil", err)
	}
	defer client.Close()
}

// TestConnect_ErrorPaths covers the ErrUnavailable (server down) and
// ErrReauthRequired (bad credentials) branches of connect().
func TestConnect_ErrorPaths(t *testing.T) {
	tests := []struct {
		name    string
		addr    func(t *testing.T) string
		wantErr string // "unavailable" or "reauth"
	}{
		{
			name: "server unreachable",
			addr: func(t *testing.T) string {
				t.Helper()
				// Start a fake server, grab its address, then close it
				// immediately so nothing is listening by the time connect
				// dials it.
				srv := newFakeSMTPServer(t)
				addr := srv.Addr()
				srv.Close()
				return addr
			},
			wantErr: "unavailable",
		},
		{
			name: "bad credentials",
			addr: func(t *testing.T) string {
				t.Helper()
				srv := newFakeSMTPServer(t, withRejectAuth())
				t.Cleanup(srv.Close)
				return srv.Addr()
			},
			wantErr: "reauth",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			addr := tt.addr(t)

			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()

			cfg := testSMTPConfig(addr)
			_, err := connect(ctx, cfg)
			if err == nil {
				t.Fatalf("connect() error = nil, want an error")
			}

			switch tt.wantErr {
			case "unavailable":
				var target *ErrUnavailable
				if !errors.As(err, &target) {
					t.Fatalf("connect() error = %v, want errors.As match for *ErrUnavailable", err)
				}
			case "reauth":
				var target *ErrReauthRequired
				if !errors.As(err, &target) {
					t.Fatalf("connect() error = %v, want errors.As match for *ErrReauthRequired", err)
				}
			}
		})
	}
}

// TestConnect_CancellationDuringAuth proves that a canceled/timed-out ctx
// during a hung AUTH round trip causes connect() to return promptly with a
// context error, rather than hanging or misclassifying the timeout as
// ErrReauthRequired.
func TestConnect_CancellationDuringAuth(t *testing.T) {
	srv := newFakeSMTPServer(t, withHangCommand("AUTH"))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()

	cfg := testSMTPConfig(srv.Addr())

	start := time.Now()
	_, err := connect(ctx, cfg)
	elapsed := time.Since(start)

	if err == nil {
		t.Fatalf("connect() error = nil, want a context error")
	}
	if !isCtxErr(err) {
		t.Fatalf("connect() error = %v, want a context cancellation/deadline error", err)
	}

	var reauth *ErrReauthRequired
	if errors.As(err, &reauth) {
		t.Fatalf("connect() error = %v, misclassified cancellation as ErrReauthRequired", err)
	}

	if elapsed > time.Second {
		t.Fatalf("connect() took %v to return after cancellation, want well under 1s", elapsed)
	}
}

// TestConnect_Cancellation_NoGoroutineLeak drives a hung-AUTH cancellation
// scenario and confirms the goroutine count returns to (approximately)
// baseline afterward, guarding against a broken cancellation wrapper
// leaking the goroutine started in awaitCancelable.
func TestConnect_Cancellation_NoGoroutineLeak(t *testing.T) {
	baseline := goroutineCountSettled(t)

	func() {
		srv := newFakeSMTPServer(t, withHangCommand("AUTH"))
		defer srv.Close()

		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()

		_, _ = connect(ctx, testSMTPConfig(srv.Addr()))
	}()

	after := goroutineCountSettled(t)

	// Allow a little slack for test-runtime/background noise, but a genuine
	// leak (one goroutine per cancellation left stuck on a closed conn)
	// would show up as a persistent, larger delta than this.
	const slack = 3
	if after > baseline+slack {
		t.Fatalf("goroutine count after cancellation = %d, baseline = %d (delta %d exceeds slack %d): possible goroutine leak",
			after, baseline, after-baseline, slack)
	}
}

// goroutineCountSettled polls runtime.NumGoroutine() briefly to let
// recently-finished background goroutines actually exit (GC/scheduler
// timing) before returning a stable reading, reducing test flakiness.
func goroutineCountSettled(t *testing.T) int {
	t.Helper()

	runtime.Gosched()
	last := runtime.NumGoroutine()
	for i := 0; i < 20; i++ {
		time.Sleep(10 * time.Millisecond)
		runtime.GC()
		runtime.Gosched()
		current := runtime.NumGoroutine()
		if current == last {
			return current
		}
		last = current
	}
	return last
}

// TestSend_FullAccept proves that when every recipient is accepted by the
// server, Client.Send returns a non-error SendResult listing every recipient
// in Accepted and an empty Rejected map.
func TestSend_FullAccept(t *testing.T) {
	srv := newFakeSMTPServer(t)
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	cfg := testSMTPConfig(srv.Addr())
	msg := OutgoingMessage{
		From:     "sender@example.com",
		To:       []string{"alice@example.com", "bob@example.com"},
		Subject:  "Full accept",
		TextBody: "hello everyone",
	}

	client := &Client{}
	result, err := client.Send(ctx, cfg, msg)
	if err != nil {
		t.Fatalf("Send() error = %v, want nil", err)
	}

	if len(result.Rejected) != 0 {
		t.Errorf("Rejected = %v, want empty", result.Rejected)
	}

	wantAccepted := map[string]bool{"alice@example.com": true, "bob@example.com": true}
	if len(result.Accepted) != len(wantAccepted) {
		t.Fatalf("Accepted = %v, want exactly %v", result.Accepted, wantAccepted)
	}
	for _, addr := range result.Accepted {
		if !wantAccepted[addr] {
			t.Errorf("Accepted contains unexpected address %q", addr)
		}
	}
}

// TestSend_WithoutUsernameNeverSignsIn proves a config without a username
// sends without AUTH, whatever Secret holds: how Eigenpost's own mail goes
// through a server that takes it from the webmail's address alone.
func TestSend_WithoutUsernameNeverSignsIn(t *testing.T) {
	srv := newFakeSMTPServer(t, withoutAuth(), withRejectAuth())
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	cfg := testSMTPConfig(srv.Addr())
	cfg.Username = ""
	cfg.Secret = "left-over-secret"
	msg := OutgoingMessage{From: "no-reply@example.com", To: []string{"alice@example.com"}, Subject: "No sign-in", TextBody: "hello"}
	result, err := (&Client{}).Send(ctx, cfg, msg)
	if err != nil {
		t.Fatalf("Send() error = %v, want nil", err)
	}
	if len(result.Accepted) != 1 || srv.authCount() != 0 || srv.completedMessages() != 1 {
		t.Errorf("accepted %v, AUTH %d times, %d messages", result.Accepted, srv.authCount(), srv.completedMessages())
	}
}

// TestSend_PartialRejection proves that when some (but not all) recipients
// are rejected by the server (via withRecipientOutcome), Client.Send returns
// a non-error SendResult with both a non-empty Accepted and a non-empty
// Rejected — a partial failure is not itself a Go error.
func TestSend_PartialRejection(t *testing.T) {
	const rejectReason = "550 no such user"
	srv := newFakeSMTPServer(t, withRecipientOutcome(map[string]string{
		"rejected@example.com": rejectReason,
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	cfg := testSMTPConfig(srv.Addr())
	msg := OutgoingMessage{
		From:     "sender@example.com",
		To:       []string{"accepted@example.com", "rejected@example.com"},
		Subject:  "Partial rejection",
		TextBody: "hello",
	}

	client := &Client{}
	result, err := client.Send(ctx, cfg, msg)
	if err != nil {
		t.Fatalf("Send() error = %v, want nil (partial rejection is not an error)", err)
	}

	if len(result.Accepted) != 1 || result.Accepted[0] != "accepted@example.com" {
		t.Errorf("Accepted = %v, want [accepted@example.com]", result.Accepted)
	}
	if len(result.Rejected) != 1 {
		t.Fatalf("Rejected = %v, want exactly one entry", result.Rejected)
	}
	reason, ok := result.Rejected["rejected@example.com"]
	if !ok {
		t.Fatalf("Rejected = %v, want an entry for rejected@example.com", result.Rejected)
	}
	if !strings.Contains(reason, "no such user") {
		t.Errorf("Rejected[rejected@example.com] = %q, want it to contain the server-reported reason %q", reason, rejectReason)
	}
}

// TestSend_AllRejected proves that when every recipient is rejected,
// Client.Send returns a *SendRejected error (verifiable via errors.As)
// carrying the per-recipient rejection detail, rather than a non-error
// SendResult.
func TestSend_AllRejected(t *testing.T) {
	srv := newFakeSMTPServer(t, withRecipientOutcome(map[string]string{
		"bad1@example.com": "550 no such user",
		"bad2@example.com": "550 mailbox unavailable",
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	cfg := testSMTPConfig(srv.Addr())
	msg := OutgoingMessage{
		From:     "sender@example.com",
		To:       []string{"bad1@example.com", "bad2@example.com"},
		Subject:  "All rejected",
		TextBody: "hello",
	}

	client := &Client{}
	_, err := client.Send(ctx, cfg, msg)
	if err == nil {
		t.Fatalf("Send() error = nil, want a *SendRejected error")
	}

	var rejected *SendRejected
	if !errors.As(err, &rejected) {
		t.Fatalf("Send() error = %v, want errors.As match for *SendRejected", err)
	}
	if len(rejected.Rejected) != 2 {
		t.Errorf("SendRejected.Rejected = %v, want two entries (one per rejected recipient)", rejected.Rejected)
	}
}

// testSMTPConfig builds an SMTPConfig pointed at addr with plaintext
// (imap.TLSModeNone) transport, matching what fakeSMTPServer speaks
// (AllowInsecureAuth is set so PLAIN AUTH is permitted without TLS).
func testSMTPConfig(addr string) SMTPConfig {
	hostStr, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		// Not host:port shaped (e.g. "127.0.0.1:1" style addresses always
		// are, so this really shouldn't happen); fall back to treating the
		// whole string as host with a clearly-unreachable port.
		return SMTPConfig{
			AccountID: "test-account",
			Host:      addr,
			Port:      1,
			TLSMode:   imap.TLSModeNone,
			Username:  "user",
			Secret:    "pass",
		}
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		port = 1
	}
	return SMTPConfig{
		AccountID: "test-account",
		Host:      hostStr,
		Port:      port,
		TLSMode:   imap.TLSModeNone,
		Username:  "user",
		Secret:    "pass",
	}
}

// TestSend_InvalidAttachmentRejectedBeforeMailFrom proves an attachment
// whose base64 content is invalid fails the send as an invalid message
// before any SMTP command is issued: the server never sees MAIL FROM, so
// nothing can be delivered.
func TestSend_InvalidAttachmentRejectedBeforeMailFrom(t *testing.T) {
	tests := []struct {
		name    string
		content func() io.Reader
	}{
		{
			name: "invalid base64",
			content: func() io.Reader {
				valid := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte("a"), 64*1024))
				return base64.NewDecoder(base64.StdEncoding, strings.NewReader(valid+"!!!!"))
			},
		},
		{
			name: "reader fails after 64 KiB",
			content: func() io.Reader {
				return io.MultiReader(bytes.NewReader(bytes.Repeat([]byte("a"), 64*1024)), iotest.ErrReader(errors.New("read failed")))
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := newFakeSMTPServer(t)
			defer srv.Close()

			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()

			msg := OutgoingMessage{
				From:     "alice@example.com",
				To:       []string{"bob@example.com"},
				Subject:  "Bad attachment",
				TextBody: "see attached",
				Attachments: []Attachment{
					{Filename: "a.bin", MIMEType: "application/octet-stream", Content: tt.content()},
				},
			}

			_, err := (&Client{}).Send(ctx, testSMTPConfig(srv.Addr()), msg)
			var invalid *ErrInvalidMessage
			if !errors.As(err, &invalid) {
				t.Errorf("Send() error = %v, want *ErrInvalidMessage", err)
			}
			if n := srv.mailCount(); n != 0 {
				t.Errorf("server saw %d MAIL command(s), want 0", n)
			}
			if n := srv.completedMessages(); n != 0 {
				t.Errorf("server accepted %d message(s), want 0", n)
			}
		})
	}
}

// TestComposeMIME_OverCapFails proves composing stops with
// ErrMessageTooLarge once the bounded buffer's cap is reached, so a message
// over maxMessageBytes is never held whole. It uses a small cap through the
// same writer path; a real 35 MiB compose is too slow for the unit suite.
func TestComposeMIME_OverCapFails(t *testing.T) {
	msg := OutgoingMessage{
		From:     "alice@example.com",
		To:       []string{"bob@example.com"},
		TextBody: "big",
		Attachments: []Attachment{
			{Filename: "big.bin", Content: io.LimitReader(zeroReader{}, 64*1024)},
		},
	}

	out := &boundedBuffer{max: 16 * 1024}
	err := writeMessage(out, buildHeader(msg, recipientLists{}, false), msg)
	if !errors.Is(err, ErrMessageTooLarge) {
		t.Fatalf("writeMessage() error = %v, want ErrMessageTooLarge", err)
	}
	if out.buf.Len() > out.max {
		t.Fatalf("buffer holds %d bytes, cap %d", out.buf.Len(), out.max)
	}
	if got := maxMessageBytes.Load(); got != 35<<20 {
		t.Fatalf("maxMessageBytes = %d, want 35 MiB (the compose request cap)", got)
	}
}

// TestSend_OverCapIsTooLarge covers the 413 path end to end through the
// package API: an attachment that composes past maxMessageBytes fails Send
// with an *ErrInvalidMessage wrapping ErrMessageTooLarge (which the API
// maps to 413 payload_too_large), before any SMTP command.
func TestSend_OverCapIsTooLarge(t *testing.T) {
	big := func() OutgoingMessage {
		return OutgoingMessage{
			From:     "alice@example.com",
			To:       []string{"bob@example.com"},
			TextBody: "big",
			// 8 KiB raw is about 11 KiB as base64, over the lowered cap.
			Attachments: []Attachment{{Filename: "big.bin", Content: io.LimitReader(zeroReader{}, 8<<10)}},
		}
	}

	defer SetMaxMessageBytesForTest(4 << 10)()
	srv := newFakeSMTPServer(t)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	_, err := (&Client{}).Send(ctx, testSMTPConfig(srv.Addr()), big())
	var invalid *ErrInvalidMessage
	if !errors.As(err, &invalid) || !errors.Is(err, ErrMessageTooLarge) {
		t.Fatalf("Send() error = %v, want *ErrInvalidMessage wrapping ErrMessageTooLarge", err)
	}
	if n := srv.mailCount(); n != 0 {
		t.Errorf("server saw %d MAIL command(s), want 0", n)
	}
}

// TestComposeStored_OverCapFails: drafts and Sent copies are bounded like
// a delivered message, with the same small-cap writer path as
// TestComposeMIME_OverCapFails (the real 35 MiB case runs end to end in
// internal/api TestSaveDraftHandler_ComposedOverCap).
func TestComposeStored_OverCapFails(t *testing.T) {
	msg := OutgoingMessage{
		TextBody:    "big",
		Attachments: []Attachment{{Filename: "big.bin", Content: io.LimitReader(zeroReader{}, 64*1024)}},
	}
	out := &boundedBuffer{max: 16 * 1024}
	if err := writeMessage(out, buildHeader(msg, recipientLists{}, true), msg); !errors.Is(err, ErrMessageTooLarge) {
		t.Fatalf("writeMessage() error = %v, want ErrMessageTooLarge", err)
	}
}

type zeroReader struct{}

// TestMaxMessageBytes_Production pins the production cap at the 35 MiB of
// the compose request cap, and SetMaxMessageBytesForTest's restore.
func TestMaxMessageBytes_Production(t *testing.T) {
	restore := SetMaxMessageBytesForTest(1)
	restore()
	if got := maxMessageBytes.Load(); got != 35<<20 || defaultMaxMessageBytes != 35<<20 {
		t.Fatalf("maxMessageBytes = %d (default %d), want 35 MiB", got, defaultMaxMessageBytes)
	}
}

func (zeroReader) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}

// TestSendData_WriteFailureNeverEndsData proves that when writing the
// message fails partway through DATA, the connection is dropped without the
// terminating ".", so the server never accepts a truncated message.
func TestSendData_WriteFailureNeverEndsData(t *testing.T) {
	srv := newFakeSMTPServer(t)
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	cl, err := connect(ctx, testSMTPConfig(srv.Addr()))
	if err != nil {
		t.Fatalf("connect() error = %v", err)
	}
	defer cl.Close()

	if err := cl.Mail("alice@example.com", nil); err != nil {
		t.Fatalf("Mail() error = %v", err)
	}
	if err := cl.Rcpt("bob@example.com", nil); err != nil {
		t.Fatalf("Rcpt() error = %v", err)
	}

	// More than the client's write buffer, so part of the body really
	// reaches the server before the failure.
	body := io.MultiReader(
		strings.NewReader("Subject: partial\r\n\r\n"),
		bytes.NewReader(bytes.Repeat([]byte("line of body text\r\n"), 4096)),
		iotest.ErrReader(errors.New("write failed")),
	)
	if err := sendData(ctx, cl, body); err == nil {
		t.Fatalf("sendData() error = nil, want the write error")
	}

	select {
	case <-srv.dataEnded:
	case <-time.After(5 * time.Second):
		t.Fatalf("server DATA handler did not finish after the client failed")
	}
	if n := srv.completedMessages(); n != 0 {
		t.Fatalf("server accepted %d message(s) after a failed DATA, want 0", n)
	}
}

// TestSend_RejectedRecipientLeavesNoGoroutine proves an early return after
// RCPT TO leaves no goroutine behind (an earlier pipe writer stayed blocked
// forever holding the composed message).
func TestSend_RejectedRecipientLeavesNoGoroutine(t *testing.T) {
	baseline := goroutineCountSettled(t)

	func() {
		srv := newFakeSMTPServer(t, withRecipientOutcome(map[string]string{
			"bob@example.com": "no such user",
		}))
		defer srv.Close()

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		msg := OutgoingMessage{
			From:     "alice@example.com",
			To:       []string{"bob@example.com"},
			TextBody: "hello",
			Attachments: []Attachment{
				{Filename: "a.txt", Content: strings.NewReader(strings.Repeat("x", 256*1024))},
			},
		}
		_, err := (&Client{}).Send(ctx, testSMTPConfig(srv.Addr()), msg)
		var rejected *SendRejected
		if !errors.As(err, &rejected) {
			t.Fatalf("Send() error = %v, want *SendRejected", err)
		}
	}()

	deadline := time.Now().Add(2 * time.Second)
	after := goroutineCountSettled(t)
	for after > baseline && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
		after = goroutineCountSettled(t)
	}
	if after > baseline {
		t.Fatalf("goroutines after Send = %d, baseline = %d: %d leaked", after, baseline, after-baseline)
	}
}

// silentServer accepts TCP connections and never writes a byte: the
// "accepts and goes silent" server. Connections are closed at cleanup.
func silentServer(t *testing.T) string {
	t.Helper()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}

	var mu sync.Mutex
	var conns []net.Conn
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			conns = append(conns, c)
			mu.Unlock()
		}
	}()

	t.Cleanup(func() {
		if err := ln.Close(); err != nil {
			t.Errorf("close listener: %v", err)
		}
		<-done
		mu.Lock()
		defer mu.Unlock()
		for _, c := range conns {
			if err := c.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
				t.Errorf("close conn: %v", err)
			}
		}
	})
	return ln.Addr().String()
}

// TestSend_SilentServerFailsWithinHandshakeDeadline proves dial, greeting
// and STARTTLS are bounded by handshakeTimeout even when ctx has no
// deadline.
func TestSend_SilentServerFailsWithinHandshakeDeadline(t *testing.T) {
	old := handshakeTimeout
	handshakeTimeout = 200 * time.Millisecond
	t.Cleanup(func() { handshakeTimeout = old })

	for _, mode := range []imap.TLSMode{imap.TLSModeNone, imap.TLSModeStartTLS, imap.TLSModeTLS} {
		t.Run(string(mode), func(t *testing.T) {
			cfg := testSMTPConfig(silentServer(t))
			cfg.TLSMode = mode

			msg := OutgoingMessage{
				From:     "alice@example.com",
				To:       []string{"bob@example.com"},
				TextBody: "hello",
			}

			errc := make(chan error, 1)
			start := time.Now()
			go func() {
				_, err := (&Client{}).Send(context.Background(), cfg, msg)
				errc <- err
			}()

			select {
			case err := <-errc:
				var unavailable *ErrUnavailable
				if !errors.As(err, &unavailable) {
					t.Fatalf("Send() error = %v, want *ErrUnavailable", err)
				}
				if elapsed := time.Since(start); elapsed > 2*time.Second {
					t.Fatalf("Send() took %v, want about the handshake deadline", elapsed)
				}
			case <-time.After(3 * time.Second):
				t.Fatalf("Send() still blocked after 3s against a silent server")
			}
		})
	}
}

// TestSend_SilentAuthFailsWithinHandshakeDeadline proves AUTH is inside the
// handshake deadline: a server that answers EHLO but never answers AUTH
// makes Send fail with *ErrUnavailable even when ctx has no deadline.
func TestSend_SilentAuthFailsWithinHandshakeDeadline(t *testing.T) {
	old := handshakeTimeout
	handshakeTimeout = 200 * time.Millisecond
	t.Cleanup(func() { handshakeTimeout = old })

	srv := newFakeSMTPServer(t, withHangCommand("AUTH"))
	t.Cleanup(srv.Close)

	msg := OutgoingMessage{
		From:     "alice@example.com",
		To:       []string{"bob@example.com"},
		TextBody: "hello",
	}

	errc := make(chan error, 1)
	start := time.Now()
	go func() {
		_, err := (&Client{}).Send(context.Background(), testSMTPConfig(srv.Addr()), msg)
		errc <- err
	}()

	select {
	case err := <-errc:
		var unavailable *ErrUnavailable
		if !errors.As(err, &unavailable) {
			t.Fatalf("Send() error = %v, want *ErrUnavailable", err)
		}
		var reauth *ErrReauthRequired
		if errors.As(err, &reauth) {
			t.Fatalf("Send() error = %v, misclassified the deadline as ErrReauthRequired", err)
		}
		if elapsed := time.Since(start); elapsed > 2*time.Second {
			t.Fatalf("Send() took %v, want about the handshake deadline", elapsed)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("Send() still blocked after 3s against a server silent on AUTH")
	}
}
