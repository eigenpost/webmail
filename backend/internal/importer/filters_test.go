package importer

import (
	"context"
	"errors"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/eigenpost/webmail/backend/internal/sieve"
)

// sieveBox is one mailbox's scripts on a fake ManageSieve server.
type sieveBox struct {
	scripts map[string]string
	active  string
}

// fakeSieve is every ManageSieve server an import reaches, by host:port.
type fakeSieve struct {
	mu sync.Mutex
	// boxes are by host:port, then by the login name.
	boxes map[string]map[string]*sieveBox
	// down are servers that don't answer.
	down map[string]bool
	// refuse is an extension a server refuses scripts that require.
	refuse map[string]string
	// refuseLogin are servers that refuse every sign-in.
	refuseLogin map[string]bool
	// logins are the configs each command signed in with.
	logins []sieve.SieveConfig
	// probes are the servers looked for without signing in.
	probes  []string
	puts    []string
	actives []string
}

func newFakeSieve() *fakeSieve {
	return &fakeSieve{boxes: map[string]map[string]*sieveBox{}, down: map[string]bool{}, refuse: map[string]string{}, refuseLogin: map[string]bool{}}
}

func key(cfg sieve.SieveConfig) string { return net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port)) }

func (f *fakeSieve) put(server, user string, scripts map[string]string, active string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.boxes[server] == nil {
		f.boxes[server] = map[string]*sieveBox{}
	}
	f.boxes[server][user] = &sieveBox{scripts: scripts, active: active}
}

func (f *fakeSieve) box(server, user string) *sieveBox {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.boxes[server][user]
}

// signIn is the mailbox cfg reaches; the caller holds the lock.
func (f *fakeSieve) signIn(cfg sieve.SieveConfig) (*sieveBox, error) {
	k := key(cfg)
	if f.down[k] {
		return nil, &sieve.ErrUnavailable{Err: errors.New("connection refused")}
	}
	f.logins = append(f.logins, cfg)
	if f.refuseLogin[k] {
		return nil, &sieve.ErrReauthRequired{Err: errors.New("refused")}
	}
	if f.boxes[k] == nil {
		f.boxes[k] = map[string]*sieveBox{}
	}
	// A master signs in to the mailbox it names, by either form.
	user, _, _ := strings.Cut(cfg.Username, "%")
	user, _, _ = strings.Cut(user, "*")
	if cfg.AuthzID != "" {
		user = cfg.AuthzID
	}
	b := f.boxes[k][user]
	if b == nil {
		b = &sieveBox{scripts: map[string]string{}}
		f.boxes[k][user] = b
	}
	return b, nil
}

func (f *fakeSieve) Probe(_ context.Context, cfg sieve.SieveConfig) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.probes = append(f.probes, key(cfg))
	if f.down[key(cfg)] {
		return &sieve.ErrUnavailable{Err: errors.New("connection refused")}
	}
	return nil
}

func (f *fakeSieve) ListScripts(_ context.Context, cfg sieve.SieveConfig) ([]sieve.ScriptSummary, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b, err := f.signIn(cfg)
	if err != nil {
		return nil, err
	}
	var out []sieve.ScriptSummary
	for name := range b.scripts {
		out = append(out, sieve.ScriptSummary{Name: name, Active: name == b.active})
	}
	slices.SortFunc(out, func(a, b sieve.ScriptSummary) int { return strings.Compare(a.Name, b.Name) })
	return out, nil
}

func (f *fakeSieve) GetScript(_ context.Context, cfg sieve.SieveConfig, name string) (sieve.SieveScript, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b, err := f.signIn(cfg)
	if err != nil {
		return sieve.SieveScript{}, err
	}
	content, ok := b.scripts[name]
	if !ok {
		return sieve.SieveScript{}, &sieve.ScriptRejected{Name: name, Code: "NONEXISTENT"}
	}
	return sieve.SieveScript{Name: name, Content: content, Active: name == b.active}, nil
}

