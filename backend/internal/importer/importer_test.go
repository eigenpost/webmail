package importer

import (
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/emersion/go-vcard"

	"github.com/eigenpost/webmail/backend/internal/contacts"
	"github.com/eigenpost/webmail/backend/internal/imap/imaptest"
	"github.com/eigenpost/webmail/backend/internal/mailadmin"
	"github.com/eigenpost/webmail/backend/internal/mailadmin/moxtest"
)

const (
	domain = "example.com"
	alice  = "alice@example.com"
)

// memStore is the Store in memory.
type memStore struct {
	mu        sync.Mutex
	folders   map[string][2]uint32
	held      map[string]string
	passwords map[string]string
	contacts  map[string][]contacts.Imported
}

func newMemStore() *memStore {
	return &memStore{folders: map[string][2]uint32{}, held: map[string]string{}, passwords: map[string]string{}, contacts: map[string][]contacts.Imported{}}
}

func (s *memStore) Folder(_ context.Context, address, folder string) (uint32, uint32, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.folders[address+"\x00"+folder]
	return v[0], v[1], ok, nil
}

func (s *memStore) SaveFolder(_ context.Context, address, folder string, validity, last uint32) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.folders[address+"\x00"+folder] = [2]uint32{validity, last}
	return nil
}

func (s *memStore) HeldPassword(_ context.Context, address string) (string, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.held[address]
	return p, ok, nil
}

func (s *memStore) ImportPassword(_ context.Context, address string) (string, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.passwords[address]
	return p, ok, nil
}

func (s *memStore) SaveImportPassword(_ context.Context, address, password string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.passwords[address] = password
	return nil
}

func (s *memStore) ContactsCopied(_ context.Context, address string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.contacts[address]
	return ok, nil
}

func (s *memStore) SaveContacts(_ context.Context, address string, cards []contacts.Imported) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.contacts[address] = cards
	return nil
}

func message(uid uint32, id string, date time.Time, flags ...string) imaptest.Message {
	body := fmt.Sprintf("Message-Id: <%s>\r\nSubject: m%d\r\nFrom: bob@example.org\r\n\r\nBody %d\r\n", id, uid, uid)
	return imaptest.Message{UID: uid, MessageID: id, Subject: fmt.Sprintf("m%d", uid), Date: date, Flags: flags, Body: body}
}

var day = time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)

// sourceFolders is a mailbox with mail out of date order, a sent folder by
// another name, a nested folder, a folder that can't be opened and a
// virtual one.
func sourceFolders() []imaptest.Folder {
	return []imaptest.Folder{
		{Name: "INBOX", Delimiter: "/", UIDValidity: 7, RealFetch: true, Messages: []imaptest.Message{
			message(1, "b@example.org", day.Add(48*time.Hour), `\Seen`, `\Recent`),
			message(2, "a@example.org", day, `\Flagged`, "$Label1"),
			message(3, "c@example.org", day.Add(96*time.Hour)),
		}},
		{Name: "Sent Items", Delimiter: "/", Attributes: []string{`\Sent`}, UIDValidity: 7, RealFetch: true, Messages: []imaptest.Message{
			message(1, "s@example.org", day, `\Seen`),
		}},
		{Name: "Projects", Delimiter: "/", Attributes: []string{`\Noselect`, `\HasChildren`}, UIDValidity: 7},
		{Name: "Projects/2026", Delimiter: "/", UIDValidity: 7, RealFetch: true, Messages: []imaptest.Message{
			message(1, "p@example.org", day),
		}},
		{Name: "All Mail", Delimiter: "/", Attributes: []string{`\All`}, UIDValidity: 7, RealFetch: true, Messages: []imaptest.Message{
			message(1, "a@example.org", day),
		}},
	}
}

func targetFolders() []imaptest.Folder {
	return []imaptest.Folder{
		{Name: "INBOX", Delimiter: "/", UIDValidity: 1, RealFetch: true},
		{Name: "Sent", Delimiter: "/", Attributes: []string{`\Sent`}, UIDValidity: 1, RealFetch: true},
		{Name: "Trash", Delimiter: "/", Attributes: []string{`\Trash`}, UIDValidity: 1, RealFetch: true},
	}
}

