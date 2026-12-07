package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/sieve"
)

// memSieve is a ManageSieve server in memory: scripts by name, one active.
// A failure set on it answers the matching calls.
type memSieve struct {
	scripts map[string]string
	active  string
	ext     sieve.Extensions

	extErr    error
	listErr   error
	getErr    error
	putErr    map[string]error // by script name
	activeErr error

	calls []string // "put x", "activate x", in order
}

func newMemSieve() *memSieve {
	return &memSieve{scripts: map[string]string{}, ext: sieve.Extensions{"fileinto", "vacation", "date", "relational"}}
}

func (m *memSieve) ListScripts(context.Context, sieve.SieveConfig) ([]sieve.ScriptSummary, error) {
	if m.listErr != nil {
		return nil, m.listErr
	}
	names := make([]string, 0, len(m.scripts))
	for name := range m.scripts {
		names = append(names, name)
	}
	slices.Sort(names)
	out := make([]sieve.ScriptSummary, 0, len(names))
	for _, name := range names {
		out = append(out, sieve.ScriptSummary{Name: name, Active: name == m.active})
	}
	return out, nil
}

func (m *memSieve) GetScript(_ context.Context, _ sieve.SieveConfig, name string) (sieve.SieveScript, error) {
	if m.getErr != nil {
		return sieve.SieveScript{}, m.getErr
	}
	content, ok := m.scripts[name]
	if !ok {
		return sieve.SieveScript{}, &sieve.ScriptRejected{Name: name, Reason: "no such script", Code: "NONEXISTENT"}
	}
	return sieve.SieveScript{Name: name, Content: content, Active: name == m.active}, nil
}

func (m *memSieve) PutScript(_ context.Context, _ sieve.SieveConfig, name, content string) error {
	m.calls = append(m.calls, "put "+name)
	if err := m.putErr[name]; err != nil {
		return err
	}
	m.scripts[name] = content
	return nil
}

func (m *memSieve) DeleteScript(_ context.Context, _ sieve.SieveConfig, name string) error {
	delete(m.scripts, name)
	return nil
}

func (m *memSieve) SetActive(_ context.Context, _ sieve.SieveConfig, name string) error {
	m.calls = append(m.calls, "activate "+name)
	if m.activeErr != nil {
		return m.activeErr
	}
	m.active = name
	return nil
}

func (m *memSieve) Capabilities(context.Context, sieve.SieveConfig) (map[string]bool, error) {
	return map[string]bool{"VACATION": true}, nil
}

func (m *memSieve) Extensions(context.Context, sieve.SieveConfig) (sieve.Extensions, error) {
	return m.ext, m.extErr
}

// fakeUserReader answers GetUser with a fixed user or error.
type fakeUserReader struct {
	user auth.User
	err  error
}

func (f fakeUserReader) GetUser(context.Context, string) (auth.User, error) { return f.user, f.err }

// autoReplyTestDay is "today" on the handlers' clock in these tests.
var autoReplyTestDay = time.Date(2026, 11, 5, 12, 0, 0, 0, time.UTC)

const (
	autoReplyPath = "/api/v1/accounts/acct1/auto-reply"
	scriptsPath   = "/api/v1/accounts/acct1/sieve/scripts/"
	okAutoReply   = `{"on":true,"subject":"Away","body":"Back on the 13th.","days":7}`
)

// autoReplyEnv serves the auto-reply routes over a memSieve, for a signed-in
// alice whose account's IMAP login is her address.
type autoReplyEnv struct {
	m       *memSieve
	user    auth.User
	account auth.MailAccount
	users   UserReader
	resolve SieveConfigResolver
	now     time.Time
}

func newAutoReplyEnv() *autoReplyEnv {
	return &autoReplyEnv{
		m:       newMemSieve(),
		user:    auth.User{ID: "user1"},
		account: auth.MailAccount{ID: "acct1", IMAPUsername: "alice@example.com"},
		users:   fakeUserReader{},
		resolve: fixedSieveConfigResolver(testAccountSieveConfig),
		now:     autoReplyTestDay,
	}
}

func (e *autoReplyEnv) do(t *testing.T, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	handler := NewAutoReplyHandlers(e.m, e.resolve, e.users, WithAutoReplyClock(func() time.Time { return e.now }))
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	ctx := withAccountContext(withUserContext(req.Context(), e.user), e.account)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req.WithContext(ctx))
	return rec
}