func (f *fakeSieve) PutScript(_ context.Context, cfg sieve.SieveConfig, name, content string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	b, err := f.signIn(cfg)
	if err != nil {
		return err
	}
	if ext := f.refuse[key(cfg)]; ext != "" && strings.Contains(content, `"`+ext+`"`) {
		return &sieve.ScriptRejected{Name: name, Reason: "unsupported extension " + ext}
	}
	f.puts = append(f.puts, name)
	b.scripts[name] = content
	return nil
}

func (f *fakeSieve) SetActive(_ context.Context, cfg sieve.SieveConfig, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	b, err := f.signIn(cfg)
	if err != nil {
		return err
	}
	if _, ok := b.scripts[name]; !ok && name != "" {
		return &sieve.ScriptRejected{Name: name, Code: "NONEXISTENT"}
	}
	f.actives = append(f.actives, name)
	b.active = name
	return nil
}

const (
	sourceSieve = "sieve.example.org:4190"
	targetSieve = "mox.example.com:4190"
)

var (
	filtersScript  = "require \"fileinto\";\r\nif header :contains \"subject\" \"invoice\" { fileinto \"Bills\"; }\r\n"
	vacationScript = "require \"vacation\";\r\nvacation :days 7 \"Away\";\r\n"
	editScript     = "require \"editheader\";\r\naddheader \"X-Moved\" \"yes\";\r\n"
)

// sieveFixture is a fixture whose source and bundled server both have
// ManageSieve, the source's named in the request.
func sieveFixture(t *testing.T) (*fixture, *fakeSieve) {
	t.Helper()
	f := newFixture(t)
	fs := newFakeSieve()
	f.im.Sieve = fs
	f.im.TargetSieve = &Endpoint{Host: "mox.example.com", Port: 4190, TLS: "none"}
	f.req.Source.Sieve = &Endpoint{Host: "sieve.example.org", Port: 4190, TLS: "starttls"}
	fs.put(sourceSieve, alice, map[string]string{"filters": filtersScript, "vacation": vacationScript}, "vacation")
	return f, fs
}