type fixture struct {
	source, target *imaptest.Server
	mox            *moxtest.Server
	admin          *mailadmin.Mox
	store          *memStore
	im             *Importer
	req            Request

	mu sync.Mutex
	// made are the values of the app passwords the bundled server made.
	made []string
}

// madeValues returns the app passwords the bundled server made so far.
func (f *fixture) madeValues() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.made)
}

func endpointOf(t *testing.T, s *imaptest.Server) Endpoint {
	t.Helper()
	host, port, err := net.SplitHostPort(s.Addr())
	if err != nil {
		t.Fatal(err)
	}
	n, err := strconv.Atoi(port)
	if err != nil {
		t.Fatal(err)
	}
	return Endpoint{Host: host, Port: n, TLS: "none"}
}

// sourceOf is a source at ep that names no ManageSieve server.
func sourceOf(ep Endpoint) Source {
	return Source{Host: ep.Host, Port: ep.Port, TLS: ep.TLS}
}

func newFixture(t *testing.T, opts ...imaptest.Option) *fixture {
	t.Helper()
	f := &fixture{
		source: imaptest.NewServer(t, append([]imaptest.Option{imaptest.WithFolders(sourceFolders())}, opts...)...),
		target: imaptest.NewServer(t, imaptest.WithFolders(targetFolders())),
		mox:    moxtest.New(t),
		store:  newMemStore(),
	}
	t.Cleanup(f.source.Close)
	t.Cleanup(f.target.Close)
	admin, err := mailadmin.NewMox(f.mox.URL, moxtest.Password)
	if err != nil {
		t.Fatal(err)
	}
	f.admin = admin
	if err := admin.DomainAdd(context.Background(), domain, "postmaster@"+domain, "postmaster"); err != nil {
		t.Fatal(err)
	}
	// The bundled IMAP server takes only the app password made last, as the
	// import should sign in with it; a server without them takes any.
	f.mox.OnAppPasswordAdd(func(_, value string) {
		f.mu.Lock()
		f.made = append(f.made, value)
		f.mu.Unlock()
		f.target.SetPassword(value)
	})
	f.im = &Importer{Store: f.store, Bundled: admin, Target: endpointOf(t, f.target)}
	src := endpointOf(t, f.source)
	f.req = Request{
		Source: sourceOf(src),
		Login:  Login{Kind: KindPerMailbox, Passwords: map[string]string{alice: "alice-source-password"}},
		Domain: domain,
	}
	return f
}

func (f *fixture) run(t *testing.T, ctx context.Context, hooks Hooks) (MailboxProgress, error) {
	t.Helper()
	req, err := Normalize(f.req)
	if err != nil {
		t.Fatal(err)
	}
	return f.im.Mailbox(ctx, req, alice, hooks)
}

func flagsOf(m imaptest.Message) string {
	flags := slices.Clone(m.Flags)
	slices.Sort(flags)
	return strings.Join(flags, " ")
}

func TestMailbox_CopiesEveryFolderOldestFirst(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	p, err := f.run(t, context.Background(), Hooks{})
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if p.State != StateDone || p.Folders != 3 || p.FoldersDone != 3 || p.Messages != 5 || p.Copied != 5 || p.Skipped != 0 {
		t.Fatalf("progress = %+v", p)
	}
	inbox := f.target.MessagesIn("INBOX")
	if len(inbox) != 3 {
		t.Fatalf("INBOX has %d messages", len(inbox))
	}
	// Oldest first, so UIDs follow date order; flags and dates as at the source, \Recent aside.
	want := []struct {
		id    string
		date  time.Time
		flags string
	}{
		{"a@example.org", day, `$Label1 \Flagged`},
		{"b@example.org", day.Add(48 * time.Hour), `\Seen`},
		{"c@example.org", day.Add(96 * time.Hour), ""},
	}
	for i, w := range want {
		m := inbox[i]
		if m.MessageID != w.id || !m.InternalDate.Equal(w.date) || flagsOf(m) != w.flags {
			t.Errorf("INBOX[%d] = %s %s %q, want %s %s %q", i, m.MessageID, m.InternalDate, flagsOf(m), w.id, w.date, w.flags)
		}
		if i > 0 && m.UID <= inbox[i-1].UID {
			t.Errorf("UIDs out of order: %d after %d", m.UID, inbox[i-1].UID)
		}
	}
	// The sent folder by its use, whatever it is called; the nested one by name.
	if sent := f.target.MessagesIn("Sent"); len(sent) != 1 || sent[0].MessageID != "s@example.org" {
		t.Errorf("Sent = %+v", sent)
	}
	if got := f.target.MessagesIn("Projects/2026"); len(got) != 1 {
		t.Errorf("Projects/2026 = %+v", got)
	}
	if got := f.target.MessagesIn("All Mail"); got != nil {
		t.Errorf("the virtual folder was copied: %+v", got)
	}
	// No password held: a new one, kept for later runs, that the new mailbox signs in with.
	if p.Password != PasswordReset {
		t.Errorf("password = %q", p.Password)
	}
	password, ok := f.store.passwords[alice]
	if !ok || len(password) < 16 || !f.mox.SignsIn(alice, password) {
		t.Errorf("the mailbox doesn't sign in with the import's password (kept: %v)", ok)
	}
	if v, last, ok, _ := f.store.Folder(context.Background(), alice, "INBOX"); !ok || v != 7 || last != 3 {
		t.Errorf("INBOX recorded as %d %d %v", v, last, ok)
	}
}

