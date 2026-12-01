//go:build integration

package importer

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/imapio/webmail/backend/internal/contacts"
	"github.com/imapio/webmail/backend/internal/mailadmin"
	"github.com/imapio/webmail/backend/internal/mailadmin/moxtest"
	"github.com/imapio/webmail/backend/internal/mailadmin/stalwarttest"
	"github.com/imapio/webmail/backend/internal/secrets/secretstest"
)

// integrationSource is a real server to copy from, with a mailbox on it and
// a master login for it.
type integrationSource struct {
	endpoint Endpoint
	address  string
	// password is the mailbox's own, for seeding it.
	password string
	login    Login
	// contacts is the CardDAV address, "" when the server has none.
	contacts string
}

// Copies a Stalwart mailbox into the test network's mox as the move from
// production does: a master login of the form <address>%<master>, a run
// stopped part way, a run that finishes, and one that copies nothing.
func TestImport_StalwartToMox_Integration(t *testing.T) {
	st := stalwarttest.Start(t)
	address := st.CreateUser(t, "Source-password-1")
	master, masterPassword := st.CreateImpersonator(t)
	runImport(t, integrationSource{
		endpoint: Endpoint{Host: st.Host, Port: stalwarttest.IMAPPort, TLS: "none"},
		address:  address, password: "Source-password-1",
		login:    Login{Kind: KindMaster, User: master, Password: masterPassword, Form: FormPercent, Mailboxes: []string{address}},
		contacts: "http://" + net.JoinHostPort(st.Host, "8080") + "/dav/card",
	})
}

// The same from Dovecot with a master user, when the test network's Dovecot
// serves IMAP and names one: IMAPIO_TEST_DOVECOT_IMAP_PORT,
// IMAPIO_TEST_DOVECOT_MASTER as user:password, and IMAPIO_TEST_IMPORT_USER,
// a mailbox no other test delivers to, since the copy is checked against
// the source's counts while other packages' tests run.
func TestImport_DovecotToMox_Integration(t *testing.T) {
	host, port := os.Getenv("IMAPIO_TEST_SIEVE_HOST"), os.Getenv("IMAPIO_TEST_DOVECOT_IMAP_PORT")
	user, password, ok := cutEnv("IMAPIO_TEST_DOVECOT_MASTER")
	source := os.Getenv("IMAPIO_TEST_IMPORT_USER")
	if host == "" || port == "" || !ok || source == "" {
		t.Skip("IMAPIO_TEST_SIEVE_HOST, IMAPIO_TEST_DOVECOT_IMAP_PORT, IMAPIO_TEST_DOVECOT_MASTER and IMAPIO_TEST_IMPORT_USER not set")
	}
	n, err := strconv.Atoi(port)
	if err != nil {
		t.Fatal(err)
	}
	address := source + "@example.com"
	for _, form := range []string{FormAsterisk, FormAuthzID} {
		t.Run(form, func(t *testing.T) {
			runImport(t, integrationSource{
				endpoint: Endpoint{Host: host, Port: n, TLS: "none"},
				address:  address, password: os.Getenv("IMAPIO_TEST_SIEVE_PASS"),
				login: Login{Kind: KindMaster, User: user, Password: password, Form: form, Mailboxes: []string{address}},
			})
		})
	}
}

func cutEnv(name string) (string, string, bool) {
	v := os.Getenv(name)
	for i := range v {
		if v[i] == ':' {
			return v[:i], v[i+1:], v[:i] != "" && v[i+1:] != ""
		}
	}
	return "", "", false
}

