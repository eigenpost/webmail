package importer

import (
	"context"
	"errors"
	"net"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/imap/imaptest"
)

// withIDCapability offers ID, as Stalwart and Dovecot do.
var withIDCapability = imaptest.WithGreeting("* OK [CAPABILITY IMAP4rev1 AUTH=PLAIN ID] ready")

// A master login left to "auto" signs in the way the source's kind takes:
// Stalwart, named in its ID answer, with target%master; Dovecot, named in its
// greeting, with an authorization identity, then target*master when that is
// refused. A source it can't name fails with form_unknown.
func TestMailbox_FormAuto(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name                 string
		opts                 []imaptest.Option
		wantForm, wantLogin  string
		wantPlain, wantError string
	}{
		{
			name:      "stalwart by its ID",
			opts:      []imaptest.Option{withIDCapability, imaptest.WithID(map[string]string{"name": "Stalwart", "vendor": "Stalwart Labs"})},
			wantForm:  FormPercent,
			wantLogin: `"alice@example.com%admin@example.org"`,
		},
		{
			name:      "dovecot by its greeting",
			opts:      []imaptest.Option{imaptest.WithGreeting("* OK [CAPABILITY IMAP4rev1 AUTH=PLAIN] Dovecot ready.")},
			wantForm:  FormAuthzID,
			wantPlain: "alice@example.com\x00admin@example.org\x00master-password",
		},
		{
			name: "dovecot refusing an authorization identity",
			opts: []imaptest.Option{
				withIDCapability, imaptest.WithID(map[string]string{"name": "Dovecot"}), imaptest.WithRejectAuthzID(),
			},
			wantForm:  FormAsterisk,
			wantLogin: `"alice@example.com*admin@example.org"`,
		},
		{
			name:      "a server it can't name",
			opts:      []imaptest.Option{withIDCapability, imaptest.WithID(map[string]string{"name": "Other IMAP"})},
			wantError: ErrFormUnknown,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t, c.opts...)
			f.req.Login = Login{Kind: KindMaster, User: "admin@example.org", Password: "master-password", Mailboxes: []string{alice}}
			p, err := f.run(t, context.Background(), Hooks{})
			if c.wantError != "" {
				if Code(err) != c.wantError || p.Error != c.wantError || p.Form != "" {
					t.Fatalf("%+v, %v; want %s", p, err, c.wantError)
				}
				return
			}
			if err != nil || p.Form != c.wantForm {
				t.Fatalf("form %q, %v; want %s", p.Form, err, c.wantForm)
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

// A job whose source can't be named fails every mailbox with form_unknown
// without signing in; one whose source can keeps the form that worked for
// the rest.
func TestRunner_FormAuto(t *testing.T) {
	t.Parallel()
	const bob = "bob@example.com"
	wait := func(t *testing.T, r *Runner, id string) Job {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for {
			job, ok := r.Job(id)
			if ok && job.State != JobRunning {
				return job
			}
			if time.Now().After(deadline) {
				t.Fatalf("job still running: %+v", job)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}

	f := newFixture(t)
	f.req.Login = Login{Kind: KindMaster, User: "admin@example.org", Password: "master-password", Form: FormAuto, Mailboxes: []string{alice, bob}}
	r := NewRunner(t.Context(), f.im)
	job, err := r.Start(context.Background(), f.req)
	if err != nil {
		t.Fatal(err)
	}
	job = wait(t, r, job.ID)
	for _, m := range job.Mailboxes {
		if m.State != StateFailed || m.Error != ErrFormUnknown || m.Form != "" {
			t.Errorf("mailbox = %+v", m)
		}
	}
	if slices.ContainsFunc(f.source.Lines(), func(l string) bool { return strings.Contains(l, "LOGIN") || strings.Contains(l, "AUTHENTICATE") }) {
		t.Errorf("signed in to a source it couldn't name: %q", f.source.Lines())
	}

	g := newFixture(t, withIDCapability, imaptest.WithID(map[string]string{"name": "Dovecot"}), imaptest.WithRejectAuthzID())
	g.req.Login = Login{Kind: KindMaster, User: "admin@example.org", Password: "master-password", Mailboxes: []string{alice, bob}}
	r = NewRunner(t.Context(), g.im)
	job, err = r.Start(context.Background(), g.req)
	if err != nil {
		t.Fatal(err)
	}
	job = wait(t, r, job.ID)
	for _, m := range job.Mailboxes {
		if m.State != StateDone || m.Form != FormAsterisk {
			t.Errorf("mailbox = %+v", m)
		}
	}
	// Only the first mailbox tried the authorization identity.
	if n := len(g.source.Authentications()); n != 1 {
		t.Errorf("%d authorization identity tries, want 1: %q", n, g.source.Authentications())
	}
}

// A probe names the server without signing in, and a source that can't be
// reached is ErrUnreachable.
func TestProbe(t *testing.T) {
	t.Parallel()
	f := newFixture(t, withIDCapability, imaptest.WithID(map[string]string{"name": "Stalwart"}))
	src := f.req.Source
	// Only the fake source is reached: no CardDAV or ManageSieve on this machine answers the probe.
	allowed := f.source.Addr()
	f.im.DialSource = func(ctx context.Context, network, address string) (net.Conn, error) {
		if address != allowed {
			return nil, errors.New("not the fake source")
		}
		return (&net.Dialer{}).DialContext(ctx, network, address)
	}
	got, err := f.im.Probe(context.Background(), src)
	if err != nil || got != (Probe{Server: ServerStalwart}) {
		t.Fatalf("probe = %+v, %v", got, err)
	}
	if slices.ContainsFunc(f.source.Lines(), func(l string) bool { return strings.Contains(l, "LOGIN") || strings.Contains(l, "AUTHENTICATE") }) {
		t.Errorf("the probe signed in: %q", f.source.Lines())
	}

	closed, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ep := closed.Addr().(*net.TCPAddr)
	if err := closed.Close(); err != nil {
		t.Fatal(err)
	}
	f.im.DialSource = nil
	if _, err := f.im.Probe(context.Background(), Source{Host: "127.0.0.1", Port: ep.Port, TLS: "none"}); !errors.Is(err, ErrUnreachable) {
		t.Errorf("an unreachable source: %v", err)
	}
	var field *FieldError
	if _, err := f.im.Probe(context.Background(), Source{Host: "127.0.0.1", Port: 0, TLS: "none"}); !errors.As(err, &field) || field.Field != "source.port" {
		t.Errorf("a source without a port: %v", err)
	}
}