func TestMailbox_RerunCopiesNothing(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	if _, err := f.run(t, context.Background(), Hooks{}); err != nil {
		t.Fatal(err)
	}
	logins := f.target.Logins()
	p, err := f.run(t, context.Background(), Hooks{})
	if err != nil {
		t.Fatal(err)
	}
	if p.Copied != 0 || p.Skipped != 5 || p.State != StateDone {
		t.Errorf("rerun = %+v", p)
	}
	if f.target.Logins() != logins {
		t.Error("a run with nothing new signed in to the bundled server")
	}
	if n := len(f.target.MessagesIn("INBOX")); n != 3 {
		t.Errorf("INBOX has %d messages", n)
	}
}

func TestMailbox_ResumesAfterStop(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	p, err := f.run(t, ctx, Hooks{Progress: func(p MailboxProgress) {
		if p.Copied == 2 {
			cancel()
		}
	}})
	if !errors.Is(err, context.Canceled) || p.State != StateStopped {
		t.Fatalf("stopped run = %+v, %v", p, err)
	}
	// Stopped part way through INBOX: nothing recorded for it.
	if _, _, ok, _ := f.store.Folder(context.Background(), alice, "INBOX"); ok {
		t.Error("a folder stopped part way was recorded")
	}
	p, err = f.run(t, context.Background(), Hooks{})
	if err != nil {
		t.Fatal(err)
	}
	if p.Copied != 3 || p.Skipped != 2 {
		t.Errorf("resumed run = %+v", p)
	}
	if n := len(f.target.MessagesIn("INBOX")); n != 3 {
		t.Errorf("INBOX has %d messages after resuming", n)
	}
}

func TestMailbox_NewUIDValidityReadsAgainSkippingWhatIsThere(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	if _, err := f.run(t, context.Background(), Hooks{}); err != nil {
		t.Fatal(err)
	}
	folders := sourceFolders()
	folders[0].UIDValidity = 8
	f.source.SetFolders(folders)
	p, err := f.run(t, context.Background(), Hooks{})
	if err != nil {
		t.Fatal(err)
	}
	if p.Copied != 0 || p.Skipped != 5 || len(f.target.MessagesIn("INBOX")) != 3 {
		t.Errorf("after a new UIDVALIDITY: %+v", p)
	}
}

