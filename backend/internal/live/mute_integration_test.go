//go:build integration

package live_test

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	goimap "github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/eigenpost/webmail/backend/internal/live"
	"github.com/eigenpost/webmail/backend/internal/mailadmin/moxtest"
)

// Mute on arrival on real servers: a reply to a muted message is marked read
// and muted by the same check the folder watch and the list load run, an
// unrelated arrival is left alone, and the folder says it keeps keywords. On
// the test network's mox, and once on Dovecot, whose SEARCH and PERMANENTFLAGS
// differ from mox's.
func TestMuteOnArrival_Integration(t *testing.T) {
	t.Run("mox", func(t *testing.T) { muteOnArrival(t, moxMailbox(t)) })
	t.Run("dovecot", func(t *testing.T) { muteOnArrival(t, dovecotMailbox(t)) })
}

// moxMailbox is mox's own mailbox, held by this test alone until it ends.
func moxMailbox(t *testing.T) imap.SessionConfig {
	t.Helper()
	user, pass := os.Getenv("EIGENPOST_TEST_MOX_USER"), os.Getenv("EIGENPOST_TEST_MOX_PASS")
	if user == "" || pass == "" {
		t.Skip("set EIGENPOST_TEST_MOX_USER and _PASS to run against mox (backend/compose.test.yaml)")
	}
	server := moxtest.Real(t)
	return imap.SessionConfig{AccountID: "integration-mute-mox", Host: server.Host, Port: server.IMAPPort, TLSMode: imap.TLSModeStartTLS, Username: user, Secret: pass}
}

// dovecotMailbox is Dovecot's test user. Other tests deliver to it at the
// same time; this one only looks at the messages it adds.
func dovecotMailbox(t *testing.T) imap.SessionConfig {
	t.Helper()
	host, port := os.Getenv("EIGENPOST_TEST_SIEVE_HOST"), os.Getenv("EIGENPOST_TEST_DOVECOT_IMAP_PORT")
	user, pass := os.Getenv("EIGENPOST_TEST_SIEVE_USER"), os.Getenv("EIGENPOST_TEST_SIEVE_PASS")
	if host == "" || port == "" || user == "" || pass == "" {
		t.Skip("set EIGENPOST_TEST_SIEVE_HOST/_USER/_PASS and EIGENPOST_TEST_DOVECOT_IMAP_PORT to run against Dovecot (backend/compose.test.yaml)")
	}
	n, err := strconv.Atoi(port)
	if err != nil {
		t.Fatalf("invalid EIGENPOST_TEST_DOVECOT_IMAP_PORT %q: %v", port, err)
	}
	return imap.SessionConfig{AccountID: "integration-mute-dovecot", Host: host, Port: n, TLSMode: imap.TLSModeNone, Username: user, Secret: pass}
}