func runImport(t *testing.T, src integrationSource) {
	server := moxtest.Real(t)
	url := os.Getenv("IMAPIO_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("IMAPIO_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	forget := func() {
		for _, table := range []string{"import_folders", "import_mailboxes", "import_contacts"} {
			if _, err := pool.Exec(context.Background(), "DELETE FROM "+table+" WHERE address = $1", src.address); err != nil {
				t.Error(err)
			}
		}
	}
	forget()
	t.Cleanup(forget)

	admin, err := mailadmin.NewMox(server.AdminURL, server.AdminPassword)
	if err != nil {
		t.Fatal(err)
	}
	ensureDomain(t, admin, "example.com")
	t.Cleanup(func() {
		if err := admin.AccountRemove(context.Background(), src.address); err != nil && !errors.Is(err, mailadmin.ErrNotFound) {
			t.Errorf("remove the copied mailbox: %v", err)
		}
	})

	seed(t, src)
	// A source that outlives the run (Dovecot's) has its earlier runs' mail too.
	want := folderCounts(t, src.endpoint, src.address, src.password)
	cardSaved := false
	if src.contacts != "" {
		book, err := contacts.NewCardDAVBook(ctx, src.contacts, src.address, src.password)
		if err == nil {
			_, err = book.Save(ctx, contacts.New("Carol", []string{"carol@example.net"}, ""))
		}
		// A server that makes no address book until a client asks still lets the mail through.
		cardSaved = err == nil
		if err != nil {
			t.Logf("no card at the source: %v", err)
		}
	}

	store := &Postgres{Pool: pool, Keyring: secretstest.Keyring(t)}
	im := &Importer{Store: store, Bundled: admin, Target: Endpoint{Host: server.Host, Port: server.IMAPPort, TLS: "none"}}
	req, err := Normalize(Request{Source: Source(src.endpoint), Login: src.login, Domain: "example.com", Contacts: src.contacts})
	if err != nil {
		t.Fatal(err)
	}

	// Stopped after the second message.
	stopCtx, stop := context.WithCancel(ctx)
	p, err := im.Mailbox(stopCtx, req, src.address, Hooks{Progress: func(p MailboxProgress) {
		if p.Copied == 2 {
			stop()
		}
	}})
	if !errors.Is(err, context.Canceled) || p.Copied != 2 {
		t.Fatalf("stopped run: %+v, %v", p, err)
	}

	p, err = im.Mailbox(ctx, req, src.address, Hooks{})
	if err != nil {
		t.Fatalf("resumed run: %v", err)
	}
	if p.State != StateDone || p.Password != PasswordReset || p.Copied+p.Skipped != p.Messages || p.Messages < 4 {
		t.Errorf("resumed run = %+v", p)
	}
	password, ok, err := store.ImportPassword(ctx, src.address)
	if err != nil || !ok {
		t.Fatalf("no password kept: %v", err)
	}
	counts := folderCounts(t, Endpoint{Host: server.Host, Port: server.IMAPPort, TLS: "none"}, src.address, password)
	if counts["INBOX"] != want["INBOX"] || counts["Projects"] != want["Projects"] || want["Projects"] == 0 {
		t.Errorf("at mox: %v, at the source: %v", counts, want)
	}
	if cardSaved && (p.Contacts == nil || *p.Contacts != 1) {
		t.Errorf("contacts = %v", p.Contacts)
	}

	again, err := im.Mailbox(ctx, req, src.address, Hooks{})
	if err != nil || again.Copied != 0 || again.Skipped != p.Messages {
		t.Errorf("run over what is there: %+v, %v", again, err)
	}
	if after := folderCounts(t, Endpoint{Host: server.Host, Port: server.IMAPPort, TLS: "none"}, src.address, password); after["INBOX"] != want["INBOX"] {
		t.Errorf("after running again: %v", after)
	}
}

// ensureDomain gives mox domain for this test, removing it after when it
// wasn't there.
func ensureDomain(t *testing.T, admin *mailadmin.Mox, domain string) {
	t.Helper()
	ctx := context.Background()
	if _, err := admin.Domain(ctx, domain); err == nil {
		return
	} else if !errors.Is(err, mailadmin.ErrNotFound) {
		t.Fatal(err)
	}
	postmaster := moxtest.Unique("postmaster")
	if err := admin.DomainAdd(ctx, domain, postmaster, "postmaster"); err != nil {
		t.Fatal(err)
	}
	// Removed as the admin app removes a domain: the postmaster's address,
	// the domain, then its account, which mox keeps for the domain's reports
	// until the domain goes.
	t.Cleanup(func() {
		ctx := context.Background()
		if err := admin.AddressRemove(ctx, "postmaster@"+domain); err != nil {
			t.Errorf("remove postmaster's address: %v", err)
		}
		if err := admin.DomainRemove(ctx, domain); err != nil {
			t.Errorf("remove domain: %v", err)
		}
		if err := admin.AccountRemove(ctx, postmaster); err != nil {
			t.Errorf("remove postmaster: %v", err)
		}
	})
}

func dialIMAP(t *testing.T, ep Endpoint, username, password string) *imapclient.Client {
	t.Helper()
	c, err := imapclient.DialInsecure(net.JoinHostPort(ep.Host, strconv.Itoa(ep.Port)), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Login(username, password).Wait(); err != nil {
		t.Fatalf("login as %s: %v", username, err)
	}
	t.Cleanup(func() {
		if err := c.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
			t.Errorf("close: %v", err)
		}
	})
	return c
}

// seed puts four messages in the source mailbox, out of date order, three
// in INBOX and one in a folder of its own.
func seed(t *testing.T, src integrationSource) {
	t.Helper()
	c := dialIMAP(t, src.endpoint, src.address, src.password)
	if err := c.Create("Projects", nil).Wait(); err != nil {
		var refusal *imap.Error
		if !errors.As(err, &refusal) || refusal.Code != imap.ResponseCodeAlreadyExists {
			t.Fatal(err)
		}
	}
	day := time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)
	for i, m := range []struct {
		folder string
		date   time.Time
		flags  []imap.Flag
	}{
		{"INBOX", day.Add(48 * time.Hour), []imap.Flag{imap.FlagSeen}},
		{"INBOX", day, []imap.Flag{imap.FlagFlagged, "$label1"}},
		{"INBOX", day.Add(24 * time.Hour), nil},
		{"Projects", day, []imap.Flag{imap.FlagSeen}},
	} {
		body := fmt.Sprintf("Message-ID: <import-%d-%s>\r\nFrom: bob@example.org\r\nTo: %s\r\nSubject: m%d\r\nDate: %s\r\n\r\nBody %d\r\n",
			i, src.address, src.address, i, m.date.Format(time.RFC1123Z), i)
		cmd := c.Append(m.folder, int64(len(body)), &imap.AppendOptions{Flags: m.flags, Time: m.date})
		if _, err := cmd.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
		if err := cmd.Close(); err != nil {
			t.Fatal(err)
		}
		if _, err := cmd.Wait(); err != nil {
			t.Fatal(err)
		}
	}
}

// folderCounts is how many messages each folder of the mailbox holds.
func folderCounts(t *testing.T, ep Endpoint, username, password string) map[string]int {
	t.Helper()
	c := dialIMAP(t, ep, username, password)
	list, err := c.List("", "*", nil).Collect()
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]int{}
	for _, d := range list {
		if slices.Contains(d.Attrs, imap.MailboxAttrNoSelect) {
			continue
		}
		status, err := c.Status(d.Mailbox, &imap.StatusOptions{NumMessages: true}).Wait()
		if err != nil {
			t.Fatalf("status of %s: %v", d.Mailbox, err)
		}
		if status.NumMessages != nil {
			out[d.Mailbox] = int(*status.NumMessages)
		}
	}
	return out
}
