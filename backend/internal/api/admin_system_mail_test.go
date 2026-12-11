package api

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	sasl "github.com/emersion/go-sasl"
	gosmtp "github.com/emersion/go-smtp"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/eigenpost/webmail/backend/internal/settings"
	"github.com/eigenpost/webmail/backend/internal/smtp"
)

// serverReply is what the fake server says when it refuses something; it
// must never reach the administrator's screen.
const serverReply = "5.7.1 relay policy example-internal-detail"

// mailSink is a fake SMTP server that signs in bob@example.com with
// "s3cret" and keeps what it is sent. It refuses whichever step is asked.
type mailSink struct {
	addr string

	mu         sync.Mutex
	refuse     string // "mail", "rcpt" or "data"
	signIns    []string
	from, to   string
	data       string
	deliveries int
}

func (s *mailSink) refuseAt(step string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refuse = step
}

func (s *mailSink) refusing(step string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.refuse == step {
		return &gosmtp.SMTPError{Code: 550, EnhancedCode: gosmtp.EnhancedCode{5, 7, 1}, Message: serverReply}
	}
	return nil
}

// startMailSink listens on a free local port, behind TLS with a certificate
// no client trusts when cert is set.
func startMailSink(t *testing.T, cert *tls.Certificate) *mailSink {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if cert != nil {
		ln = tls.NewListener(ln, &tls.Config{Certificates: []tls.Certificate{*cert}})
	}
	sink := &mailSink{addr: ln.Addr().String()}
	srv := gosmtp.NewServer(sinkBackend{sink})
	srv.Domain = "localhost"
	srv.AllowInsecureAuth = true
	srv.ReadTimeout, srv.WriteTimeout = 10*time.Second, 10*time.Second
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := srv.Serve(ln); err != nil && !errors.Is(err, gosmtp.ErrServerClosed) && !errors.Is(err, net.ErrClosed) {
			t.Errorf("fake SMTP server: %v", err)
		}
	}()
	t.Cleanup(func() {
		if err := srv.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
			t.Errorf("fake SMTP server close: %v", err)
		}
		// Serve may not have taken the listener yet, so Close may not
		// have closed it; closing it here ends Serve either way.
		if err := ln.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
			t.Errorf("fake SMTP listener close: %v", err)
		}
		<-done
	})
	return sink
}

func (s *mailSink) got() (signIns []string, from, to, data string, deliveries int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.signIns...), s.from, s.to, s.data, s.deliveries
}

type sinkBackend struct{ sink *mailSink }

func (b sinkBackend) NewSession(*gosmtp.Conn) (gosmtp.Session, error) {
	return &sinkSession{sink: b.sink}, nil
}

type sinkSession struct {
	sink   *mailSink
	authed bool
}

func (s *sinkSession) AuthMechanisms() []string { return []string{sasl.Plain} }

func (s *sinkSession) Auth(string) (sasl.Server, error) {
	return sasl.NewPlainServer(func(_, username, password string) error {
		s.sink.mu.Lock()
		s.sink.signIns = append(s.sink.signIns, username+":"+password)
		s.sink.mu.Unlock()
		if username != "bob@example.com" || password != "s3cret" {
			return &gosmtp.SMTPError{Code: 535, EnhancedCode: gosmtp.EnhancedCode{5, 7, 8}, Message: serverReply}
		}
		s.authed = true
		return nil
	}), nil
}

func (s *sinkSession) Mail(from string, _ *gosmtp.MailOptions) error {
	if !s.authed {
		return gosmtp.ErrAuthRequired
	}
	if err := s.sink.refusing("mail"); err != nil {
		return err
	}
	s.sink.mu.Lock()
	s.sink.from = from
	s.sink.mu.Unlock()
	return nil
}

func (s *sinkSession) Rcpt(to string, _ *gosmtp.RcptOptions) error {
	if err := s.sink.refusing("rcpt"); err != nil {
		return err
	}
	s.sink.mu.Lock()
	s.sink.to = to
	s.sink.mu.Unlock()
	return nil
}

func (s *sinkSession) Data(r io.Reader) error {
	b, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	if err := s.sink.refusing("data"); err != nil {
		return err
	}
	s.sink.mu.Lock()
	s.sink.data = string(b)
	s.sink.deliveries++
	s.sink.mu.Unlock()
	return nil
}

func (s *sinkSession) Reset() {}