// autoReplyBlock is the block alice's on/off auto-reply saves.
func autoReplyBlock(t *testing.T, a sieve.AutoReply) string {
	t.Helper()
	block, err := sieve.AutoReplyBlock(a, "alice@example.com")
	if err != nil {
		t.Fatalf("AutoReplyBlock: %v", err)
	}
	return block
}

var awayOn = sieve.AutoReply{On: true, Subject: "Away", Body: "Back on the 13th.", Days: 7}

// TestGetAutoReply is docs/api/filters-and-auto-reply.md#read-the-auto-reply.
func TestGetAutoReply(t *testing.T) {
	t.Parallel()
	onBlock := func(start, end string) func(*testing.T) string {
		return func(t *testing.T) string {
			a := awayOn
			a.Start, a.End = start, end
			return autoReplyBlock(t, a)
		}
	}
	const noBlock = `{"available":true,"dates":true,"on":false,"ended":false,"scheduled":false,"subject":"","body":"","days":7}`
	tests := []struct {
		name   string
		script func(*testing.T) string // the active script; nil: none
		ext    sieve.Extensions        // nil: the default set
		now    time.Time               // zero: autoReplyTestDay
		want   string
	}{
		{name: "no active script", want: noBlock},
		{
			name:   "an active script with no block",
			script: func(*testing.T) string { return "keep;\r\n" },
			want:   noBlock,
		},
		{
			name:   "no relational: no dates",
			script: func(*testing.T) string { return "keep;\r\n" },
			ext:    sieve.Extensions{"vacation", "date"},
			want:   `{"available":true,"dates":false,"on":false,"ended":false,"scheduled":false,"subject":"","body":"","days":7}`,
		},
		{
			name:   "no date: no dates",
			script: func(*testing.T) string { return "keep;\r\n" },
			ext:    sieve.Extensions{"vacation", "relational"},
			want:   `{"available":true,"dates":false,"on":false,"ended":false,"scheduled":false,"subject":"","body":"","days":7}`,
		},
		{
			name: "broken markers read as off, without the text",
			script: func(t *testing.T) string {
				return strings.TrimSuffix(autoReplyBlock(t, awayOn), "# imapio:auto-reply end\r\n")
			},
			want: noBlock,
		},
		{
			name:   "on, no dates",
			script: onBlock("", ""),
			want:   `{"available":true,"dates":true,"on":true,"ended":false,"scheduled":false,"subject":"Away","body":"Back on the 13th.","days":7}`,
		},
		{
			name:   "on, today inside the dates",
			script: onBlock("2026-11-02", "2026-11-13"),
			want:   `{"available":true,"dates":true,"on":true,"ended":false,"scheduled":false,"subject":"Away","body":"Back on the 13th.","start":"2026-11-02","end":"2026-11-13","days":7}`,
		},
		{
			name:   "end before today: ended",
			script: onBlock("2026-11-02", "2026-11-04"),
			want:   `{"available":true,"dates":true,"on":true,"ended":true,"scheduled":false,"subject":"Away","body":"Back on the 13th.","start":"2026-11-02","end":"2026-11-04","days":7}`,
		},
		{
			name:   "end today: not ended",
			script: onBlock("", "2026-11-05"),
			want:   `{"available":true,"dates":true,"on":true,"ended":false,"scheduled":false,"subject":"Away","body":"Back on the 13th.","end":"2026-11-05","days":7}`,
		},
		{
			name:   "start after today: scheduled",
			script: onBlock("2026-11-06", ""),
			want:   `{"available":true,"dates":true,"on":true,"ended":false,"scheduled":true,"subject":"Away","body":"Back on the 13th.","start":"2026-11-06","days":7}`,
		},
		{
			name:   "start today: not scheduled",
			script: onBlock("2026-11-05", ""),
			want:   `{"available":true,"dates":true,"on":true,"ended":false,"scheduled":false,"subject":"Away","body":"Back on the 13th.","start":"2026-11-05","days":7}`,
		},
		{
			name: "off is neither ended nor scheduled, and keeps the text",
			script: func(t *testing.T) string {
				return autoReplyBlock(t, sieve.AutoReply{Subject: "Away", Body: "Back.", Start: "2026-11-01", End: "2026-11-02", Days: 3})
			},
			want: `{"available":true,"dates":true,"on":false,"ended":false,"scheduled":false,"subject":"Away","body":"Back.","start":"2026-11-01","end":"2026-11-02","days":3}`,
		},
		{
			name:   "ended is read in UTC, not the clock's zone",
			script: onBlock("", "2026-11-05"),
			now:    time.Date(2026, 11, 5, 23, 30, 0, 0, time.FixedZone("west", -5*60*60)), // 04:30 on the 6th in UTC
			want:   `{"available":true,"dates":true,"on":true,"ended":true,"scheduled":false,"subject":"Away","body":"Back on the 13th.","end":"2026-11-05","days":7}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newAutoReplyEnv()
			if tt.ext != nil {
				e.m.ext = tt.ext
			}
			if !tt.now.IsZero() {
				e.now = tt.now
			}
			if tt.script != nil {
				e.m.scripts["mine"] = tt.script(t)
				e.m.active = "mine"
			}
			rec := e.do(t, http.MethodGet, autoReplyPath, "")
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d; body = %s", rec.Code, rec.Body.String())
			}
			if got := strings.TrimSpace(rec.Body.String()); got != tt.want {
				t.Fatalf("body =\n%s\nwant\n%s", got, tt.want)
			}
		})
	}
}

// TestGetAutoReply_Unavailable: `available: false` is the whole body.
func TestGetAutoReply_Unavailable(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		setup func(*autoReplyEnv)
	}{
		{name: "no Sieve server", setup: func(e *autoReplyEnv) { e.resolve = notConfiguredResolver }},
		{name: "no vacation", setup: func(e *autoReplyEnv) { e.m.ext = sieve.Extensions{"fileinto", "date", "relational"} }},
		{name: "no extensions", setup: func(e *autoReplyEnv) { e.m.ext = sieve.Extensions{} }},
		{name: "no ManageSieve", setup: func(e *autoReplyEnv) { e.m.extErr = &sieve.ErrUnsupported{Capability: "ManageSieve"} }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newAutoReplyEnv()
			tt.setup(e)
			rec := e.do(t, http.MethodGet, autoReplyPath, "")
			if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"available":false}` {
				t.Fatalf("status %d body %s, want 200 {\"available\":false}", rec.Code, rec.Body.String())
			}
		})
	}
}

