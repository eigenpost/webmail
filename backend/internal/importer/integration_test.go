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
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/eigenpost/webmail/backend/internal/contacts"
	imapengine "github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/eigenpost/webmail/backend/internal/mailadmin"
	"github.com/eigenpost/webmail/backend/internal/mailadmin/moxtest"
	"github.com/eigenpost/webmail/backend/internal/mailadmin/stalwarttest"
	"github.com/eigenpost/webmail/backend/internal/secrets/secretstest"
	"github.com/eigenpost/webmail/backend/internal/sieve"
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
	// sievePort is the source's ManageSieve, on the same host without TLS,
	// where the import looks for it; 0 when it has none to seed.
	sievePort int
}

// Copies a Stalwart mailbox into the test network's mox as the move from
// production does: a master login of the form <address>%<master>, a run
// stopped part way, a run that finishes, and one that copies nothing. The
// same login reads the mailbox's Sieve scripts.
func TestImport_StalwartToMox_Integration(t *testing.T) {
	st := stalwarttest.Start(t)
	address := st.CreateUser(t, "Source-password-1")
	master, masterPassword := st.CreateImpersonator(t)
	runImport(t, integrationSource{
		endpoint: Endpoint{Host: st.Host, Port: stalwarttest.IMAPPort, TLS: "none"},
		address:  address, password: "Source-password-1",
		login:    Login{Kind: KindMaster, User: master, Password: masterPassword, Form: FormPercent, Mailboxes: []string{address}},
		contacts: "http://" + net.JoinHostPort(st.Host, "8080") + "/dav/card",
		// Stalwart's own ManageSieve listener, which takes a password without TLS here.
		sievePort: 4190,
	})
}

