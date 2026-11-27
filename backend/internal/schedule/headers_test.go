package schedule

import (
	"slices"
	"strings"
	"testing"
	"time"
)

// crlf turns a readable fixture with \n line endings into wire format.
func crlf(s string) string { return strings.ReplaceAll(s, "\n", "\r\n") }

func TestRecipients(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want []string
	}{
		{
			name: "to cc bcc in order",
			raw: crlf("From: alice@example.com\nTo: bob@example.org\nCc: Carol <carol@example.net>\n" +
				"Bcc: dave@example.com\nSubject: hi\n\nbody\n"),
			want: []string{"bob@example.org", "carol@example.net", "dave@example.com"},
		},
		{
			name: "folded list",
			raw:  crlf("To: bob@example.org,\n\tcarol@example.net,\n  dave@example.com\n\nbody\n"),
			want: []string{"bob@example.org", "carol@example.net", "dave@example.com"},
		},
		{
			name: "encoded display names",
			raw: crlf("To: =?UTF-8?Q?B=C3=B6b?= <bob@example.org>, =?ISO-8859-1?B?Q2Fyb2w=?= <carol@example.net>\n" +
				"Cc: =?windows-1252?Q?D=E4ve?= <dave@example.com>\n\n"),
			want: []string{"bob@example.org", "carol@example.net", "dave@example.com"},
		},
		{
			name: "groups count their members",
			raw:  crlf("To: team: bob@example.org, carol@example.net;, dave@example.com\nBcc: undisclosed-recipients:;\n\n"),
			want: []string{"bob@example.org", "carol@example.net", "dave@example.com"},
		},
		{
			name: "deduplicated with domains lower-cased",
			raw:  crlf("To: Bob@Example.ORG\nCc: Bob@example.org, bob@example.org\nBcc: BOB@EXAMPLE.ORG\n\n"),
			want: []string{"Bob@example.org", "bob@example.org", "BOB@example.org"},
		},
		{
			name: "repeated field",
			raw:  crlf("To: bob@example.org\nTo: carol@example.net\n\n"),
			want: []string{"bob@example.org", "carol@example.net"},
		},
		{
			name: "empty fields",
			raw:  crlf("To: \nCc:\nSubject: none\n\n"),
			want: nil,
		},
		{
			name: "address-like text in the body is ignored",
			raw:  crlf("To: bob@example.org\n\nTo: eve@example.com\n"),
			want: []string{"bob@example.org"},
		},
		{
			name: "bare LF line endings",
			raw:  "To: bob@example.org\nCc: carol@example.net\n\nbody\n",
			want: []string{"bob@example.org", "carol@example.net"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Recipients([]byte(tc.raw))
			if err != nil {
				t.Fatalf("Recipients: %v", err)
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("Recipients = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestRecipients_Malformed(t *testing.T) {
	for name, raw := range map[string]string{
		"bad address": crlf("To: <bob@\n\n"),
		"bad header":  crlf(" leading space\nTo: bob@example.org\n\n"),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := Recipients([]byte(raw)); err == nil {
				t.Error("Recipients: no error")
			}
		})
	}
}

func TestSubject(t *testing.T) {
	tests := []struct{ raw, want string }{
		{crlf("Subject: Lunch\n\n"), "Lunch"},
		{crlf("Subject: =?UTF-8?Q?Caf=C3=A9?=\n =?UTF-8?Q?_tomorrow?=\n\n"), "Café tomorrow"},
		{crlf("Subject: a long\n subject line\n\n"), "a long subject line"},
		{crlf("To: bob@example.org\n\n"), ""},
	}
	for _, tc := range tests {
		got, err := Subject([]byte(tc.raw))
		if err != nil {
			t.Fatalf("Subject(%q): %v", tc.raw, err)
		}
		if got != tc.want {
			t.Errorf("Subject(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}
}

func TestPrepareForSending(t *testing.T) {
	now := time.Date(2026, 11, 27, 9, 5, 3, 0, time.FixedZone("", -5*3600))
	const date = "Date: Fri, 27 Nov 2026 09:05:03 -0500"
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{
			name: "date rewritten in place and bcc removed",
			raw: crlf("From: alice@example.com\nDate: Mon, 02 Nov 2026 10:00:00 +0000\nTo: bob@example.org\n" +
				"Bcc: carol@example.net\nSubject: hi\n\nbody\n"),
			want: crlf("From: alice@example.com\n" + date + "\nTo: bob@example.org\nSubject: hi\n\nbody\n"),
		},
		{
			name: "folded bcc removed with its continuation lines",
			raw: crlf("To: bob@example.org\nBcc: carol@example.net,\n dave@example.com,\n\teve@example.com\n" +
				"Subject: hi\n folded\nDate: x\n\nbody\n"),
			want: crlf("To: bob@example.org\nSubject: hi\n folded\n" + date + "\n\nbody\n"),
		},
		{
			name: "folded date replaced whole",
			raw:  crlf("Date: Mon, 02 Nov 2026\n 10:00:00 +0000\nTo: bob@example.org\n\nbody\n"),
			want: crlf(date + "\nTo: bob@example.org\n\nbody\n"),
		},
		{
			name: "missing date added at the end of the header",
			raw:  crlf("From: alice@example.com\nTo: bob@example.org\n\nbody\n"),
			want: crlf("From: alice@example.com\nTo: bob@example.org\n" + date + "\n\nbody\n"),
		},
		{
			name: "field names in any case, several bcc, a second date dropped",
			raw:  crlf("BCC: carol@example.net\nDATE: x\nTo: bob@example.org\nbcc : dave@example.com\ndate: y\n\nbody\n"),
			want: crlf(date + "\nTo: bob@example.org\n\nbody\n"),
		},
		{
			name: "fields named like bcc and date are kept",
			raw:  crlf("Bcc-Note: keep\nX-Date: keep\nDate: x\n\nbody\n"),
			want: crlf("Bcc-Note: keep\nX-Date: keep\n" + date + "\n\nbody\n"),
		},
		{
			name: "body kept byte for byte, header-like lines too",
			raw: crlf("Date: x\nContent-Type: multipart/mixed; boundary=b\n\n--b\nBcc: not a header\nDate: nor this\n\n" +
				"=E2=82=AC  trailing spaces  \n--b--\n"),
			want: crlf(date + "\nContent-Type: multipart/mixed; boundary=b\n\n--b\nBcc: not a header\nDate: nor this\n\n" +
				"=E2=82=AC  trailing spaces  \n--b--\n"),
		},
		{
			name: "bare LF line endings kept",
			raw:  "To: bob@example.org\nBcc: carol@example.net\n\nbody\n",
			want: "To: bob@example.org\n" + date + "\n\nbody\n",
		},
		{
			name: "no body",
			raw:  crlf("To: bob@example.org\nBcc: carol@example.net\n"),
			want: crlf("To: bob@example.org\n" + date + "\n"),
		},
		{
			name: "no body and no final newline",
			raw:  "To: bob@example.org\r\nSubject: hi",
			want: "To: bob@example.org\r\nSubject: hi\r\n" + date + "\r\n",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := PrepareForSending([]byte(tc.raw), now)
			if err != nil {
				t.Fatalf("PrepareForSending: %v", err)
			}
			if string(got) != tc.want {
				t.Errorf("PrepareForSending =\n%q\nwant\n%q", got, tc.want)
			}
		})
	}
}

func TestPrepareForSending_Malformed(t *testing.T) {
	for name, raw := range map[string]string{
		"leading continuation": crlf(" Bcc: carol@example.net\nTo: bob@example.org\n\nbody\n"),
		"line without a colon": crlf("To: bob@example.org\nBcc carol@example.net\n\nbody\n"),
		"empty field name":     crlf(": value\n\nbody\n"),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := PrepareForSending([]byte(raw), time.Now()); err == nil {
				t.Error("PrepareForSending: no error")
			}
		})
	}
}

// Nothing of a Bcc field, name or addresses, is left in the prepared header.
func TestPrepareForSending_NoBccLeft(t *testing.T) {
	raw := []byte(crlf("To: bob@example.org\nBcc: carol@example.net,\n dave@example.com\n\nbody\n"))
	out, err := PrepareForSending(raw, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	header, _, _ := strings.Cut(string(out), "\r\n\r\n")
	for _, secret := range []string{"carol", "dave", "Bcc"} {
		if strings.Contains(header, secret) {
			t.Errorf("prepared header still contains %q:\n%s", secret, header)
		}
	}
}

func TestPrepareSentCopy_KeepsBcc(t *testing.T) {
	now := time.Date(2026, 11, 28, 8, 0, 0, 0, time.UTC)
	raw := crlf("From: alice@example.com\nTo: bob@example.org\nBcc: carol@example.net\nDate: Mon, 02 Jan 2006 15:04:05 +0000\n\nHi\n")
	want := crlf("From: alice@example.com\nTo: bob@example.org\nBcc: carol@example.net\nDate: Sat, 28 Nov 2026 08:00:00 +0000\n\nHi\n")
	got, err := PrepareSentCopy([]byte(raw), now)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Errorf("got\n%q\nwant\n%q", got, want)
	}
}

func TestEnvelopeFrom(t *testing.T) {
	tests := []struct {
		raw     string
		want    string
		wantErr bool
	}{
		{raw: crlf("From: Alice <alice@example.com>\nTo: bob@example.org\n\nHi\n"), want: "alice@example.com"},
		{raw: crlf("From: alice@example.com\n\nHi\n"), want: "alice@example.com"},
		{raw: crlf("To: bob@example.org\n\nHi\n"), wantErr: true},
		{raw: crlf("From: not an address\n\nHi\n"), wantErr: true},
	}
	for _, tt := range tests {
		got, err := EnvelopeFrom([]byte(tt.raw))
		if (err != nil) != tt.wantErr || got != tt.want {
			t.Errorf("EnvelopeFrom(%q) = %q, %v; want %q (error %v)", tt.raw, got, err, tt.want, tt.wantErr)
		}
	}
}