// TestPutAutoReply_Block is the block table's Saved rows through the route:
// where the block lands, what gets activated, and the GET shape as read back.
func TestPutAutoReply_Block(t *testing.T) {
	t.Parallel()
	block := autoReplyBlock(t, awayOn)
	tests := []struct {
		name       string
		scripts    map[string]string
		active     string
		wantActive string
		wantScript string // the active script afterwards
		wantOthers map[string]string
		wantCalls  []string
	}{
		{
			name:       "none active: a new script imapio, the block only, activated",
			wantActive: "imapio",
			wantScript: block,
			wantCalls:  []string{"put imapio", "activate imapio"},
		},
		{
			name:       "none active, a script of another name is left alone",
			scripts:    map[string]string{"mine": "keep;\r\n"},
			wantActive: "imapio",
			wantScript: block,
			wantOthers: map[string]string{"mine": "keep;\r\n"},
			wantCalls:  []string{"put imapio", "activate imapio"},
		},
		{
			name:       "none active, an old imapio script keeps what it holds",
			scripts:    map[string]string{"imapio": "keep;\r\n"},
			wantActive: "imapio",
			wantScript: block + "keep;\r\n",
			wantCalls:  []string{"put imapio", "activate imapio"},
		},
		{
			name:       "a require, then a rule",
			scripts:    map[string]string{"mine": "require [\"fileinto\"];\r\nif true { fileinto \"X\"; }"},
			active:     "mine",
			wantActive: "mine",
			wantScript: "require [\"fileinto\"];\r\n" + block + "if true { fileinto \"X\"; }",
			wantCalls:  []string{"put mine"},
		},
		{
			name:       "a comment, two requires, then keep",
			scripts:    map[string]string{"mine": "# my rules\r\nrequire \"fileinto\";\r\nrequire \"imap4flags\";\r\nkeep;"},
			active:     "mine",
			wantActive: "mine",
			wantScript: "# my rules\r\nrequire \"fileinto\";\r\nrequire \"imap4flags\";\r\n" + block + "keep;",
			wantCalls:  []string{"put mine"},
		},
		{
			name:       "a block already there is replaced",
			scripts:    map[string]string{"mine": autoReplyBlock(t, sieve.AutoReply{Subject: "Old", Body: "Old.", Days: 1}) + "keep;\r\n"},
			active:     "mine",
			wantActive: "mine",
			wantScript: block + "keep;\r\n",
			wantCalls:  []string{"put mine"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newAutoReplyEnv()
			for name, content := range tt.scripts {
				e.m.scripts[name] = content
			}
			e.m.active = tt.active

			rec := e.do(t, http.MethodPut, autoReplyPath, okAutoReply)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d; body = %s", rec.Code, rec.Body.String())
			}
			want := `{"available":true,"dates":true,"on":true,"ended":false,"scheduled":false,"subject":"Away","body":"Back on the 13th.","days":7}`
			if got := strings.TrimSpace(rec.Body.String()); got != want {
				t.Fatalf("body =\n%s\nwant\n%s", got, want)
			}
			if e.m.active != tt.wantActive {
				t.Fatalf("active = %q, want %q", e.m.active, tt.wantActive)
			}
			if got := e.m.scripts[tt.wantActive]; got != tt.wantScript {
				t.Fatalf("script =\n%q\nwant\n%q", got, tt.wantScript)
			}
			for name, content := range tt.wantOthers {
				if e.m.scripts[name] != content {
					t.Fatalf("script %s = %q, want %q", name, e.m.scripts[name], content)
				}
			}
			if !slices.Equal(e.m.calls, tt.wantCalls) {
				t.Fatalf("calls = %v, want %v", e.m.calls, tt.wantCalls)
			}
		})
	}
}

