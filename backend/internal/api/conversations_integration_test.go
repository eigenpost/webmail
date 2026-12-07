//go:build integration

package api

// Integration test for the conversation routes against
// Greenmail (backend/compose.test.yaml), whose HEADER.FIELDS answers
// nothing and whose ENVELOPE lacks In-Reply-To, so this also covers the
// whole-header fallback on the real server. Like internal/imap's suite it
// needs EIGENPOST_TEST_IMAP_HOST/_PORT/_USER/_PASS and skips without them.

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"github.com/eigenpost/webmail/backend/internal/auth"
	imapengine "github.com/eigenpost/webmail/backend/internal/imap"
)

func TestConversations_Integration_Greenmail(t *testing.T) {
	host, portStr := os.Getenv("EIGENPOST_TEST_IMAP_HOST"), os.Getenv("EIGENPOST_TEST_IMAP_PORT")
	user, pass := os.Getenv("EIGENPOST_TEST_IMAP_USER"), os.Getenv("EIGENPOST_TEST_IMAP_PASS")
	if host == "" || portStr == "" || user == "" || pass == "" {
		t.Skip("set EIGENPOST_TEST_IMAP_HOST/_PORT/_USER/_PASS to run integration tests against a real IMAP server")
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		t.Fatalf("invalid EIGENPOST_TEST_IMAP_PORT %q: %v", portStr, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	c, err := imapclient.DialInsecure(net.JoinHostPort(host, portStr), nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() {
		if err := c.Close(); err != nil {
			t.Logf("close: %v", err)
		}
	})
	if err := c.Login(user, pass).Wait(); err != nil {
		t.Fatalf("login: %v", err)
	}
	ensureFolder(t, c, "Sent")

	// One run's ids and subjects; dates a day ahead so the rows lead INBOX.
	token := strconv.FormatInt(time.Now().UnixNano(), 36)
	base := time.Now().Add(24 * time.Hour).Truncate(time.Second).UTC()
	id := func(n string) string { return n + "-" + token + "@example.org" }
	type msg struct {
		folder, from, subject, id, inReplyTo, refs string
		minutes                                    int
	}
	thread := []msg{
		{"INBOX", "Bob <bob@example.org>", "Plan " + token, id("t1"), "", "", 0},
		{"INBOX", "Carol <carol@example.net>", "Re: Plan " + token, id("t2"), id("t1"), "<" + id("t1") + ">", 10},
		{"Sent", "test@localhost", "Re: Plan " + token, id("t3"), id("t2"), "<" + id("t1") + "> <" + id("t2") + ">", 20},
		{"INBOX", "Bob <bob@example.org>", "Re: Plan " + token, id("t4"), id("t3"), "<" + id("t1") + "> <" + id("t2") + "> <" + id("t3") + ">", 30},
	}
	unrelated := []msg{
		{"INBOX", "bob@example.org", "Invoice " + token, id("i1"), "", "", 5},
		{"INBOX", "bob@example.org", "Invoice " + token, id("i2"), "", "", 6},
	}
	for _, m := range append(append([]msg{}, thread...), unrelated...) {
		var h strings.Builder
		fmt.Fprintf(&h, "From: %s\r\nTo: test@localhost\r\nSubject: %s\r\nDate: %s\r\nMessage-ID: <%s>\r\n",
			m.from, m.subject, base.Add(time.Duration(m.minutes)*time.Minute).Format(time.RFC1123Z), m.id)
		if m.inReplyTo != "" {
			fmt.Fprintf(&h, "In-Reply-To: <%s>\r\n", m.inReplyTo)
		}
		if m.refs != "" {
			fmt.Fprintf(&h, "References: %s\r\n", m.refs)
		}
		h.WriteString("Content-Type: text/plain\r\n\r\nhello\r\n")
		appendRaw(t, c, m.folder, h.String())
	}

	resolve := func(ctx context.Context, accountID string) (imapengine.Engine, error) {
		s := &imapengine.Session{}
		if err := s.Connect(ctx, imapengine.SessionConfig{AccountID: accountID, Host: host, Port: port, TLSMode: imapengine.TLSModeNone, Username: user, Secret: pass}); err != nil {
			return nil, err
		}
		return s, nil
	}
	svc := &fakeAuthService{ListAccountsFunc: ownedAccounts}
	signIn := "test@localhost"
	h := withUser(auth.User{ID: "user-1", SignInAddress: &signIn}, NewConversationHandlers(svc, resolve, NewConversationIndexes()))
	get := func(path string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequestWithContext(ctx, http.MethodGet, path, nil))
		return rec
	}

	// Walk INBOX's pages for this run's rows.
	var mine []convRowJSON
	before := ""
	for page := 0; page < 20; page++ {
		q := "limit=100"
		if before != "" {
			q += "&before=" + url.QueryEscape(before)
		}
		got := decodeOK[convListJSON](t, get(listPath("acct1", "INBOX", q)))
		for _, r := range got.Conversations {
			if strings.HasSuffix(r.Latest.Envelope.Subject, token) {
				mine = append(mine, r)
			}
		}
		if got.NextBefore == nil {
			break
		}
		before = *got.NextBefore
	}

	var threadRow *convRowJSON
	invoices := 0
	for i, r := range mine {
		switch {
		case strings.HasPrefix(r.Latest.Envelope.Subject, "Invoice"):
			invoices++
			if r.Count != 1 {
				t.Errorf("Invoice row count = %d, want 1", r.Count)
			}
		default:
			if threadRow != nil {
				t.Errorf("thread split over more than one row: %v", rowSummary(mine))
			}
			threadRow = &mine[i]
		}
	}
	if invoices != 2 {
		t.Errorf("Invoice rows = %d, want 2 (same subject, unrelated)", invoices)
	}
	if threadRow == nil {
		t.Fatalf("no thread row among %v", rowSummary(mine))
	}
	if threadRow.Count != 4 {
		t.Fatalf("thread row = %v count %d, want 4 members", refs(threadRow.Members), threadRow.Count)
	}
	if folders := memberFolders(threadRow.Members); folders != "INBOX,INBOX,Sent,INBOX" {
		t.Errorf("thread members by folder = %s, want INBOX,INBOX,Sent,INBOX (oldest first)", folders)
	}

	conv := decodeOK[convJSON](t, get(convPath("acct1", "INBOX", threadRow.Latest.UID, "v="+strconv.FormatUint(uint64(threadRow.Members[0].UIDValidity), 10))))
	if len(conv.Members) != 4 {
		t.Fatalf("conversation = %+v, want 4 members", conv.Members)
	}
	for i, m := range conv.Members {
		if want := "<" + thread[i].id + ">"; m.MessageID != want || m.Folder != thread[i].folder {
			t.Errorf("member %d = %s %s, want %s %s", i, m.Folder, m.MessageID, thread[i].folder, want)
		}
	}
	if conv.Members[3].InReplyTo != "<"+id("t3")+">" {
		t.Errorf("last member inReplyTo = %q, want the Sent reply's id", conv.Members[3].InReplyTo)
	}
}

func memberFolders(members []memberRef) string {
	out := make([]string, 0, len(members))
	for _, m := range members {
		out = append(out, m.Folder)
	}
	return strings.Join(out, ",")
}

// ensureFolder creates name unless it exists (another test may create it
// meanwhile, so a failed CREATE is checked against a fresh LIST).
func ensureFolder(t *testing.T, c *imapclient.Client, name string) {
	t.Helper()
	exists := func() bool {
		boxes, err := c.List("", name, nil).Collect()
		if err != nil {
			t.Fatalf("list %q: %v", name, err)
		}
		return len(boxes) > 0
	}
	if exists() {
		return
	}
	if err := c.Create(name, nil).Wait(); err != nil && !exists() {
		t.Fatalf("create %q: %v", name, err)
	}
}

func appendRaw(t *testing.T, c *imapclient.Client, folder, raw string) {
	t.Helper()
	cmd := c.Append(folder, int64(len(raw)), &imap.AppendOptions{Flags: []imap.Flag{imap.FlagSeen}})
	if _, err := cmd.Write([]byte(raw)); err != nil {
		t.Fatalf("append %q: write: %v", folder, err)
	}
	if err := cmd.Close(); err != nil {
		t.Fatalf("append %q: close: %v", folder, err)
	}
	if _, err := cmd.Wait(); err != nil {
		t.Fatalf("append %q: %v", folder, err)
	}
}