func TestMailbox_CopiesFilters(t *testing.T) {
	t.Parallel()
	f, fs := sieveFixture(t)
	p, err := f.run(t, context.Background(), Hooks{})
	if err != nil {
		t.Fatal(err)
	}
	if p.State != StateDone || p.Error != "" || p.Filters == nil || *p.Filters != 2 || len(p.FiltersRefused) != 0 || p.Copied != 5 {
		t.Fatalf("progress = %+v", p)
	}
	got := fs.box(targetSieve, alice)
	if got == nil || got.scripts["filters"] != filtersScript || got.scripts["vacation"] != vacationScript || got.active != "vacation" {
		t.Fatalf("at the bundled server: %+v", got)
	}
	// The source as for IMAP, the bundled server with the mailbox's own password there.
	for _, cfg := range fs.logins {
		switch key(cfg) {
		case sourceSieve:
			if cfg.Username != alice || cfg.Secret != "alice-source-password" || cfg.TLSMode != imap.TLSModeStartTLS {
				t.Errorf("source sign-in = %s %v", cfg.Username, cfg.TLSMode)
			}
		case targetSieve:
			if cfg.Username != alice || cfg.Secret != f.store.passwords[alice] || cfg.Secret == "" {
				t.Errorf("bundled sign-in = %s", cfg.Username)
			}
		default:
			t.Errorf("signed in to %s", key(cfg))
		}
	}

	// Again: what is there with the same content is left alone.
	fs.puts, fs.actives = nil, nil
	p, err = f.run(t, context.Background(), Hooks{})
	if err != nil || p.Filters == nil || *p.Filters != 2 || p.Error != "" {
		t.Fatalf("rerun = %+v, %v", p, err)
	}
	if len(fs.puts) != 0 || len(fs.actives) != 0 {
		t.Errorf("rerun wrote %v and activated %v", fs.puts, fs.actives)
	}

	// A script changed at the source since goes again.
	fs.box(sourceSieve, alice).scripts["filters"] = filtersScript + "keep;\r\n"
	if _, err := f.run(t, context.Background(), Hooks{}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(fs.puts, []string{"filters"}) || fs.box(targetSieve, alice).scripts["filters"] != filtersScript+"keep;\r\n" {
		t.Errorf("after a change at the source: wrote %v", fs.puts)
	}
}

func TestMailbox_FilterRefusedByName(t *testing.T) {
	t.Parallel()
	f, fs := sieveFixture(t)
	fs.refuse[targetSieve] = "editheader"
	fs.put(sourceSieve, alice, map[string]string{"filters": filtersScript, "moved": editScript}, "moved")
	p, err := f.run(t, context.Background(), Hooks{})
	if err != nil {
		t.Fatal(err)
	}
	if p.State != StateDone || p.Error != "" || *p.Filters != 1 || !slices.Equal(p.FiltersRefused, []string{"moved"}) {
		t.Fatalf("progress = %+v", p)
	}
	got := fs.box(targetSieve, alice)
	if got.scripts["filters"] != filtersScript || got.active != "" || len(fs.actives) != 0 {
		t.Errorf("at the bundled server: %+v; activated %v", got, fs.actives)
	}
}

func TestMailbox_FiltersFailedKeepsTheMail(t *testing.T) {
	t.Parallel()
	t.Run("source refuses the sign-in", func(t *testing.T) {
		f, fs := sieveFixture(t)
		fs.refuseLogin[sourceSieve] = true
		p, err := f.run(t, context.Background(), Hooks{})
		if err != nil {
			t.Fatal(err)
		}
		if p.State != StateDone || p.Error != ErrFiltersFailed || p.Filters != nil || p.Copied != 5 {
			t.Errorf("progress = %+v", p)
		}
	})
	t.Run("named source doesn't answer", func(t *testing.T) {
		f, fs := sieveFixture(t)
		fs.down[sourceSieve] = true
		p, err := f.run(t, context.Background(), Hooks{})
		if err != nil || p.State != StateDone || p.Error != ErrFiltersFailed {
			t.Errorf("progress = %+v, %v", p, err)
		}
	})
	t.Run("bundled server doesn't answer", func(t *testing.T) {
		f, fs := sieveFixture(t)
		fs.down[targetSieve] = true
		p, err := f.run(t, context.Background(), Hooks{})
		if err != nil || p.State != StateDone || p.Error != ErrFiltersFailed || p.Filters != nil {
			t.Errorf("progress = %+v, %v", p, err)
		}
	})
}

// namedSource makes the fixture's source answer at host, by a dialer that
// reaches the fake server whatever host is asked for.
func namedSource(t *testing.T, f *fixture, host string) {
	t.Helper()
	addr := f.source.Addr()
	f.req.Source.Host = host
	f.im.DialSource = func(ctx context.Context, network, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, network, addr)
	}
}

func TestMailbox_FiltersDiscovered(t *testing.T) {
	t.Parallel()
	t.Run("on the source host's 4190", func(t *testing.T) {
		f, fs := sieveFixture(t)
		f.req.Source.Sieve = nil
		namedSource(t, f, "imap.example.org")
		discovered := net.JoinHostPort(f.req.Source.Host, "4190")
		fs.put(discovered, alice, map[string]string{"filters": filtersScript}, "filters")
		p, err := f.run(t, context.Background(), Hooks{})
		if err != nil || p.Error != "" || p.Filters == nil || *p.Filters != 1 {
			t.Fatalf("progress = %+v, %v", p, err)
		}
		for _, cfg := range fs.logins {
			// The source's IMAP has no TLS here, so neither has its ManageSieve.
			if key(cfg) == discovered && cfg.TLSMode != imap.TLSModeNone {
				t.Errorf("discovered with %v", cfg.TLSMode)
			}
		}
	})
	t.Run("nothing there", func(t *testing.T) {
		f, fs := sieveFixture(t)
		f.req.Source.Sieve = nil
		namedSource(t, f, "imap.example.org")
		fs.down[net.JoinHostPort(f.req.Source.Host, "4190")] = true
		p, err := f.run(t, context.Background(), Hooks{})
		if err != nil || p.State != StateDone || p.Error != "" || p.Filters != nil {
			t.Errorf("progress = %+v, %v", p, err)
		}
		if len(fs.logins) != 0 {
			t.Errorf("signed in %d times", len(fs.logins))
		}
	})
	t.Run("no ManageSieve on the bundled server", func(t *testing.T) {
		f, fs := sieveFixture(t)
		f.im.TargetSieve = nil
		p, err := f.run(t, context.Background(), Hooks{})
		if err != nil || p.Filters != nil || p.Error != "" || len(fs.logins) != 0 {
			t.Errorf("progress = %+v, %v; %d sign-ins", p, err, len(fs.logins))
		}
	})
}