// TestPutAutoReply_OffKeepsTheText is the table's "script with block, off"
// row: `if false {`, the same text, and GET still returns it.
func TestPutAutoReply_OffKeepsTheText(t *testing.T) {
	t.Parallel()
	e := newAutoReplyEnv()
	e.m.scripts["mine"] = autoReplyBlock(t, awayOn) + "keep;\r\n"
	e.m.active = "mine"

	rec := e.do(t, http.MethodPut, autoReplyPath, `{"on":false,"subject":"Away","body":"Back on the 13th.","days":7}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; body = %s", rec.Code, rec.Body.String())
	}
	off := awayOn
	off.On = false
	if want := autoReplyBlock(t, off) + "keep;\r\n"; e.m.scripts["mine"] != want {
		t.Fatalf("script =\n%q\nwant\n%q", e.m.scripts["mine"], want)
	}
	if !strings.Contains(e.m.scripts["mine"], "if false {\r\n") {
		t.Fatalf("test is not `if false`:\n%s", e.m.scripts["mine"])
	}
	got := decodeBody(t, e.do(t, http.MethodGet, autoReplyPath, ""))
	if got["on"] != false || got["subject"] != "Away" || got["body"] != "Back on the 13th." {
		t.Fatalf("GET = %v, want off with the text", got)
	}
}

// TestPutAutoReply_Dates: dates reach the block, and read back.
func TestPutAutoReply_Dates(t *testing.T) {
	t.Parallel()
	e := newAutoReplyEnv()
	rec := e.do(t, http.MethodPut, autoReplyPath, `{"on":true,"subject":"Away","body":"Back.","start":"2026-11-02","end":"2026-11-13","days":7}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; body = %s", rec.Code, rec.Body.String())
	}
	got := decodeBody(t, rec)
	if got["start"] != "2026-11-02" || got["end"] != "2026-11-13" {
		t.Fatalf("read back %v", got)
	}
	script := e.m.scripts["imapio"]
	for _, want := range []string{`currentdate :value "ge" "date" "2026-11-02"`, `currentdate :value "le" "date" "2026-11-13"`, `require ["vacation", "date", "relational"];`} {
		if !strings.Contains(script, want) {
			t.Errorf("script lacks %q:\n%s", want, script)
		}
	}
}

