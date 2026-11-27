package smtp

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"testing"
	"time"
)

// rawFixture is a stored message as it would come back from the mail
// server: CRLF lines, a body line starting with "." (which SMTP must
// dot-stuff and the server unstuff), and 8-bit text.
var rawFixture = []byte("From: alice@example.com\r\n" +
	"To: bob@example.com\r\n" +
	"Subject: Later\r\n" +
	"Date: Mon, 02 Jan 2006 15:04:05 +0000\r\n" +
	"Message-Id: <later@example.com>\r\n" +
	"MIME-Version: 1.0\r\n" +
	"Content-Type: text/plain; charset=utf-8\r\n" +
	"Content-Transfer-Encoding: 8bit\r\n" +
	"\r\n" +
	"First line\r\n" +
	".leading dot\r\n" +
	"Grüße\r\n")

func TestSendRaw_DeliversBytesUnchanged(t *testing.T) {
	srv := newFakeSMTPServer(t)
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	rcpts := []string{"bob@example.com", "carol@example.org", "hidden@example.net"}
	if err := (&Client{}).SendRaw(ctx, testSMTPConfig(srv.Addr()), "alice@example.com", rcpts, rawFixture); err != nil {
		t.Fatalf("SendRaw() error = %v, want nil", err)
	}

	if got := srv.data(); !bytes.Equal(got, rawFixture) {
		t.Errorf("delivered bytes differ\n got: %q\nwant: %q", got, rawFixture)
	}
	from, gotRcpts := srv.envelope()
	if from != "alice@example.com" {
		t.Errorf("MAIL FROM = %q, want alice@example.com", from)
	}
	if !slices.Equal(gotRcpts, rcpts) {
		t.Errorf("RCPT TO = %v, want %v", gotRcpts, rcpts)
	}
}

func TestSendRaw_PartialRejectionIsDelivered(t *testing.T) {
	srv := newFakeSMTPServer(t, withRecipientOutcome(map[string]string{"gone@example.org": "no such user"}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	err := (&Client{}).SendRaw(ctx, testSMTPConfig(srv.Addr()), "alice@example.com",
		[]string{"bob@example.com", "gone@example.org"}, rawFixture)
	if err != nil {
		t.Fatalf("SendRaw() error = %v, want nil", err)
	}
	if srv.completedMessages() != 1 {
		t.Errorf("completed messages = %d, want 1", srv.completedMessages())
	}
}

func TestSendRaw_Errors(t *testing.T) {
	tests := []struct {
		name  string
		opts  []fakeServerOption
		down  bool
		from  string
		rcpts []string
		raw   []byte
		check func(error) bool
	}{
		{
			name:  "all recipients rejected",
			opts:  []fakeServerOption{withRecipientOutcome(map[string]string{"bob@example.com": "no such user"})},
			from:  "alice@example.com",
			rcpts: []string{"bob@example.com"},
			raw:   rawFixture,
			check: func(err error) bool { var e *SendRejected; return errors.As(err, &e) },
		},
		{
			name:  "auth refused",
			opts:  []fakeServerOption{withRejectAuth()},
			from:  "alice@example.com",
			rcpts: []string{"bob@example.com"},
			raw:   rawFixture,
			check: func(err error) bool { var e *ErrReauthRequired; return errors.As(err, &e) },
		},
		{
			name:  "server unreachable",
			down:  true,
			from:  "alice@example.com",
			rcpts: []string{"bob@example.com"},
			raw:   rawFixture,
			check: func(err error) bool { var e *ErrUnavailable; return errors.As(err, &e) },
		},
		{
			name:  "no recipients",
			from:  "alice@example.com",
			raw:   rawFixture,
			check: func(err error) bool { var e *ErrInvalidMessage; return errors.As(err, &e) },
		},
		{
			name:  "no sender",
			rcpts: []string{"bob@example.com"},
			raw:   rawFixture,
			check: func(err error) bool { var e *ErrInvalidMessage; return errors.As(err, &e) },
		},
		{
			name:  "empty message",
			from:  "alice@example.com",
			rcpts: []string{"bob@example.com"},
			check: func(err error) bool { var e *ErrInvalidMessage; return errors.As(err, &e) },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := newFakeSMTPServer(t, tt.opts...)
			defer srv.Close()
			if tt.down {
				srv.Close()
			}

			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()

			err := (&Client{}).SendRaw(ctx, testSMTPConfig(srv.Addr()), tt.from, tt.rcpts, tt.raw)
			if err == nil || !tt.check(err) {
				t.Fatalf("SendRaw() error = %v (%T), wrong type", err, err)
			}
			if !tt.down && srv.completedMessages() != 0 {
				t.Errorf("completed messages = %d, want 0", srv.completedMessages())
			}
		})
	}
}

func TestSendRaw_Canceled(t *testing.T) {
	srv := newFakeSMTPServer(t, withHangCommand("DATA"))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()

	err := (&Client{}).SendRaw(ctx, testSMTPConfig(srv.Addr()), "alice@example.com", []string{"bob@example.com"}, rawFixture)
	if !isCtxErr(err) {
		t.Fatalf("SendRaw() error = %v, want a context error", err)
	}
}
