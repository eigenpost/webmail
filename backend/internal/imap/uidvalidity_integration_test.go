//go:build integration

package imap

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2/imapclient"
)

// TestEngine_Integration_RecreatedFolderRefusesStaleUIDValidity: connection
// 1 has folder X selected; connection 2 deletes X, recreates it and appends
// a message, so X's UIDs restart under a new UIDVALIDITY. A flag change on
// connection 1 carrying the old UIDVALIDITY must fail with
// ErrUIDValidityChanged and change nothing, even though connection 1 still
// has X selected from before (specs/012 research.md R4 "Freshness").
func TestEngine_Integration_RecreatedFolderRefusesStaleUIDValidity(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	s1 := connectIntegrationSession(ctx, t)
	s2 := connectIntegrationSession(ctx, t)

	folder := fmt.Sprintf("imapio-uidvalidity-%d", time.Now().UnixNano())
	raw := func(s *Session, what string, fn func(c *imapclient.Client) error) {
		t.Helper()
		if err := s.runCommand(ctx, fn); err != nil {
			t.Fatalf("%s %q: %v", what, folder, err)
		}
	}
	raw(s2, "create", func(c *imapclient.Client) error { return c.Create(folder, nil).Wait() })
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cleanupCancel()
		if err := s2.runCommand(cleanupCtx, func(c *imapclient.Client) error { return c.Delete(folder).Wait() }); err != nil {
			t.Errorf("cleanup: delete %q: %v", folder, err)
		}
	})

	message := func(subject string) []byte {
		return []byte(fmt.Sprintf(
			"From: alice@example.com\r\nTo: bob@example.com\r\nSubject: %s\r\nDate: %s\r\n\r\nhello\r\n",
			subject, time.Now().UTC().Format(time.RFC1123Z),
		))
	}
	appendMessage(ctx, t, s2, folder, message("before"))

	// Connection 1 selects X and reads its UIDs under the old UIDVALIDITY.
	before, oldValidity, err := s1.ListMessages(ctx, folder, FetchWindow{Limit: 10})
	if err != nil {
		t.Fatalf("connection 1: ListMessages(%q) error = %v", folder, err)
	}
	if len(before) != 1 {
		t.Fatalf("connection 1: ListMessages(%q) = %d messages, want 1", folder, len(before))
	}
	uid := before[0].UID

	// Connection 2 recreates X. Servers that derive UIDVALIDITY from the
	// creation time in seconds (Greenmail does) would hand the recreated
	// folder the same value within the same second.
	time.Sleep(1100 * time.Millisecond)
	raw(s2, "delete", func(c *imapclient.Client) error { return c.Delete(folder).Wait() })
	raw(s2, "recreate", func(c *imapclient.Client) error { return c.Create(folder, nil).Wait() })
	appendMessage(ctx, t, s2, folder, message("after"))

	after, newValidity, err := s2.ListMessages(ctx, folder, FetchWindow{Limit: 10})
	if err != nil {
		t.Fatalf("connection 2: ListMessages(%q) error = %v", folder, err)
	}
	if newValidity == oldValidity {
		t.Skipf("server kept UIDVALIDITY %d across delete and recreate; nothing to detect", oldValidity)
	}

	err = s1.SetFlags(ctx, folder, uid, oldValidity, []string{`\Flagged`}, nil)
	var changed *ErrUIDValidityChanged
	if !errors.As(err, &changed) {
		t.Fatalf("connection 1: SetFlags(uidValidity %d) error = %v, want *ErrUIDValidityChanged (folder now %d)", oldValidity, err, newValidity)
	}
	if changed.Want != oldValidity || changed.Got != newValidity {
		t.Errorf("ErrUIDValidityChanged = %+v, want Want %d, Got %d", *changed, oldValidity, newValidity)
	}

	s2.ResetSelection()
	now, _, err := s2.ListMessages(ctx, folder, FetchWindow{Limit: 10})
	if err != nil {
		t.Fatalf("connection 2: ListMessages(%q) after the refused action: %v", folder, err)
	}
	if len(now) != len(after) {
		t.Fatalf("folder holds %d messages after the refused action, want %d", len(now), len(after))
	}
	for _, m := range now {
		if containsFold(m.Flags, `\Flagged`) {
			t.Errorf("uid %d flags = %v, want no \\Flagged: the stale action changed the recreated folder", m.UID, m.Flags)
		}
	}
}