func muteOnArrival(t *testing.T, cfg imap.SessionConfig) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	s := &imap.Session{}
	if err := s.Connect(ctx, cfg); err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := s.Close(ctx); err != nil {
			t.Errorf("close: %v", err)
		}
	})

	folders, _, err := s.ListFolders(ctx)
	if err != nil {
		t.Fatalf("list folders: %v", err)
	}
	i := slices.IndexFunc(folders, func(f imap.Folder) bool { return strings.EqualFold(f.Name, "INBOX") })
	if i < 0 || !folders[i].Keywords {
		t.Fatalf("INBOX doesn't keep keywords: %+v", folders)
	}

	tag := moxtest.Unique("mute")
	parent := tag + "-parent@example.com"
	add := func(name string, flags []string, headers string) uint32 {
		t.Helper()
		raw := fmt.Sprintf("From: Bob <bob@example.org>\r\nTo: Alice <alice@example.com>\r\nSubject: %s %s\r\nMessage-ID: <%s-%s@example.com>\r\nDate: %s\r\n%sMIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nHello.\r\n",
			tag, name, tag, name, time.Now().UTC().Format(time.RFC1123Z), headers)
		validity, uid, err := s.AppendTo(ctx, "INBOX", flags, []byte(raw))
		if err != nil {
			t.Fatalf("append %s: %v", name, err)
		}
		t.Cleanup(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if err := s.DeleteUID(ctx, "INBOX", uid, validity); err != nil {
				t.Errorf("delete %s: %v", name, err)
			}
		})
		return uid
	}
	validity := func() uint32 {
		t.Helper()
		_, v, err := s.UnseenUIDs(ctx, "INBOX", 0, 1)
		if err != nil {
			t.Fatalf("uidvalidity: %v", err)
		}
		return v
	}

	// The muted conversation's message, read, as muting leaves it.
	add("parent", []string{`\Seen`, imap.KeywordMuted}, "")

	// The folder watch checks from the first UID it hadn't seen.
	muter := live.NewMuter()
	reply := add("reply", nil, fmt.Sprintf("In-Reply-To: <%s>\r\nReferences: <%s>\r\n", parent, parent))
	muted, err := muter.Check(ctx, s, cfg.AccountID, "INBOX", validity(), reply)
	if err != nil {
		t.Fatalf("watch check: %v", err)
	}
	if !slices.Contains(muted, reply) {
		t.Errorf("watch check muted %v, not the reply %d", muted, reply)
	}

	// A list load knows no UID, and starts where the last check ended. A
	// reply further down the conversation names the muted message only in
	// References.
	other := add("other", nil, "In-Reply-To: <"+tag+"-elsewhere@example.net>\r\n")
	deeper := add("deeper", nil, fmt.Sprintf("In-Reply-To: <%s-reply@example.com>\r\nReferences: <%s> <%s-reply@example.com>\r\n", tag, parent, tag))
	muted, err = muter.Check(ctx, s, cfg.AccountID, "INBOX", 0, 0)
	if err != nil {
		t.Fatalf("list load check: %v", err)
	}
	if !slices.Contains(muted, deeper) || slices.Contains(muted, other) {
		t.Errorf("list load check muted %v; want %d and not %d", muted, deeper, other)
	}

	flags := flagsOf(t, cfg, reply, deeper, other)
	for _, uid := range []uint32{reply, deeper} {
		if !hasFlag(flags[uid], `\Seen`) || !hasFlag(flags[uid], imap.KeywordMuted) {
			t.Errorf("reply %d has %v, want \\Seen and %s", uid, flags[uid], imap.KeywordMuted)
		}
	}
	if hasFlag(flags[other], `\Seen`) || hasFlag(flags[other], imap.KeywordMuted) {
		t.Errorf("the unrelated message has %v", flags[other])
	}
}

// flagsOf reads the flags of uids in INBOX over a connection of its own, so
// what the server stored is read rather than what the session remembers.
func flagsOf(t *testing.T, cfg imap.SessionConfig, uids ...uint32) map[uint32][]goimap.Flag {
	t.Helper()
	addr := net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port))
	dial := imapclient.DialInsecure
	if cfg.TLSMode == imap.TLSModeStartTLS {
		dial = imapclient.DialStartTLS
	}
	c, err := dial(addr, nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer func() {
		if err := c.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
			t.Errorf("close: %v", err)
		}
	}()
	if err := c.Login(cfg.Username, cfg.Secret).Wait(); err != nil {
		t.Fatalf("login: %v", err)
	}
	if _, err := c.Select("INBOX", &goimap.SelectOptions{ReadOnly: true}).Wait(); err != nil {
		t.Fatalf("examine: %v", err)
	}
	var set goimap.UIDSet
	for _, uid := range uids {
		set.AddNum(goimap.UID(uid))
	}
	msgs, err := c.Fetch(set, &goimap.FetchOptions{UID: true, Flags: true}).Collect()
	if err != nil {
		t.Fatalf("fetch flags: %v", err)
	}
	out := make(map[uint32][]goimap.Flag, len(msgs))
	for _, m := range msgs {
		out[uint32(m.UID)] = m.Flags
	}
	if len(out) != len(uids) {
		t.Fatalf("flags of %v: found %d", uids, len(out))
	}
	return out
}

// hasFlag compares as IMAP does, ignoring case: mox gives keywords back in
// lower case ($muted), Dovecot as they were stored.
func hasFlag(flags []goimap.Flag, want string) bool {
	return slices.ContainsFunc(flags, func(f goimap.Flag) bool { return strings.EqualFold(string(f), want) })
}