// The same from Dovecot with a master user, when the test network's Dovecot
// serves IMAP and names one: EIGENPOST_TEST_DOVECOT_IMAP_PORT,
// EIGENPOST_TEST_DOVECOT_MASTER as user:password, and EIGENPOST_TEST_IMPORT_USER,
// a mailbox no other test delivers to, since the copy is checked against
// the source's counts while other packages' tests run.
func TestImport_DovecotToMox_Integration(t *testing.T) {
	host, port := os.Getenv("EIGENPOST_TEST_SIEVE_HOST"), os.Getenv("EIGENPOST_TEST_DOVECOT_IMAP_PORT")
	user, password, ok := cutEnv("EIGENPOST_TEST_DOVECOT_MASTER")
	source := os.Getenv("EIGENPOST_TEST_IMPORT_USER")
	if host == "" || port == "" || !ok || source == "" {
		t.Skip("EIGENPOST_TEST_SIEVE_HOST, EIGENPOST_TEST_DOVECOT_IMAP_PORT, EIGENPOST_TEST_DOVECOT_MASTER and EIGENPOST_TEST_IMPORT_USER not set")
	}
	n, err := strconv.Atoi(port)
	if err != nil {
		t.Fatal(err)
	}
	sievePort := 0
	if p := os.Getenv("EIGENPOST_TEST_SIEVE_PORT"); p != "" {
		if sievePort, err = strconv.Atoi(p); err != nil {
			t.Fatal(err)
		}
	}
	address := source + "@example.com"
	for _, form := range []string{FormAsterisk, FormAuthzID} {
		t.Run(form, func(t *testing.T) {
			runImport(t, integrationSource{
				endpoint: Endpoint{Host: host, Port: n, TLS: "none"},
				address:  address, password: os.Getenv("EIGENPOST_TEST_SIEVE_PASS"),
				login:     Login{Kind: KindMaster, User: user, Password: password, Form: form, Mailboxes: []string{address}},
				sievePort: sievePort,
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
	url := os.Getenv("EIGENPOST_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("EIGENPOST_TEST_DATABASE_URL not set")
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

	var scripts *seededScripts
	if src.sievePort != 0 {
		scripts = seedScripts(t, src, server.Host)
	}

	store := &Postgres{Pool: pool, Keyring: secretstest.Keyring(t)}
	// The bundled server is reached as the webmail reaches it, with STARTTLS;
	// the sources here take a password without TLS on the test network.
	target := Endpoint{Host: server.Host, Port: server.IMAPPort, TLS: "starttls"}
	im := &Importer{Store: store, Bundled: admin, Target: target}
	if port := os.Getenv("EIGENPOST_TEST_MOX_SIEVE_PORT"); port != "" {
		n, err := strconv.Atoi(port)
		if err != nil {
			t.Fatal(err)
		}
		im.TargetSieve = &Endpoint{Host: server.Host, Port: n, TLS: "starttls"}
	}
	req, err := Normalize(Request{Source: sourceOf(src.endpoint), Login: src.login, Domain: "example.com", Contacts: src.contacts})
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
	if _, ok, err := store.ImportPassword(ctx, src.address); err != nil || !ok {
		t.Fatalf("no password kept: %v", err)
	}
	// The run's own app password is gone; the domain requires a second factor,
	// so the checks below sign in with one of their own.
	left, err := admin.AppPasswords(ctx, src.address)
	if err != nil {
		t.Fatalf("app passwords: %v", err)
	}
	if len(left) != 0 {
		t.Fatalf("app passwords left after the run: %+v", left)
	}
	check, err := admin.AppPasswordAdd(ctx, src.address, "import check", "mail")
	if err != nil {
		t.Fatalf("app password for the checks: %v", err)
	}
	password := check.Value
	counts := folderCounts(t, target, src.address, password)
	if counts["INBOX"] != want["INBOX"] || counts["Projects"] != want["Projects"] || want["Projects"] == 0 {
		t.Errorf("at mox: %v, at the source: %v", counts, want)
	}
	if cardSaved && (p.Contacts == nil || *p.Contacts != 1) {
		t.Errorf("contacts = %v", p.Contacts)
	}
	if scripts != nil {
		scripts.check(t, p, im.TargetSieve, password)
	}

	again, err := im.Mailbox(ctx, req, src.address, Hooks{})
	if err != nil || again.Copied != 0 || again.Skipped != p.Messages {
		t.Errorf("run over what is there: %+v, %v", again, err)
	}
	if scripts != nil {
		scripts.check(t, again, im.TargetSieve, password)
	}
	if after := folderCounts(t, target, src.address, password); after["INBOX"] != want["INBOX"] {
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
	dial := imapclient.DialInsecure
	if ep.TLS == "starttls" {
		dial = imapclient.DialStartTLS
	}
	c, err := dial(net.JoinHostPort(ep.Host, strconv.Itoa(ep.Port)), nil)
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
			out[d.Mailbox] = int(*status.NumMessages) - serverAlerts(t, c, d.Mailbox)
		}
	}
	return out
}

// serverAlerts counts the bundled server's own "New app password" alerts in a
// folder: each run, and each check here, makes an app password the mailbox is
// told about, and those aren't mail the import copied.
func serverAlerts(t *testing.T, c *imapclient.Client, mailbox string) int {
	t.Helper()
	if !strings.EqualFold(mailbox, "INBOX") {
		return 0
	}
	if _, err := c.Select(mailbox, &imap.SelectOptions{ReadOnly: true}).Wait(); err != nil {
		t.Fatalf("select %s: %v", mailbox, err)
	}
	found, err := c.Search(&imap.SearchCriteria{Header: []imap.SearchCriteriaHeaderField{{Key: "Subject", Value: "New app password"}}}, nil).Wait()
	if err != nil {
		t.Fatalf("search %s: %v", mailbox, err)
	}
	return len(found.AllSeqNums())
}

// seededScripts are the Sieve scripts put at the source before an import.
type seededScripts struct {
	// copied are the scripts the bundled server takes, by name.
	copied map[string]string
	active string
	// refused is a script the bundled server refuses, "" when every
	// extension of the source's is one it has too.
	refused string
}

// seedScripts puts a filter script and an auto-reply at the source, the
// auto-reply active, and, when the source has a Sieve extension mox lacks, a
// script requiring it; all are removed after the test.
func seedScripts(t *testing.T, src integrationSource, moxHost string) *seededScripts {
	t.Helper()
	ctx := context.Background()
	client := &sieve.Client{}
	cfg := sieve.SieveConfig{Host: src.endpoint.Host, Port: src.sievePort, TLSMode: imapengine.TLSModeNone, Username: src.address, Secret: src.password}
	seeded := &seededScripts{
		copied: map[string]string{
			"moved-filters":  "require \"fileinto\";\r\nif header :contains \"subject\" \"invoice\" {\r\n  fileinto \"Projects\";\r\n}\r\n",
			"moved-vacation": "require \"vacation\";\r\nvacation :days 7 :subject \"Away\" \"Back next week.\";\r\n",
		},
		active: "moved-vacation",
	}
	t.Cleanup(func() {
		if err := client.SetActive(context.Background(), cfg, ""); err != nil {
			t.Errorf("deactivate the source's scripts: %v", err)
		}
		names := []string{"moved-filters", "moved-vacation"}
		if seeded.refused != "" {
			names = append(names, seeded.refused)
		}
		for _, name := range names {
			if err := client.DeleteScript(context.Background(), cfg, name); err != nil {
				t.Errorf("remove %s at the source: %v", name, err)
			}
		}
	})
	for name, content := range seeded.copied {
		if err := client.PutScript(ctx, cfg, name, content); err != nil {
			t.Fatalf("put %s at the source: %v", name, err)
		}
	}
	if err := client.SetActive(ctx, cfg, seeded.active); err != nil {
		t.Fatal(err)
	}

	if port := os.Getenv("EIGENPOST_TEST_MOX_SIEVE_PORT"); port != "" {
		n, err := strconv.Atoi(port)
		if err != nil {
			t.Fatal(err)
		}
		theirs, err := client.Extensions(ctx, cfg)
		if err != nil {
			t.Fatal(err)
		}
		mox, err := client.Extensions(ctx, sieve.SieveConfig{Host: moxHost, Port: n, TLSMode: imapengine.TLSModeStartTLS})
		if err != nil {
			t.Fatal(err)
		}
		for _, ext := range theirs {
			if mox.Has(ext) || strings.Contains(ext, ";") || strings.HasPrefix(ext, "vnd.") {
				continue
			}
			// Pigeonhole takes a bare require of most extensions; one it refuses is tried no further.
			if err := client.PutScript(ctx, cfg, "moved-refused", "require \""+ext+"\";\r\nkeep;\r\n"); err != nil {
				t.Logf("the source refuses a bare require of %s: %v", ext, err)
				continue
			}
			seeded.refused = "moved-refused"
			t.Logf("a script requiring %s, which mox lacks", ext)
			break
		}
	}
	return seeded
}

// check compares what an import did with the scripts at the bundled server.
func (s *seededScripts) check(t *testing.T, p MailboxProgress, at *Endpoint, password string) {
	t.Helper()
	if p.Error != "" || p.Filters == nil || *p.Filters != len(s.copied) {
		t.Errorf("filters = %v, error %q", p.Filters, p.Error)
	}
	wantRefused := []string{}
	if s.refused != "" {
		wantRefused = []string{s.refused}
	}
	if !slices.Equal(p.FiltersRefused, wantRefused) {
		t.Errorf("refused = %v, want %v", p.FiltersRefused, wantRefused)
	}
	if at == nil {
		t.Fatal("no ManageSieve at the bundled server")
	}
	ctx := context.Background()
	client := &sieve.Client{}
	cfg := sieve.SieveConfig{Host: at.Host, Port: at.Port, TLSMode: imapengine.TLSMode(at.TLS), Username: p.Address, Secret: password}
	list, err := client.ListScripts(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	active := ""
	for _, l := range list {
		if l.Active {
			active = l.Name
		}
		if l.Name == s.refused {
			t.Errorf("the refused script is at the bundled server")
		}
	}
	if active != s.active {
		t.Errorf("active at the bundled server: %q, want %q", active, s.active)
	}
	for name, content := range s.copied {
		got, err := client.GetScript(ctx, cfg, name)
		if err != nil {
			t.Errorf("%s at the bundled server: %v", name, err)
			continue
		}
		if got.Content != content {
			t.Errorf("%s at the bundled server = %q, want %q", name, got.Content, content)
		}
	}
}
