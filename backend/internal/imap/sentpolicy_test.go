package imap

import "testing"

func TestServerFilesSentMail(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		host string
		caps []string
		want bool
	}{
		{name: "gmail capability", caps: []string{"IMAP4rev1", "AUTH=PLAIN", "X-GM-EXT-1"}, want: true},
		{name: "office365 host", host: "outlook.office365.com", want: true},
		{name: "outlook.com host, case-insensitive", host: "IMAP-MAIL.Outlook.com", want: true},
		{name: "outlook.office.com host", host: "outlook.office.com", want: true},
		{name: "plain server", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var opts []fakeServerOption
			if tt.caps != nil {
				opts = append(opts, withCapabilities(tt.caps))
			}
			srv := newFakeIMAPServer(t, opts...)
			defer srv.Close()
			s, ctx := connectFake(t, srv)
			if tt.host != "" {
				// Connect dialed the fake's 127.0.0.1 address; only the
				// host name matters for the Microsoft list.
				s.Host = tt.host
			}

			got, err := s.ServerFilesSentMail(ctx)
			if err != nil {
				t.Fatalf("ServerFilesSentMail() error = %v", err)
			}
			if got != tt.want {
				t.Fatalf("ServerFilesSentMail() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestSaveSentCopy(t *testing.T) {
	t.Parallel()
	t.Run("appends to resolved sent as seen", func(t *testing.T) {
		sent := fakeFolder{Name: "Sent Items", Delimiter: "/", UIDValidity: 1, RealFetch: true}
		srv := newFakeIMAPServer(t, withFolders([]fakeFolder{inboxFolder(), sent}))
		defer srv.Close()
		s, ctx := connectFake(t, srv)

		if err := s.SaveSentCopy(ctx, rawTestMessage("s1@x", "sent")); err != nil {
			t.Fatalf("SaveSentCopy() error = %v", err)
		}
		msgs := srv.MessagesIn("Sent Items")
		if len(msgs) != 1 || !containsFold(msgs[0].Flags, `\Seen`) || containsFold(msgs[0].Flags, `\Draft`) {
			t.Fatalf("Sent Items = %+v, want one \\Seen non-draft message", msgs)
		}
	})

	t.Run("creates sent when missing", func(t *testing.T) {
		srv := newFakeIMAPServer(t, withFolders([]fakeFolder{inboxFolder()}))
		defer srv.Close()
		s, ctx := connectFake(t, srv)

		if err := s.SaveSentCopy(ctx, rawTestMessage("s1@x", "sent")); err != nil {
			t.Fatalf("SaveSentCopy() error = %v", err)
		}
		if n := len(srv.MessagesIn("Sent")); n != 1 {
			t.Fatalf("Sent holds %d messages, want 1", n)
		}
	})
}
