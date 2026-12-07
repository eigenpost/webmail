package imap

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
)

// connectFake connects a fresh Session to srv, failing the test on error.
// The returned ctx is bounded so a hung command fails the test instead of
// hanging it.
func connectFake(t *testing.T, srv *fakeIMAPServer) (*Session, context.Context) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)

	s := &Session{}
	if err := s.Connect(ctx, testSessionConfig(srv.Addr())); err != nil {
		t.Fatalf("Connect() error = %v, want nil", err)
	}
	t.Cleanup(func() { s.Close(context.Background()) })
	return s, ctx
}

// rawTestMessage returns a minimal RFC 5322 message carrying messageID.
func rawTestMessage(messageID, subject string) []byte {
	return []byte("Message-Id: <" + messageID + ">\r\nSubject: " + subject + "\r\nContent-Type: text/plain\r\n\r\nbody\r\n")
}

func draftsFolder(msgs ...fakeMessage) fakeFolder {
	return fakeFolder{
		Name:        "Drafts",
		Delimiter:   "/",
		Attributes:  []string{`\HasNoChildren`, `\Drafts`},
		UIDValidity: 7,
		Messages:    msgs,
		RealFetch:   true,
	}
}

var noUIDPlusCaps = []string{"IMAP4rev1", "AUTH=PLAIN", "IDLE", "MOVE"}

// TestAppendMessage covers appendMessage's UID discovery: APPENDUID when
// UIDPLUS is advertised, else a Message-ID
// search that must match exactly one message.
func TestAppendMessage(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		opts      []fakeServerOption
		existing  []fakeMessage
		messageID string
		wantUID   uint32
		wantErr   func(error) bool
		wantCount int
	}{
		{
			name:      "UIDPLUS returns the APPENDUID UID",
			existing:  []fakeMessage{{UID: 4, MessageID: "old@x", Flags: []string{`\Draft`}}},
			messageID: "new@x",
			wantUID:   5,
			wantCount: 2,
		},
		{
			name:      "no UIDPLUS finds the UID by Message-ID",
			opts:      []fakeServerOption{withCapabilities(noUIDPlusCaps)},
			existing:  []fakeMessage{{UID: 4, MessageID: "old@x"}},
			messageID: "new@x",
			wantUID:   5,
			wantCount: 2,
		},
		{
			name:      "no UIDPLUS and the Message-ID matches twice is ErrUIDUnknown",
			opts:      []fakeServerOption{withCapabilities(noUIDPlusCaps)},
			existing:  []fakeMessage{{UID: 4, MessageID: "dup@x"}},
			messageID: "dup@x",
			wantErr: func(err error) bool {
				var e *ErrUIDUnknown
				return errors.As(err, &e)
			},
			wantCount: 2,
		},
		{
			name:      "APPEND refused stores nothing",
			opts:      []fakeServerOption{withAppendFailure()},
			messageID: "new@x",
			wantErr:   func(err error) bool { return err != nil },
			wantCount: 0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			opts := append([]fakeServerOption{withFolders([]fakeFolder{draftsFolder(tt.existing...)})}, tt.opts...)
			srv := newFakeIMAPServer(t, opts...)
			defer srv.Close()
			s, ctx := connectFake(t, srv)

			uid, err := s.appendMessage(ctx, "Drafts", rawTestMessage(tt.messageID, "s"), []imap.Flag{imap.FlagDraft}, tt.messageID)
			if tt.wantErr != nil {
				if !tt.wantErr(err) {
					t.Fatalf("appendMessage() error = %v, did not match expectation", err)
				}
			} else {
				if err != nil {
					t.Fatalf("appendMessage() error = %v, want nil", err)
				}
				if uid != tt.wantUID {
					t.Fatalf("appendMessage() uid = %d, want %d", uid, tt.wantUID)
				}
			}
			if got := len(srv.MessagesIn("Drafts")); got != tt.wantCount {
				t.Fatalf("Drafts holds %d messages, want %d", got, tt.wantCount)
			}
		})
	}
}

func TestAppendMessage_CanceledContext(t *testing.T) {
	t.Parallel()
	srv := newFakeIMAPServer(t, withFolders([]fakeFolder{draftsFolder()}))
	defer srv.Close()
	s, _ := connectFake(t, srv)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.appendMessage(ctx, "Drafts", rawTestMessage("a@x", "s"), nil, "a@x"); !errors.Is(err, context.Canceled) {
		t.Fatalf("appendMessage() error = %v, want context.Canceled", err)
	}
}
