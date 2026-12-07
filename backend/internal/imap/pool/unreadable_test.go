package pool

import (
	"fmt"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/eigenpost/webmail/backend/internal/imap/imaptest"
)

// An answer go-imap cannot decode (an ENVELOPE To with unescaped quotes)
// fails that one request, or is skipped by the message list, but never
// marks the account's server as not answering: later requests go through.
func TestHealth_UnreadableResponseKeepsAccountReachable(t *testing.T) {
	t.Parallel()
	var msgs []imaptest.Message
	for uid := uint32(1); uid <= 5; uid++ {
		m := imaptest.Message{UID: uid, From: []string{"alice@example.com"}, Subject: fmt.Sprintf("m%d", uid), Date: time.Date(2024, 3, 15, int(uid), 0, 0, 0, time.UTC), Body: "Subject: m\r\n\r\nhi\r\n"}
		if uid == 3 {
			m.RawTo = `((NIL NIL ""<ci" "builds.example.com"))`
		}
		msgs = append(msgs, m)
	}
	srv := imaptest.NewServer(t, imaptest.WithFolders([]imaptest.Folder{{Name: "INBOX", Delimiter: "/", UIDValidity: 1, Exists: 5, Messages: msgs}}))
	defer srv.Close()
	p := newTestPool(t, Config{})
	ctx := testCtx(t)
	cfg := sessionConfig(t, srv, "acct-1")

	l := mustLease(t, ctx, p, cfg)
	_, err := l.RecentEnvelopes(ctx, "INBOX", 10)
	if !imap.IsMalformedResponse(err) {
		t.Fatalf("RecentEnvelopes() error = %v, want ErrMalformedResponse", err)
	}
	if err := l.Close(ctx); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	if !p.Reachable(cfg.AccountID) {
		t.Fatal("Reachable() = false after an unreadable answer, want true")
	}

	l = mustLease(t, ctx, p, cfg)
	defer func() {
		if err := l.Close(ctx); err != nil {
			t.Errorf("Close() error = %v", err)
		}
	}()
	page, _, err := l.ListMessages(ctx, "INBOX", imap.FetchWindow{Limit: 10})
	if err != nil {
		t.Fatalf("ListMessages() error = %v", err)
	}
	if len(page) != 4 {
		t.Fatalf("listed %d messages, want the 4 readable ones", len(page))
	}
	if !p.Reachable(cfg.AccountID) {
		t.Fatal("Reachable() = false after listing past an unreadable message, want true")
	}
	if _, _, err := l.ListFolders(ctx); err != nil {
		t.Fatalf("ListFolders() after the unreadable message error = %v", err)
	}
}