// TestPutAutoReply_Validation is §1's 400 list, with the values on each side
// of every limit.
func TestPutAutoReply_Validation(t *testing.T) {
	t.Parallel()
	put := func(subject, body string, days int, extra string) string {
		s, err := json.Marshal(subject)
		if err != nil {
			t.Fatal(err)
		}
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		d, err := json.Marshal(days)
		if err != nil {
			t.Fatal(err)
		}
		return `{"on":true,"subject":` + string(s) + `,"body":` + string(b) + `,"days":` + string(d) + extra + `}`
	}
	noDates := sieve.Extensions{"vacation"}
	tests := []struct {
		name   string
		body   string
		ext    sieve.Extensions
		wantOK bool
	}{
		{name: "smallest valid", body: put("s", "b", 1, ""), wantOK: true},
		{name: "subject empty", body: put("", "b", 7, "")},
		{name: "subject with LF", body: put("a\nb", "b", 7, "")},
		{name: "subject with CR", body: put("a\rb", "b", 7, "")},
		{name: "subject 200 characters", body: put(strings.Repeat("s", 200), "b", 7, ""), wantOK: true},
		{name: "subject 201 characters", body: put(strings.Repeat("s", 201), "b", 7, "")},
		{name: "subject counted in characters, not bytes", body: put(strings.Repeat("é", 200), "b", 7, ""), wantOK: true},
		{name: "body empty", body: put("s", "", 7, "")},
		{name: "body 4,000 characters", body: put("s", strings.Repeat("b", 4000), 7, ""), wantOK: true},
		{name: "body 4,001 characters", body: put("s", strings.Repeat("b", 4001), 7, "")},
		{name: "body counted in characters, not bytes", body: put("s", strings.Repeat("é", 4000), 7, ""), wantOK: true},
		{name: "body with line breaks", body: put("s", "one\r\ntwo", 7, ""), wantOK: true},
		{name: "days 0", body: put("s", "b", 0, "")},
		{name: "days 30", body: put("s", "b", 30, ""), wantOK: true},
		{name: "days 31", body: put("s", "b", 31, "")},
		{name: "days negative", body: put("s", "b", -1, "")},
		{name: "days missing", body: `{"on":true,"subject":"s","body":"b"}`},
		{name: "start not a date", body: put("s", "b", 7, `,"start":"tomorrow"`)},
		{name: "start without padding", body: put("s", "b", 7, `,"start":"2026-1-2"`)},
		{name: "start not a real day", body: put("s", "b", 7, `,"start":"2026-02-30"`)},
		{name: "end with a time", body: put("s", "b", 7, `,"end":"2026-11-13T00:00:00Z"`)},
		{name: "end month 13", body: put("s", "b", 7, `,"end":"2026-13-01"`)},
		{name: "start after end", body: put("s", "b", 7, `,"start":"2026-11-14","end":"2026-11-13"`)},
		{name: "start and end the same day", body: put("s", "b", 7, `,"start":"2026-11-13","end":"2026-11-13"`), wantOK: true},
		{name: "null dates are no dates", body: put("s", "b", 7, `,"start":null,"end":null`), wantOK: true},
		{name: "start when dates is false", body: put("s", "b", 7, `,"start":"2026-11-02"`), ext: noDates},
		{name: "end when dates is false", body: put("s", "b", 7, `,"end":"2026-11-13"`), ext: noDates},
		{name: "no dates when dates is false", body: put("s", "b", 7, ""), ext: noDates, wantOK: true},
		{name: "off is checked the same", body: `{"on":false,"subject":"","body":"b","days":7}`},
		{name: "not JSON", body: `{`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newAutoReplyEnv()
			if tt.ext != nil {
				e.m.ext = tt.ext
			}
			rec := e.do(t, http.MethodPut, autoReplyPath, tt.body)
			if tt.wantOK {
				if rec.Code != http.StatusOK {
					t.Fatalf("status = %d; body = %s", rec.Code, rec.Body.String())
				}
				return
			}
			if rec.Code != http.StatusBadRequest || decodeBody(t, rec)["error"] != "invalid_request" {
				t.Fatalf("status %d body %s, want 400 invalid_request", rec.Code, rec.Body.String())
			}
			if len(e.m.calls) != 0 {
				t.Fatalf("calls = %v, want nothing written", e.m.calls)
			}
		})
	}
}

// TestPutAutoReply_Address: :from and :addresses are the account's address,
// with the IMAP username as the fallback when it is an address.
func TestPutAutoReply_Address(t *testing.T) {
	t.Parallel()
	bob := "bob@example.com"
	tests := []struct {
		name    string
		user    auth.User
		account auth.MailAccount
		users   fakeUserReader
		want    string // "" means none
		wantErr int
	}{
		{name: "another account: its IMAP username", user: auth.User{ID: "user1"}, account: auth.MailAccount{ID: "a", IMAPUsername: "alice@example.com"}, want: "alice@example.com"},
		{name: "another account, a login that is no address: left out", user: auth.User{ID: "user1"}, account: auth.MailAccount{ID: "a", IMAPUsername: "alice"}, want: ""},
		{name: "primary: the sign-in address in the token", user: auth.User{ID: "user1", SignInAddress: &bob}, account: auth.MailAccount{ID: "a", IMAPUsername: "alice", IsPrimary: true}, want: bob},
		{name: "primary: the stored sign-in address", user: auth.User{ID: "user1"}, users: fakeUserReader{user: auth.User{SignInAddress: &bob}}, account: auth.MailAccount{ID: "a", IMAPUsername: "alice", IsPrimary: true}, want: bob},
		{name: "primary without one: the IMAP username", user: auth.User{ID: "user1"}, account: auth.MailAccount{ID: "a", IMAPUsername: "alice@example.com", IsPrimary: true}, want: "alice@example.com"},
		{name: "the user can't be read", user: auth.User{ID: "user1"}, users: fakeUserReader{err: errors.New("db down")}, account: auth.MailAccount{ID: "a", IsPrimary: true}, wantErr: http.StatusInternalServerError},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newAutoReplyEnv()
			e.user, e.account, e.users = tt.user, tt.account, tt.users
			rec := e.do(t, http.MethodPut, autoReplyPath, okAutoReply)
			if tt.wantErr != 0 {
				if rec.Code != tt.wantErr {
					t.Fatalf("status = %d, want %d", rec.Code, tt.wantErr)
				}
				return
			}
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d; body = %s", rec.Code, rec.Body.String())
			}
			script := e.m.scripts["imapio"]
			if tt.want == "" {
				if strings.Contains(script, ":from") || strings.Contains(script, ":addresses") {
					t.Fatalf("script names an address:\n%s", script)
				}
				return
			}
			want := `:from "` + tt.want + `" :addresses ["` + tt.want + `"]`
			if !strings.Contains(script, want) {
				t.Fatalf("script lacks %s:\n%s", want, script)
			}
		})
	}
}