// A server moved to this machine is its own source: its 4190 is the bundled
// server's ManageSieve, which must not be tried with the source's login.
func TestMailbox_FiltersNotLookedForOnThisMachine(t *testing.T) {
	t.Parallel()
	notLooked := func(t *testing.T, f *fixture, fs *fakeSieve) {
		t.Helper()
		p, err := f.run(t, context.Background(), Hooks{})
		if err != nil || p.State != StateDone || p.Error != "" || p.Filters != nil || p.Copied != 5 {
			t.Errorf("progress = %+v, %v", p, err)
		}
		if len(fs.probes) != 0 || len(fs.logins) != 0 {
			t.Errorf("looked for %v, signed in %d times", fs.probes, len(fs.logins))
		}
	}
	t.Run("source on loopback", func(t *testing.T) {
		f, fs := sieveFixture(t)
		f.req.Source.Sieve = nil
		// The fixture's source is on 127.0.0.1.
		if !loopback(f.req.Source.Host) {
			t.Fatalf("source host %q", f.req.Source.Host)
		}
		notLooked(t, f, fs)
	})
	t.Run("source host is the bundled server's", func(t *testing.T) {
		f, fs := sieveFixture(t)
		f.req.Source.Sieve = nil
		namedSource(t, f, "MOX.example.com.")
		notLooked(t, f, fs)
	})
	t.Run("named on loopback still copies", func(t *testing.T) {
		f, fs := sieveFixture(t)
		f.req.Source.Sieve = &Endpoint{Host: "127.0.0.1", Port: 14190, TLS: "none"}
		fs.put("127.0.0.1:14190", alice, map[string]string{"filters": filtersScript}, "filters")
		p, err := f.run(t, context.Background(), Hooks{})
		if err != nil || p.Error != "" || p.Filters == nil || *p.Filters != 1 || len(fs.probes) != 0 {
			t.Fatalf("progress = %+v, %v; looked for %v", p, err, fs.probes)
		}
		if got := fs.box(targetSieve, alice); got == nil || got.active != "filters" {
			t.Errorf("at the bundled server: %+v", got)
		}
	})
}

