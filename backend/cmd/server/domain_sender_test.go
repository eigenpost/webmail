package main

import (
	"context"
	"slices"
	"strconv"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/mailadmin"
)

// fakeNoReplies is a bundled server whose example.com has a noreply.
type fakeNoReplies struct {
	made []string
	// keys are the keys it hands out, in order.
	keys []string
}

func (f *fakeNoReplies) NoReplyAccount(_ context.Context, domain string) (string, bool, error) {
	return "noreply@" + domain, domain == "example.com", nil
}

func (f *fakeNoReplies) CreateSendKey(_ context.Context, name, _ string) (string, mailadmin.SendKey, error) {
	f.made = append(f.made, name)
	return f.keys[min(len(f.made), len(f.keys))-1], mailadmin.SendKey{ID: 1}, nil
}

func (f *fakeNoReplies) RemoveSendKeysNamed(context.Context, string, string) error { return nil }

func TestDomainSender(t *testing.T) {
	const system = "no-reply@example.com no-reply@example.com"
	const own = "noreply@example.com noreply@example.com"
	for _, tc := range []struct {
		name    string
		account string
		keys    []string
		sends   int
		want    []string
		made    int
		problem string
	}{
		{"its own noreply, one key for every mail", "carol@example.com", []string{"right"}, 2, []string{own, own}, 1, ""},
		{"a domain without one", "carol@example.net", []string{"right"}, 1, []string{system}, 0, ""},
		{"a key that stopped working", "carol@example.com", []string{"old", "right"}, 1, []string{own}, 2, ""},
		{"keys always refused", "carol@example.com", []string{"a", "b"}, 1, []string{system}, 2, senderRefused},
		{"about no mailbox", "", []string{"right"}, 1, []string{system}, 0, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sink := startSenderSink(t, map[string]string{"no-reply@example.com": "system-pw", "noreply@example.com": "right"})
			mailer, store := invitationMailer(t, sink)
			if _, err := store.Put(t.Context(), "systemMail", []byte(`{`+systemSender+`}`), ""); err != nil {
				t.Fatal(err)
			}
			server := &fakeNoReplies{keys: tc.keys}
			mailer.domains = newDomainSender(server, config.Endpoint{Host: "mox", Port: 587, TLS: "none"})
			msg := auth.SystemMessage{Subject: "Invitation", Lead: "Join.", Foot: "-", Account: tc.account}
			for i := range tc.sends {
				send := mailer.SendSystemMail
				if i == 1 {
					send = mailer.SendInvitationMail
				}
				if err := send(t.Context(), "carol@example.org", msg); err != nil {
					t.Fatalf("send %s: %v", strconv.Itoa(i), err)
				}
			}
			if got := sink.got(); !slices.Equal(got, tc.want) {
				t.Errorf("sent %q, want %q", got, tc.want)
			}
			if len(server.made) != tc.made {
				t.Errorf("made %d keys, want %d", len(server.made), tc.made)
			}
			if got := mailer.domains.problem("example.com"); got != tc.problem {
				t.Errorf("problem = %q, want %q", got, tc.problem)
			}
		})
	}
}

// A domain whose DNS check hasn't passed sends from the System emails sender,
// as other servers would refuse its noreply's mail.
func TestDomainSenderWaitsForDNS(t *testing.T) {
	sink := startSenderSink(t, map[string]string{"no-reply@example.com": "system-pw", "noreply@example.com": "right"})
	mailer, store := invitationMailer(t, sink)
	if _, err := store.Put(t.Context(), "systemMail", []byte(`{`+systemSender+`}`), ""); err != nil {
		t.Fatal(err)
	}
	mailer.domains = newDomainSender(&fakeNoReplies{keys: []string{"right"}}, config.Endpoint{Host: "mox", Port: 587, TLS: "none"})
	passes := false
	mailer.domains.trusted = func(context.Context, string) (bool, error) { return passes, nil }
	msg := auth.SystemMessage{Subject: "Invitation", Lead: "Join.", Foot: "-", Account: "carol@example.com"}
	for _, step := range []struct {
		passes  bool
		from    string
		problem string
	}{{false, "no-reply@example.com", senderDNS}, {true, "noreply@example.com", ""}} {
		passes = step.passes
		if err := mailer.SendInvitationMail(t.Context(), "carol@example.org", msg); err != nil {
			t.Fatal(err)
		}
		got := sink.got()
		if want := step.from + " " + step.from; got[len(got)-1] != want {
			t.Errorf("sent %q, want %q", got[len(got)-1], want)
		}
		if p := mailer.domains.problem("example.com"); p != step.problem {
			t.Errorf("problem = %q, want %q", p, step.problem)
		}
	}
}
