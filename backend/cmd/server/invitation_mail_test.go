package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/emersion/go-sasl"
	gosmtp "github.com/emersion/go-smtp"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/eigenpost/webmail/backend/internal/secrets/secretstest"
	"github.com/eigenpost/webmail/backend/internal/settings"
	"github.com/eigenpost/webmail/backend/internal/smtp"
)

// senderSink is a fake SMTP server that signs in the logins it is given and
// keeps who sent each message, and as whom.
type senderSink struct {
	addr   string
	logins map[string]string

	mu   sync.Mutex
	sent []string // "<login> <from>"
}

func startSenderSink(t *testing.T, logins map[string]string) *senderSink {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	sink := &senderSink{addr: ln.Addr().String(), logins: logins}
	srv := gosmtp.NewServer(senderBackend{sink})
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
		// Serve may not have taken the listener yet; closing it here ends
		// Serve either way.
		if err := ln.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
			t.Errorf("fake SMTP listener close: %v", err)
		}
		<-done
	})
	return sink
}

func (s *senderSink) got() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.sent...)
}

type senderBackend struct{ sink *senderSink }

func (b senderBackend) NewSession(*gosmtp.Conn) (gosmtp.Session, error) {
	return &senderSession{sink: b.sink}, nil
}

type senderSession struct {
	sink  *senderSink
	login string
	from  string
}

func (s *senderSession) AuthMechanisms() []string { return []string{sasl.Plain} }

func (s *senderSession) Auth(string) (sasl.Server, error) {
	return sasl.NewPlainServer(func(_, username, password string) error {
		if want, ok := s.sink.logins[username]; !ok || want != password {
			return &gosmtp.SMTPError{Code: 535, EnhancedCode: gosmtp.EnhancedCode{5, 7, 8}, Message: "authentication failed"}
		}
		s.login = username
		return nil
	}), nil
}

func (s *senderSession) Mail(from string, _ *gosmtp.MailOptions) error {
	if s.login == "" {
		return gosmtp.ErrAuthRequired
	}
	s.from = from
	return nil
}

func (s *senderSession) Rcpt(string, *gosmtp.RcptOptions) error { return nil }

func (s *senderSession) Data(r io.Reader) error {
	if _, err := io.Copy(io.Discard, r); err != nil {
		return err
	}
	s.sink.mu.Lock()
	s.sink.sent = append(s.sink.sent, s.login+" "+s.from)
	s.sink.mu.Unlock()
	return nil
}

func (s *senderSession) Reset() {}

func (s *senderSession) Logout() error { return nil }

// invitationMailer is the server's system mailer over the admin app's
// settings, every connection going to sink.
func invitationMailer(t *testing.T, sink *senderSink) (*systemMailer, *settings.Store) {
	t.Helper()
	cfg, err := config.Parse([]byte(`webmail: "https://mail.example.com"` + "\n"))
	if err != nil {
		t.Fatal(err)
	}
	store := settings.NewStore(cfg, secretstest.Keyring(t))
	if err := store.Open(context.Background(), &memRows{rows: map[string]settings.Row{}}); err != nil {
		t.Fatal(err)
	}
	dial := func(string) imap.DialFunc {
		return func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, sink.addr)
		}
	}
	return &systemMailer{
		cfg: cfg, settings: store, client: &smtp.Client{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}, dialFor: dial,
		brandLook: func(string) auth.MailLook { return auth.MailLook{} },
	}, store
}

const systemSender = `"address":"no-reply@example.com","smtp":{"host":"smtp.example.com","port":587,"tls":"none"},"username":"no-reply@example.com","password":"system-pw"`

// Invitations go out from the invitation sender when one is set, on the
// system sender's server; other mail stays on the system sender. Unset,
// invitations come from the system sender. A failure from the invitation
// sender is returned and nothing goes out from the system sender instead.
func TestInvitationMailSender(t *testing.T) {
	sink := startSenderSink(t, map[string]string{"no-reply@example.com": "system-pw", "invites@example.com": "invite-pw"})
	mailer, store := invitationMailer(t, sink)
	ctx := context.Background()
	put := func(body string) {
		t.Helper()
		if _, err := store.Put(ctx, "systemMail", []byte(body), ""); err != nil {
			t.Fatalf("put: %v", err)
		}
	}
	msg := auth.SystemMessage{Subject: "Invitation", Lead: "Join.", Foot: "-", Account: "carol@example.com"}

	put(`{` + systemSender + `}`)
	if err := mailer.SendInvitationMail(ctx, "carol@example.net", msg); err != nil {
		t.Fatalf("without an invitation sender: %v", err)
	}
	put(`{` + systemSender + `,"invitations":{"address":"Invitations <invites@example.com>","username":"invites@example.com","password":"invite-pw"}}`)
	if err := mailer.SendInvitationMail(ctx, "carol@example.net", msg); err != nil {
		t.Fatalf("with an invitation sender: %v", err)
	}
	if err := mailer.SendSystemMail(ctx, "carol@example.net", msg); err != nil {
		t.Fatalf("account mail: %v", err)
	}
	want := []string{
		"no-reply@example.com no-reply@example.com",
		"invites@example.com invites@example.com",
		"no-reply@example.com no-reply@example.com",
	}
	if got := sink.got(); len(got) != len(want) || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Fatalf("sent %q, want %q", got, want)
	}

	put(`{` + systemSender + `,"invitations":{"address":"invites@example.com","username":"invites@example.com","password":"wrong"}}`)
	var reauth *smtp.ErrReauthRequired
	if err := mailer.SendInvitationMail(ctx, "carol@example.net", msg); !errors.As(err, &reauth) {
		t.Fatalf("a refused invitation sender = %v, want its sign-in refused", err)
	}
	if got := sink.got(); len(got) != len(want) {
		t.Errorf("retried from another sender: %q", got[len(want):])
	}
}