func TestMayLookFor(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		source  string
		bundled Endpoint
		at      Endpoint
		want    bool
	}{
		{"another machine", "imap.example.org", Endpoint{Host: "mail.example.com", Port: 4190}, Endpoint{Host: "imap.example.org", Port: 4190}, true},
		{"source on 127.0.0.1", "127.0.0.1", Endpoint{Host: "mail.example.com", Port: 4190}, Endpoint{Host: "127.0.0.1", Port: 4190}, false},
		{"source on 127.0.0.2", "127.0.0.2", Endpoint{Host: "mail.example.com", Port: 4190}, Endpoint{Host: "127.0.0.2", Port: 4190}, false},
		{"source on ::1", "::1", Endpoint{Host: "mail.example.com", Port: 4190}, Endpoint{Host: "::1", Port: 4190}, false},
		{"source on localhost", "LocalHost", Endpoint{Host: "mail.example.com", Port: 4190}, Endpoint{Host: "LocalHost", Port: 4190}, false},
		{"the bundled host", "mail.example.com", Endpoint{Host: "mail.example.com", Port: 4190}, Endpoint{Host: "mail.example.com", Port: 4190}, false},
		{"the bundled host by another case", "Mail.Example.com.", Endpoint{Host: "mail.example.com", Port: 4190}, Endpoint{Host: "Mail.Example.com.", Port: 4190}, false},
		{"the bundled IMAP host", "imap.example.com", Endpoint{Host: "127.0.0.1", Port: 4190}, Endpoint{Host: "imap.example.com", Port: 4190}, false},
		{"the bundled host on another port", "mail.example.com", Endpoint{Host: "mail.example.com", Port: 14190}, Endpoint{Host: "mail.example.com", Port: 4190}, true},
		{"loopback bundled, another machine", "imap.example.org", Endpoint{Host: "127.0.0.1", Port: 4190}, Endpoint{Host: "imap.example.org", Port: 4190}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			bundled := c.bundled
			r := &run{
				im:  &Importer{TargetSieve: &bundled, Target: Endpoint{Host: "imap.example.com", Port: 143}},
				req: Request{Source: Source{Host: c.source, Port: 993, TLS: "tls"}},
			}
			if got := r.im.mayLookFor(r.req.Source, c.at); got != c.want {
				t.Errorf("mayLookFor(%v) = %v, want %v", c.at, got, c.want)
			}
		})
	}
}

func TestMailbox_FiltersMasterForms(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		form, username, authzid string
	}{
		{FormPercent, alice + "%admin@example.org", ""},
		{FormAsterisk, alice + "*admin@example.org", ""},
		{FormAuthzID, "admin@example.org", alice},
	} {
		t.Run(tc.form, func(t *testing.T) {
			f, fs := sieveFixture(t)
			f.req.Login = Login{Kind: KindMaster, User: "admin@example.org", Password: "master-secret", Form: tc.form, Mailboxes: []string{alice}}
			p, err := f.run(t, context.Background(), Hooks{})
			if err != nil {
				t.Fatal(err)
			}
			for _, cfg := range fs.logins {
				if key(cfg) == sourceSieve && (cfg.Username != tc.username || cfg.AuthzID != tc.authzid || cfg.Secret != "master-secret") {
					t.Errorf("source sign-in = %q as %q", cfg.Username, cfg.AuthzID)
				}
			}
			if p.Filters == nil || *p.Filters != 2 {
				t.Errorf("progress = %+v", p)
			}
		})
	}
}

func TestNormalize_SourceSieve(t *testing.T) {
	t.Parallel()
	base := func(s *Endpoint) Request {
		return Request{
			Source: Source{Host: "mail.example.org", Port: 993, TLS: "tls", Sieve: s},
			Login:  Login{Kind: KindPerMailbox, Passwords: map[string]string{alice: "x"}},
			Domain: domain,
		}
	}
	for _, tc := range []struct {
		sieve *Endpoint
		field string
	}{
		{nil, ""},
		{&Endpoint{Host: " sieve.example.org. ", Port: 4190, TLS: "starttls"}, ""},
		{&Endpoint{Host: "", Port: 4190, TLS: "starttls"}, "source.sieve.host"},
		{&Endpoint{Host: "sieve.example.org", Port: 0, TLS: "starttls"}, "source.sieve.port"},
		{&Endpoint{Host: "sieve.example.org", Port: 4190, TLS: "ssl"}, "source.sieve.tls"},
	} {
		got, err := Normalize(base(tc.sieve))
		var field *FieldError
		switch {
		case tc.field == "" && err != nil:
			t.Errorf("%+v: %v", tc.sieve, err)
		case tc.field != "" && (!errors.As(err, &field) || field.Field != tc.field):
			t.Errorf("%+v: %v, want %s", tc.sieve, err, tc.field)
		case tc.field == "" && tc.sieve != nil && got.Source.Sieve.Host != "sieve.example.org":
			t.Errorf("host = %q", got.Source.Sieve.Host)
		}
	}
}