func TestMailbox_Passwords(t *testing.T) {
	t.Parallel()
	t.Run("held, new mailbox", func(t *testing.T) {
		f := newFixture(t)
		f.store.held[alice] = "Alice-webmail-password-1"
		p, err := f.run(t, context.Background(), Hooks{})
		if err != nil {
			t.Fatal(err)
		}
		if p.Password != PasswordKept || !f.mox.SignsIn(alice, "Alice-webmail-password-1") {
			t.Errorf("password %q; signs in: %v", p.Password, f.mox.SignsIn(alice, "Alice-webmail-password-1"))
		}
		if _, kept := f.store.passwords[alice]; kept {
			t.Error("a held password was kept again")
		}
	})
	t.Run("held, mailbox there", func(t *testing.T) {
		f := newFixture(t)
		if err := f.admin.CreateMailbox(context.Background(), alice, "Some-other-password-1"); err != nil {
			t.Fatal(err)
		}
		f.store.held[alice] = "Alice-webmail-password-1"
		p, err := f.run(t, context.Background(), Hooks{})
		if err != nil || p.Password != PasswordKept || !f.mox.SignsIn(alice, "Alice-webmail-password-1") {
			t.Errorf("%+v, %v", p, err)
		}
	})
	t.Run("held but refused by the bundled server", func(t *testing.T) {
		f := newFixture(t)
		f.store.held[alice] = "short"
		p, err := f.run(t, context.Background(), Hooks{})
		if err != nil || p.Password != PasswordReset || f.store.passwords[alice] == "" {
			t.Errorf("%+v, %v", p, err)
		}
	})
	t.Run("there, not made by an import", func(t *testing.T) {
		f := newFixture(t)
		if err := f.admin.CreateMailbox(context.Background(), alice, "Some-other-password-1"); err != nil {
			t.Fatal(err)
		}
		p, err := f.run(t, context.Background(), Hooks{})
		if Code(err) != ErrNoPassword || p.State != StateFailed || p.Error != ErrNoPassword || p.Copied != 0 {
			t.Errorf("%+v, %v", p, err)
		}
		if !f.mox.SignsIn(alice, "Some-other-password-1") {
			t.Error("the password changed")
		}
	})
	t.Run("changed since an earlier import, on a server without app passwords", func(t *testing.T) {
		f := newFixture(t)
		f.mox.SetUpstream(true)
		if _, err := f.run(t, context.Background(), Hooks{}); err != nil {
			t.Fatal(err)
		}
		folders := sourceFolders()
		folders[0].Messages = append(folders[0].Messages, message(4, "d@example.org", day.Add(120*time.Hour)))
		f.source.SetFolders(folders)
		f.target.SetPassword("Reset-by-the-administrator-1")
		p, err := f.run(t, context.Background(), Hooks{})
		if Code(err) != ErrPasswordChanged || p.Password != PasswordReset {
			t.Errorf("%+v, %v", p, err)
		}
	})
	t.Run("two mailboxes, two passwords", func(t *testing.T) {
		f := newFixture(t)
		f.req.Login.Passwords["bob@example.com"] = "bob-source-password"
		req, err := Normalize(f.req)
		if err != nil {
			t.Fatal(err)
		}
		for _, address := range req.Addresses() {
			if _, err := f.im.Mailbox(context.Background(), req, address, Hooks{}); err != nil {
				t.Fatal(err)
			}
		}
		if a, b := f.store.passwords[alice], f.store.passwords["bob@example.com"]; a == "" || a == b {
			t.Error("two mailboxes share a password")
		}
	})
}

func TestMailbox_LoginForms(t *testing.T) {
	t.Parallel()
	cases := []struct {
		form, wantLogin, wantPlain string
	}{
		{FormPercent, `"alice@example.com%admin@example.org"`, ""},
		{FormAsterisk, `"alice@example.com*admin@example.org"`, ""},
		{FormAuthzID, "", "alice@example.com\x00admin@example.org\x00master-password"},
	}
	for _, c := range cases {
		t.Run(c.form, func(t *testing.T) {
			f := newFixture(t)
			f.req.Login = Login{Kind: KindMaster, User: "admin@example.org", Password: "master-password", Form: c.form, Mailboxes: []string{alice}}
			if _, err := f.run(t, context.Background(), Hooks{}); err != nil {
				t.Fatal(err)
			}
			if c.wantLogin != "" && !slices.ContainsFunc(f.source.Lines(), func(l string) bool { return strings.Contains(l, "LOGIN "+c.wantLogin+" ") }) {
				t.Errorf("no LOGIN as %s in %q", c.wantLogin, f.source.Lines())
			}
			if c.wantPlain != "" && !slices.Contains(f.source.Authentications(), c.wantPlain) {
				t.Errorf("PLAIN = %q", f.source.Authentications())
			}
		})
	}
}