// TestAutoReply_Errors: every failure's status, code and fixed message, on
// both verbs where it can happen.
func TestAutoReply_Errors(t *testing.T) {
	t.Parallel()
	dial := &sieve.ErrUnavailable{Err: errors.New("dial tcp 192.0.2.7:4190: connection refused")}
	reauth := &sieve.ErrReauthRequired{Err: errors.New("NO [AUTHENTICATIONFAILED] mail.example.net rejected")}
	refused := &sieve.ScriptRejected{Name: "imapio", Reason: "mail.example.net: quota exceeded"}
	tests := []struct {
		name        string
		method      string
		setup       func(*autoReplyEnv)
		wantStatus  int
		wantCode    string
		wantMessage string
	}{
		{"PUT, no Sieve server", http.MethodPut, func(e *autoReplyEnv) { e.resolve = notConfiguredResolver }, 404, "sieve_not_configured", "No filter server for this account"},
		{"PUT, no vacation", http.MethodPut, func(e *autoReplyEnv) { e.m.ext = sieve.Extensions{"fileinto"} }, 422, "unsupported_extension", msgMailUnsupported},
		{"PUT, no ManageSieve", http.MethodPut, func(e *autoReplyEnv) { e.m.extErr = &sieve.ErrUnsupported{Capability: "ManageSieve"} }, 422, "unsupported_extension", msgMailUnsupported},
		{"PUT, server down", http.MethodPut, func(e *autoReplyEnv) { e.m.extErr = dial }, 502, "imap_unavailable", mailServerUnavailableMessage},
		{"PUT, sign-in refused", http.MethodPut, func(e *autoReplyEnv) { e.m.extErr = reauth }, 409, "reauth_required", msgMailSignIn},
		{"PUT, list fails", http.MethodPut, func(e *autoReplyEnv) { e.m.listErr = dial }, 502, "imap_unavailable", mailServerUnavailableMessage},
		{"PUT, script refused", http.MethodPut, func(e *autoReplyEnv) { e.m.putErr = map[string]error{"imapio": refused} }, 422, "script_rejected", "The mail server rejected the auto-reply"},
		{"PUT, activate fails", http.MethodPut, func(e *autoReplyEnv) { e.m.activeErr = dial }, 502, "imap_unavailable", mailServerUnavailableMessage},
		{"PUT, resolver fails", http.MethodPut, func(e *autoReplyEnv) {
			e.resolve = func(context.Context, string) (sieve.SieveConfig, error) {
				return sieve.SieveConfig{}, errors.New("db down")
			}
		}, 500, "internal_error", internalErrorMessage},
		{"GET, server down", http.MethodGet, func(e *autoReplyEnv) { e.m.extErr = dial }, 502, "imap_unavailable", mailServerUnavailableMessage},
		{"GET, sign-in refused", http.MethodGet, func(e *autoReplyEnv) { e.m.extErr = reauth }, 409, "reauth_required", msgMailSignIn},
		{"GET, read fails", http.MethodGet, func(e *autoReplyEnv) {
			e.m.scripts["mine"], e.m.active, e.m.getErr = "keep;", "mine", dial
		}, 502, "imap_unavailable", mailServerUnavailableMessage},
		{"GET, resolver fails", http.MethodGet, func(e *autoReplyEnv) {
			e.resolve = func(context.Context, string) (sieve.SieveConfig, error) {
				return sieve.SieveConfig{}, errors.New("db down")
			}
		}, 500, "internal_error", internalErrorMessage},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newAutoReplyEnv()
			tt.setup(e)
			body := ""
			if tt.method == http.MethodPut {
				body = okAutoReply
			}
			rec := e.do(t, tt.method, autoReplyPath, body)
			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d; body = %s", rec.Code, tt.wantStatus, rec.Body.String())
			}
			got := decodeBody(t, rec)
			if got["error"] != tt.wantCode || got["message"] != tt.wantMessage {
				t.Fatalf("body = %v, want %s / %s", got, tt.wantCode, tt.wantMessage)
			}
			assertNoServerName(t, rec.Body.String())
		})
	}
}