func (s *sinkSession) Logout() error { return nil }

// mailTestAuth sends the test as the accounts do: to alice, the
// administrator, at her sign-in address.
type mailTestAuth struct{}

func (mailTestAuth) TestSystemMail(ctx context.Context, userID string, mailer auth.SystemMailer) error {
	if userID != adminID {
		return auth.ErrNotAdministrator
	}
	return mailer.SendSystemMail(ctx, "alice@example.com", auth.SystemMessage{
		Subject: "Test message", Lead: "Your sender works.", Account: "alice@example.com",
	})
}

type mailTestFixture struct {
	t        *testing.T
	store    *settings.Store
	rows     *memSettingRows
	activity *memActivity
	handler  http.Handler
	// dialTo is where every connection goes, whatever host is named.
	dialTo string
	tried  []settings.SystemMailTrial
}

func newMailTestFixture(t *testing.T, yaml string) *mailTestFixture {
	t.Helper()
	f := &mailTestFixture{t: t, activity: &memActivity{}}
	_, f.store, f.rows = newSettingsStore(t, yaml)
	f.handler = NewSettingsAdminHandlers(SettingsAdmin{
		Auth: &mailAdminAuth{}, Settings: f.store, Activity: f.activity, MailTest: mailTestAuth{},
		SenderFor: func(trial settings.SystemMailTrial) auth.SystemMailer {
			f.tried = append(f.tried, trial)
			dial := func(ctx context.Context, network, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, network, f.dialTo)
			}
			return &auth.SMTPSystemMailer{
				Client: &smtp.Client{},
				Config: smtp.SMTPConfig{
					Host: trial.Mailbox.Server.Host, Port: trial.Mailbox.Server.Port,
					TLSMode:  imap.TLSMode(trial.Mailbox.Server.TLS),
					Username: trial.Mailbox.Username, Secret: trial.Secret, TokenAuth: trial.Token,
					Dial: dial,
				},
				From: trial.Mailbox.From,
			}
		},
	})
	return f
}

const mailTestPath = "/api/v1/admin/settings/systemMail/test"

func (f *mailTestFixture) post(body string) (int, map[string]any, http.Header) {
	f.t.Helper()
	req := httptest.NewRequest("POST", mailTestPath, strings.NewReader(body))
	req = req.WithContext(withUserContext(req.Context(), auth.User{ID: adminID}))
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	var out map[string]any
	if rec.Body.Len() > 0 {
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			f.t.Fatalf("%v: %s", err, rec.Body)
		}
	}
	return rec.Code, out, rec.Header()
}

// fullSender is a whole sender in the body, nothing taken from the setting.
const fullSender = `{"address":"Mail <no-reply@example.com>","smtp":{"host":"smtp.example.com","port":587,"tls":"none"},"username":"bob@example.com","password":"s3cret"}`

func TestSystemMailTest_Sends(t *testing.T) {
	t.Parallel()
	f := newMailTestFixture(t, "webmail: \"https://mail.example.com\"\n")
	sink := startMailSink(t, nil)
	f.dialTo = sink.addr
	if status, out, _ := f.post(fullSender); status != http.StatusNoContent {
		t.Fatalf("= %d %v", status, out)
	}
	_, from, to, data, n := sink.got()
	if n != 1 || from != "no-reply@example.com" || to != "alice@example.com" {
		t.Fatalf("delivered %d from %q to %q", n, from, to)
	}
	if !strings.Contains(data, "Subject: Test message") {
		t.Errorf("message:\n%s", data)
	}
	if len(f.activity.entries) != 1 || f.activity.entries[0].Action != "settings.systemMail.test" {
		t.Errorf("activity = %+v", f.activity.entries)
	}
	// Nothing is kept: the setting is still the default.
	if len(f.rows.rows) != 0 {
		t.Errorf("rows = %v", f.rows.rows)
	}
	if e, err := f.store.Get("systemMail"); err != nil || e.Source != settings.SourceDefault {
		t.Errorf("systemMail = %+v, %v", e, err)
	}
}