func TestMailbox_SourceRefusesSignIn(t *testing.T) {
	t.Parallel()
	f := newFixture(t, imaptest.WithRejectLogin())
	p, err := f.run(t, context.Background(), Hooks{})
	if Code(err) != ErrSourceSignIn || p.Error != ErrSourceSignIn {
		t.Fatalf("%+v, %v", p, err)
	}
	if exists, _ := f.admin.MailboxExists(context.Background(), alice); exists {
		t.Error("a mailbox was created for a source that refused the sign-in")
	}
	// Nothing in the error names the password.
	if strings.Contains(err.Error(), "alice-source-password") {
		t.Errorf("error holds the password: %v", err)
	}
}

func TestMailbox_ContactsOnce(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.req.Contacts = "https://dav.example.org/"
	var reads []string
	card := vcard.Card{}
	card.SetValue(vcard.FieldUID, "c1")
	card.SetValue(vcard.FieldEmail, "carol@example.net")
	f.im.ReadContacts = func(_ context.Context, url, username, password string) ([]contacts.Imported, error) {
		reads = append(reads, url+" "+username+" "+password)
		return []contacts.Imported{{ID: "c1", Card: card}}, nil
	}
	p, err := f.run(t, context.Background(), Hooks{})
	if err != nil {
		t.Fatal(err)
	}
	if p.Contacts == nil || *p.Contacts != 1 || len(f.store.contacts[alice]) != 1 {
		t.Errorf("contacts = %v, kept %d", p.Contacts, len(f.store.contacts[alice]))
	}
	if _, err := f.run(t, context.Background(), Hooks{}); err != nil {
		t.Fatal(err)
	}
	if want := []string{"https://dav.example.org/ alice@example.com alice-source-password"}; !slices.Equal(reads, want) {
		t.Errorf("reads = %q", reads)
	}

	// A master signing in by authorization identity can't reach CardDAV.
	g := newFixture(t)
	g.req.Contacts = "https://dav.example.org/"
	g.req.Login = Login{Kind: KindMaster, User: "admin@example.org", Password: "master-password", Form: FormAuthzID, Mailboxes: []string{alice}}
	g.im.ReadContacts = func(context.Context, string, string, string) ([]contacts.Imported, error) {
		t.Error("contacts read with an authorization identity")
		return nil, nil
	}
	if p, err := g.run(t, context.Background(), Hooks{}); err != nil || p.Contacts != nil {
		t.Errorf("%+v, %v", p, err)
	}
}

func TestNormalize(t *testing.T) {
	t.Parallel()
	good := func() Request {
		return Request{
			Source: Source{Host: "mail.example.org", Port: 993, TLS: "tls"},
			Login:  Login{Kind: KindMaster, User: "admin@example.org", Password: "pw", Form: FormPercent, Mailboxes: []string{"Alice@Example.com"}},
			Domain: "Example.com",
		}
	}
	cases := []struct {
		name  string
		edit  func(*Request)
		field string
	}{
		{"good", func(*Request) {}, ""},
		{"no host", func(r *Request) { r.Source.Host = "" }, "source.host"},
		{"url as host", func(r *Request) { r.Source.Host = "imap://mail.example.org" }, "source.host"},
		{"port", func(r *Request) { r.Source.Port = 0 }, "source.port"},
		{"tls", func(r *Request) { r.Source.TLS = "ssl" }, "source.tls"},
		{"domain", func(r *Request) { r.Domain = "" }, "domain"},
		{"contacts", func(r *Request) { r.Contacts = "ftp://dav.example.org" }, "contacts"},
		{"kind", func(r *Request) { r.Login.Kind = "oauth" }, "login.kind"},
		{"user", func(r *Request) { r.Login.User = " " }, "login.user"},
		{"password", func(r *Request) { r.Login.Password = "" }, "login.password"},
		{"form", func(r *Request) { r.Login.Form = "user@master" }, "login.form"},
		{"no mailboxes", func(r *Request) { r.Login.Mailboxes = nil }, "login.mailboxes"},
		{"other domain", func(r *Request) { r.Login.Mailboxes = []string{"bob@example.org"} }, "login.mailboxes"},
		{"twice", func(r *Request) { r.Login.Mailboxes = []string{"bob@example.com", "Bob@example.com"} }, "login.mailboxes"},
		{"not an address", func(r *Request) { r.Login.Mailboxes = []string{"Bob <bob@example.com>"} }, "login.mailboxes"},
		{"per mailbox", func(r *Request) {
			r.Login = Login{Kind: KindPerMailbox, Passwords: map[string]string{"bob@example.com": "pw"}}
		}, ""},
		{"per mailbox without a password", func(r *Request) {
			r.Login = Login{Kind: KindPerMailbox, Passwords: map[string]string{"bob@example.com": ""}}
		}, "login.passwords"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := good()
			c.edit(&r)
			got, err := Normalize(r)
			var field *FieldError
			switch {
			case c.field == "" && err != nil:
				t.Fatalf("refused: %v", err)
			case c.field != "" && (!errors.As(err, &field) || field.Field != c.field):
				t.Fatalf("err = %v, want field %s", err, c.field)
			}
			if c.field == "" && (got.Domain != domain || strings.ToLower(got.Addresses()[0]) != got.Addresses()[0]) {
				t.Errorf("not normalised: %+v", got.Addresses())
			}
		})
	}
	if s := fmt.Sprint(good()); strings.Contains(s, "pw") {
		t.Errorf("a request prints its password: %s", s)
	}
}