func TestPutAutoReply_NoUser(t *testing.T) {
	t.Parallel()
	handler := NewAutoReplyHandlers(newMemSieve(), fixedSieveConfigResolver(testAccountSieveConfig), fakeUserReader{})
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, autoReplyPath, strings.NewReader(okAutoReply)))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}

// TestScriptRoutes_Block is docs/api/filters-and-auto-reply.md#test-vectors-script-routes: the
// Filters panel never sees the block, and it follows the active script.
func TestScriptRoutes_Block(t *testing.T) {
	t.Parallel()
	block := autoReplyBlock(t, awayOn)
	const mine = "require \"fileinto\";\r\nkeep;\r\n"
	mineWithBlock := "require \"fileinto\";\r\n"

	do := func(t *testing.T, m *memSieve, method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		return doSieveRequest(t, NewSieveHandlers(m, fixedSieveConfigResolver(testAccountSieveConfig)), method, path, []byte(body))
	}

	t.Run("GET returns the content without the block", func(t *testing.T) {
		m := newMemSieve()
		m.scripts["mine"], m.active = mineWithBlock+block+"keep;\r\n", "mine"
		rec := do(t, m, http.MethodGet, scriptsPath+"mine", "")
		var got scriptResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("decode %s: %v", rec.Body.String(), err)
		}
		if rec.Code != http.StatusOK || got.Content != mine || !got.Active {
			t.Fatalf("status %d, got %+v; want the script without its block", rec.Code, got)
		}
	})

	t.Run("PUT on the active script re-inserts the block", func(t *testing.T) {
		m := newMemSieve()
		m.scripts["mine"], m.active = mineWithBlock+block+"keep;\r\n", "mine"
		rec := do(t, m, http.MethodPut, scriptsPath+"mine", "require \"fileinto\";\r\ndiscard;\r\n")
		if rec.Code != http.StatusNoContent {
			t.Fatalf("status = %d; body = %s", rec.Code, rec.Body.String())
		}
		if want := "require \"fileinto\";\r\n" + block + "discard;\r\n"; m.scripts["mine"] != want {
			t.Fatalf("script =\n%q\nwant\n%q", m.scripts["mine"], want)
		}
	})

	t.Run("PUT on another script doesn't touch the block", func(t *testing.T) {
		m := newMemSieve()
		m.scripts["mine"], m.scripts["other"], m.active = block, "keep;\r\n", "mine"
		rec := do(t, m, http.MethodPut, scriptsPath+"other", "discard;\r\n")
		if rec.Code != http.StatusNoContent {
			t.Fatalf("status = %d; body = %s", rec.Code, rec.Body.String())
		}
		if m.scripts["other"] != "discard;\r\n" || m.scripts["mine"] != block {
			t.Fatalf("scripts = %q", m.scripts)
		}
	})

	t.Run("PUT with no block anywhere stores what was sent", func(t *testing.T) {
		m := newMemSieve()
		m.scripts["mine"], m.active = "keep;\r\n", "mine"
		rec := do(t, m, http.MethodPut, scriptsPath+"mine", "discard;\r\n")
		if rec.Code != http.StatusNoContent || m.scripts["mine"] != "discard;\r\n" {
			t.Fatalf("status %d, script %q", rec.Code, m.scripts["mine"])
		}
	})

	t.Run("PUT fails when the active script can't be read: the block isn't lost", func(t *testing.T) {
		m := newMemSieve()
		m.scripts["mine"], m.active = block, "mine"
		m.getErr = &sieve.ErrUnavailable{Err: errors.New("dial tcp 192.0.2.7:4190: connection refused")}
		rec := do(t, m, http.MethodPut, scriptsPath+"mine", "discard;\r\n")
		if rec.Code != http.StatusBadGateway || m.scripts["mine"] != block {
			t.Fatalf("status %d, script %q; want 502 and the script unchanged", rec.Code, m.scripts["mine"])
		}
	})

	t.Run("activate moves the block to the newly active script", func(t *testing.T) {
		m := newMemSieve()
		m.scripts["mine"], m.scripts["other"], m.active = mineWithBlock+block+"keep;\r\n", "require \"imap4flags\";\r\ndiscard;\r\n", "mine"
		rec := do(t, m, http.MethodPost, scriptsPath+"other/activate", "")
		if rec.Code != http.StatusNoContent {
			t.Fatalf("status = %d; body = %s", rec.Code, rec.Body.String())
		}
		if m.active != "other" {
			t.Fatalf("active = %q", m.active)
		}
		if want := "require \"imap4flags\";\r\n" + block + "discard;\r\n"; m.scripts["other"] != want {
			t.Fatalf("new script =\n%q\nwant\n%q", m.scripts["other"], want)
		}
		if m.scripts["mine"] != mine {
			t.Fatalf("old script = %q, want it without the block", m.scripts["mine"])
		}
		// The new script has the block before it goes live, so a reply is
		// never missed; the old one loses it last.
		if want := []string{"put other", "activate other", "put mine"}; !slices.Equal(m.calls, want) {
			t.Fatalf("calls = %v, want %v", m.calls, want)
		}
	})

	t.Run("activate: a failure clearing the old script doesn't fail it", func(t *testing.T) {
		m := newMemSieve()
		m.scripts["mine"], m.scripts["other"], m.active = block, "discard;\r\n", "mine"
		m.putErr = map[string]error{"mine": errors.New("NO")}
		rec := do(t, m, http.MethodPost, scriptsPath+"other/activate", "")
		if rec.Code != http.StatusNoContent || m.active != "other" {
			t.Fatalf("status %d, active %q", rec.Code, m.active)
		}
	})

	t.Run("activate: the new script refused, nothing changes", func(t *testing.T) {
		m := newMemSieve()
		m.scripts["mine"], m.scripts["other"], m.active = block, "discard;\r\n", "mine"
		m.putErr = map[string]error{"other": &sieve.ScriptRejected{Name: "other", Reason: "too large"}}
		rec := do(t, m, http.MethodPost, scriptsPath+"other/activate", "")
		if rec.Code != http.StatusUnprocessableEntity || m.active != "mine" || m.scripts["mine"] != block {
			t.Fatalf("status %d, active %q, script %q", rec.Code, m.active, m.scripts["mine"])
		}
	})

	t.Run("activate with no block just activates", func(t *testing.T) {
		m := newMemSieve()
		m.scripts["mine"], m.scripts["other"], m.active = "keep;\r\n", "discard;\r\n", "mine"
		rec := do(t, m, http.MethodPost, scriptsPath+"other/activate", "")
		if want := []string{"activate other"}; rec.Code != http.StatusNoContent || !slices.Equal(m.calls, want) {
			t.Fatalf("status %d, calls %v, want %v", rec.Code, m.calls, want)
		}
	})

	t.Run("activating the active script changes no content", func(t *testing.T) {
		m := newMemSieve()
		m.scripts["mine"], m.active = block, "mine"
		rec := do(t, m, http.MethodPost, scriptsPath+"mine/activate", "")
		if want := []string{"activate mine"}; rec.Code != http.StatusNoContent || !slices.Equal(m.calls, want) || m.scripts["mine"] != block {
			t.Fatalf("status %d, calls %v, script %q", rec.Code, m.calls, m.scripts["mine"])
		}
	})

	t.Run("deactivating leaves no active script, so the auto-reply reads as off", func(t *testing.T) {
		e := newAutoReplyEnv()
		e.m.scripts["mine"], e.m.active = block, "mine"
		rec := do(t, e.m, http.MethodPost, scriptsPath+deactivateAllName+"/activate", "")
		if rec.Code != http.StatusNoContent || e.m.active != "" {
			t.Fatalf("status %d, active %q", rec.Code, e.m.active)
		}
		if e.m.scripts["mine"] != block {
			t.Fatalf("script = %q, want the block left in it, inert", e.m.scripts["mine"])
		}
		got := decodeBody(t, e.do(t, http.MethodGet, autoReplyPath, ""))
		if got["on"] != false || got["subject"] != "" {
			t.Fatalf("GET = %v, want off", got)
		}
	})
}