func TestSystemMailTest_Stages(t *testing.T) {
	t.Parallel()
	cert := httptest.NewUnstartedServer(nil)
	cert.StartTLS()
	untrusted := cert.TLS.Certificates[0]
	cert.Close()

	for _, tc := range []struct {
		name   string
		cert   *tls.Certificate
		down   bool
		refuse string
		body   string
		stage  string
	}{
		{name: "nothing listening", down: true, body: fullSender, stage: "connect"},
		{name: "TLS asked of a plain server", body: strings.Replace(fullSender, `"none"`, `"tls"`, 1), stage: "tls"},
		{name: "STARTTLS not offered", body: strings.Replace(fullSender, `"none"`, `"starttls"`, 1), stage: "tls"},
		{name: "certificate not trusted", cert: &untrusted, body: strings.Replace(fullSender, `"none"`, `"tls"`, 1), stage: "tls"},
		{name: "password refused", body: strings.Replace(fullSender, "s3cret", "wrong", 1), stage: "auth"},
		{name: "MAIL FROM refused", refuse: "mail", body: fullSender, stage: "send"},
		{name: "RCPT refused", refuse: "rcpt", body: fullSender, stage: "send"},
		{name: "DATA refused", refuse: "data", body: fullSender, stage: "send"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newMailTestFixture(t, "webmail: \"https://mail.example.com\"\n")
			sink := startMailSink(t, tc.cert)
			f.dialTo = sink.addr
			if tc.down {
				ln, err := net.Listen("tcp", "127.0.0.1:0")
				if err != nil {
					t.Fatal(err)
				}
				f.dialTo = ln.Addr().String()
				if err := ln.Close(); err != nil {
					t.Fatal(err)
				}
			}
			sink.refuseAt(tc.refuse)
			status, out, _ := f.post(tc.body)
			if status != http.StatusUnprocessableEntity || out["error"] != "system_mail_failed" || out["stage"] != tc.stage {
				t.Fatalf("= %d %v, want 422 %s", status, out, tc.stage)
			}
			if msg, _ := out["message"].(string); msg == "" || strings.Contains(msg, "example-internal-detail") {
				t.Errorf("message = %q", msg)
			}
			if _, _, _, _, n := sink.got(); n != 0 {
				t.Errorf("%d delivered", n)
			}
			if len(f.activity.entries) != 1 {
				t.Errorf("activity = %+v", f.activity.entries)
			}
			if len(f.rows.rows) != 0 {
				t.Errorf("kept %v", f.rows.rows)
			}
		})
	}
}

func TestSystemMailTest_FallsBackToTheSetting(t *testing.T) {
	t.Parallel()
	f := newMailTestFixture(t, "webmail: \"https://mail.example.com\"\n")
	sink := startMailSink(t, nil)
	f.dialTo = sink.addr
	if _, err := f.store.Put(context.Background(), "systemMail", []byte(fullSender), adminID); err != nil {
		t.Fatal(err)
	}
	kept := f.rows.rows["systemMail"]

	// An empty body and {} both try the sender in force, stored password included.
	for _, body := range []string{"", "{}"} {
		if status, out, _ := f.post(body); status != http.StatusNoContent {
			t.Fatalf("%q = %d %v", body, status, out)
		}
	}
	// A field sent replaces only itself: the port inside smtp, the
	// password; the rest stay the setting's.
	if status, out, _ := f.post(`{"smtp":{"port":2525},"password":"wrong"}`); status != http.StatusUnprocessableEntity || out["stage"] != "auth" {
		t.Fatalf("= %d %v", status, out)
	}
	last := f.tried[len(f.tried)-1]
	if last.Mailbox.Server.Host != "smtp.example.com" || last.Mailbox.Server.Port != 2525 || last.Mailbox.Username != "bob@example.com" ||
		last.Mailbox.From != "Mail <no-reply@example.com>" || last.Secret != "wrong" {
		t.Errorf("tried %+v", last)
	}
	signIns, _, _, _, n := sink.got()
	if n != 2 || strings.Join(signIns, ",") != "bob@example.com:s3cret,bob@example.com:s3cret,bob@example.com:wrong" {
		t.Errorf("delivered %d, sign-ins %v", n, signIns)
	}
	// The setting is as it was kept.
	if got := f.rows.rows["systemMail"]; string(got.Value) != string(kept.Value) || string(got.Sealed) != string(kept.Sealed) {
		t.Errorf("row changed: %+v, was %+v", got, kept)
	}
}