func TestMapName(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		from, to rune
		want     string
	}{
		{"INBOX.Lists.Go", '.', '/', "INBOX/Lists/Go"},
		{"Bills/2026", '/', '/', "Bills/2026"},
		{"a/b.c", '.', '/', "a_b/c"},
		{"Flat", 0, '/', "Flat"},
	}
	for _, c := range cases {
		if got := mapName(c.name, c.from, c.to); got != c.want {
			t.Errorf("mapName(%q) = %q, want %q", c.name, got, c.want)
		}
	}
}

func TestRunner(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	r := NewRunner(context.Background(), f.im)
	if _, err := r.Start(context.Background(), Request{Domain: "nowhere.example.net"}); err == nil {
		t.Fatal("a bad request started")
	}
	req := f.req
	req.Domain = "example.net"
	var field *FieldError
	if _, err := r.Start(context.Background(), Request{Source: req.Source, Domain: "example.net",
		Login: Login{Kind: KindPerMailbox, Passwords: map[string]string{"bob@example.net": "pw"}}}); !errors.As(err, &field) || field.Field != "domain" {
		t.Fatalf("a domain the bundled server doesn't serve: %v", err)
	}
	// The source holds the first FETCH of bodies until released, so the job is seen running.
	release := make(chan struct{})
	f.source.Close()
	f.source = imaptest.NewServer(t, imaptest.WithFolders(sourceFolders()), imaptest.WithSectionPause(release))
	t.Cleanup(f.source.Close)
	f.req.Source = sourceOf(endpointOf(t, f.source))
	job, err := r.Start(context.Background(), f.req)
	if err != nil {
		t.Fatal(err)
	}
	if job.State != JobRunning || len(job.Mailboxes) != 1 || job.Mailboxes[0].Address != alice {
		t.Fatalf("job = %+v", job)
	}
	if _, err := r.Start(context.Background(), f.req); !errors.Is(err, ErrRunning) {
		t.Fatalf("second start: %v", err)
	}
	stopped, err := r.Stop(context.Background(), job.ID)
	close(release)
	if err != nil {
		t.Fatal(err)
	}
	if stopped.State != JobStopped || stopped.FinishedAt == nil || stopped.Mailboxes[0].State != StateStopped {
		t.Errorf("stopped = %+v", stopped)
	}
	if _, err := r.Stop(context.Background(), "unknown"); !errors.Is(err, ErrNoJob) {
		t.Errorf("unknown id: %v", err)
	}
	// Runs again to the end, finding what the stopped one copied.
	job, err = r.Start(context.Background(), f.req)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		got, _ := r.Job(job.ID)
		if got.State == JobFinished {
			if m := got.Mailboxes[0]; m.State != StateDone || m.Copied+m.Skipped != 5 || !slices.Equal(got.ResetPasswords, []string{alice}) {
				t.Errorf("finished = %+v", got)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("job still %s", got.State)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if jobs := r.Jobs(); len(jobs) != 2 || jobs[0].ID != job.ID {
		t.Errorf("jobs = %+v", jobs)
	}
}