func TestSystemMailTest_Invalid(t *testing.T) {
	t.Parallel()
	f := newMailTestFixture(t, "webmail: \"https://mail.example.com\"\n")
	sink := startMailSink(t, nil)
	f.dialTo = sink.addr
	for _, tc := range []struct{ body, field string }{
		// Nothing in force and nothing sent: there is no sender to try.
		{`{}`, "smtp.host"},
		{strings.Replace(fullSender, "Mail <no-reply@example.com>", "not an address", 1), "address"},
		{strings.Replace(fullSender, "587", "0", 1), "smtp.port"},
		{strings.Replace(fullSender, `"none"`, `"maybe"`, 1), "smtp.tls"},
		{`{"addresss":"no-reply@example.com"}`, "systemMail"},
	} {
		status, out, _ := f.post(tc.body)
		if status != http.StatusBadRequest || out["error"] != "invalid_request" || out["field"] != tc.field {
			t.Errorf("%s = %d %v, want 400 %s", tc.body, status, out, tc.field)
		}
	}
	if len(f.tried) != 0 || len(f.activity.entries) != 0 {
		t.Errorf("tried %v, activity %v", f.tried, f.activity.entries)
	}
}

func TestSystemMailTest_Limited(t *testing.T) {
	t.Parallel()
	f := newMailTestFixture(t, "webmail: \"https://mail.example.com\"\n")
	sink := startMailSink(t, nil)
	f.dialTo = sink.addr
	for i := range systemMailTestLimit.Attempts {
		if status, out, _ := f.post(fullSender); status != http.StatusNoContent {
			t.Fatalf("test %d = %d %v", i+1, status, out)
		}
	}
	status, out, header := f.post(fullSender)
	if status != http.StatusTooManyRequests || out["error"] != "too_many_attempts" || header.Get("Retry-After") == "" {
		t.Fatalf("= %d %v %v", status, out, header)
	}
	if _, _, _, _, n := sink.got(); n != systemMailTestLimit.Attempts {
		t.Errorf("delivered %d", n)
	}
}

// which picks the sender tried: the invitation sender with its own address,
// login and stored password, on the system sender's server; the system
// sender when left out.
func TestSystemMailTest_Which(t *testing.T) {
	t.Parallel()
	f := newMailTestFixture(t, "webmail: \"https://mail.example.com\"\n")
	sink := startMailSink(t, nil)
	f.dialTo = sink.addr
	stored := strings.Replace(fullSender, `"s3cret"`, `"system-pw","invitations":{"address":"Invitations <invites@example.com>","username":"bob@example.com","password":"s3cret"}`, 1)
	if _, err := f.store.Put(context.Background(), "systemMail", []byte(stored), adminID); err != nil {
		t.Fatal(err)
	}

	if status, out, _ := f.post(`{"which":"invitations"}`); status != http.StatusNoContent {
		t.Fatalf("invitations = %d %v", status, out)
	}
	signIns, from, _, _, n := sink.got()
	if n != 1 || from != "invites@example.com" || strings.Join(signIns, ",") != "bob@example.com:s3cret" {
		t.Fatalf("delivered %d from %q, sign-ins %v", n, from, signIns)
	}
	if last := f.tried[len(f.tried)-1]; last.Mailbox.Server.Host != "smtp.example.com" || last.Mailbox.Server.Port != 587 {
		t.Errorf("tried %+v", last)
	}
	// Left out, the system sender, whose stored password the sink refuses.
	for _, body := range []string{`{}`, `{"which":"system"}`} {
		if status, out, _ := f.post(body); status != http.StatusUnprocessableEntity || out["stage"] != "auth" {
			t.Fatalf("%s = %d %v", body, status, out)
		}
		if last := f.tried[len(f.tried)-1]; last.Mailbox.From != "Mail <no-reply@example.com>" || last.Secret != "system-pw" {
			t.Errorf("%s tried %+v", body, last)
		}
	}

	tried := len(f.tried)
	for _, tc := range []struct{ body, field string }{
		{`{"which":"both"}`, "which"},
		{`{"which":"invitations","invitations":{"address":""}}`, "invitations.address"},
		{`{"which":"invitations","invitations":{"address":"not an address"}}`, "invitations.address"},
	} {
		status, out, _ := f.post(tc.body)
		if status != http.StatusBadRequest || out["error"] != "invalid_request" || out["field"] != tc.field {
			t.Errorf("%s = %d %v, want 400 %s", tc.body, status, out, tc.field)
		}
	}
	if len(f.tried) != tried {
		t.Errorf("an invalid body was tried: %v", f.tried[tried:])
	}
}
