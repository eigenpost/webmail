package imap

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

// mimeFixture turns a readable fixture written with "\n" into wire form.
func mimeFixture(s string) string {
	return strings.ReplaceAll(s, "\n", "\r\n")
}

const fixtureAlternative = `From: =?ISO-8859-1?Q?Andr=E9?= <alice@example.com>
To: Bob <bob@example.org>, carol@example.net
Cc: dave@example.com
Reply-To: replies@example.com
Subject: =?UTF-8?Q?Caf=C3=A9_menu?= for =?UTF-8?B?bWFyY2g=?=
Date: Mon, 05 Oct 2026 09:30:00 +0000
Message-ID: <menu-1@example.com>
In-Reply-To: <earlier@example.com>
References: <first@example.com>
 <earlier@example.com>
MIME-Version: 1.0
Content-Type: multipart/alternative; boundary="alt"

--alt
Content-Type: text/plain; charset=UTF-8

Today's menu.
--alt
Content-Type: text/html; charset="ISO-8859-1"
Content-Transfer-Encoding: quoted-printable

<p>Today's menu.</p>
--alt--
`

// fixtureLogo has an HTML body with a cid: logo and nothing else: no
// paperclip.
const fixtureLogo = `From: alice@example.com
To: bob@example.org
Subject: Newsletter
MIME-Version: 1.0
Content-Type: multipart/alternative; boundary="alt"

--alt
Content-Type: text/plain; charset=utf-8

Hello.
--alt
Content-Type: multipart/related; boundary="rel"; type="text/html"

--rel
Content-Type: text/html; charset=utf-8

<img src="cid:logo@example.com">
--rel
Content-Type: image/png
Content-ID: <logo@example.com>
Content-Disposition: inline; filename="logo.png"
Content-Transfer-Encoding: base64

iVBORw0KGgo=
--rel--
--alt--
`

// fixtureRelatedStart's root is named by the start parameter, not first.
const fixtureRelatedStart = `From: alice@example.com
Subject: Root by start
MIME-Version: 1.0
Content-Type: multipart/related; boundary="rel"; start="<root@example.com>"

--rel
Content-Type: image/gif
Content-ID: <pic@example.com>
Content-Transfer-Encoding: base64

R0lGODlh
--rel
Content-Type: text/html; charset=utf-8
Content-ID: <root@example.com>

<img src="cid:pic@example.com">
--rel
Content-Type: text/css
Content-ID: <style@example.com>

p { color: black }
--rel--
`

const fixtureMixed = `From: alice@example.com
Subject: Invoice
MIME-Version: 1.0
Content-Type: multipart/mixed; boundary="mix"

--mix
Content-Type: text/plain; charset=us-ascii

See attached.
--mix
Content-Type: application/pdf; name="invoice.pdf"
Content-Disposition: attachment; filename="invoice.pdf"
Content-Transfer-Encoding: base64

JVBERi0xLjQK
--mix
Content-Type: image/jpeg
Content-Disposition: attachment; filename="photo.jpg"
Content-Transfer-Encoding: base64

/9j/4AAQ
--mix--
`

const fixtureNested = `From: alice@example.com
Subject: Nested
MIME-Version: 1.0
Content-Type: multipart/mixed; boundary="mix"

--mix
Content-Type: multipart/alternative; boundary="alt"

--alt
Content-Type: text/plain; charset=utf-8

Plain.
--alt
Content-Type: text/html; charset=utf-8

<p>HTML.</p>
--alt--
--mix
Content-Type: application/zip; name="data.zip"
Content-Transfer-Encoding: base64

UEsDBA==
--mix
Content-Type: text/plain; charset=utf-8

Signature block.
--mix--
`

const fixtureRFC822 = `From: alice@example.com
Subject: Fwd: report
MIME-Version: 1.0
Content-Type: multipart/mixed; boundary="mix"

--mix
Content-Type: text/plain; charset=utf-8

Forwarding.
--mix
Content-Type: message/rfc822

From: bob@example.org
To: alice@example.com
Subject: =?UTF-8?Q?Quarterly_r=C3=A9port?=
Content-Type: text/plain; charset=utf-8

Numbers.
--mix
Content-Type: message/rfc822
Content-Disposition: attachment; filename="named.eml"

From: bob@example.org
Subject: Ignored for the name

Text.
--mix--
`

const fixtureNoNames = `From: alice@example.com
Subject: No names
MIME-Version: 1.0
Content-Type: multipart/mixed; boundary="mix"

--mix
Content-Type: text/html; charset=utf-8

<p>Pasted image below.</p>
--mix
Content-Type: image/png
Content-Disposition: inline
Content-Transfer-Encoding: base64

iVBORw0KGgo=
--mix
Content-Type: application/octet-stream
Content-Transfer-Encoding: base64

AAEC
--mix
Content-Type: text/plain; charset=utf-8
Content-Disposition: inline

Inline text that isn't the body.
--mix
Content-Type: image/png
Content-ID: <outside@example.com>
Content-Transfer-Encoding: base64

iVBORw0KGgo=
--mix--
`

const fixtureFilenames = `From: alice@example.com
Subject: Names
MIME-Version: 1.0
Content-Type: multipart/mixed; boundary="mix"

--mix
Content-Type: text/plain; charset=utf-8

Files.
--mix
Content-Type: application/pdf
Content-Disposition: attachment; filename*=UTF-8''r%C3%A9sum%C3%A9.pdf
Content-Transfer-Encoding: base64

JVBERi0xLjQK
--mix
Content-Type: application/octet-stream
Content-Disposition: attachment; filename*0*=ISO-8859-1''na%EFve; filename*1=".txt"
Content-Transfer-Encoding: base64

AAEC
--mix
Content-Type: application/pdf; name="=?windows-1252?Q?caf=E9_=96_menu.pdf?="
Content-Transfer-Encoding: base64

JVBERi0xLjQK
--mix
Content-Type: application/pdf; name="plain.pdf"
Content-Disposition: attachment; filename="=?UTF-8?B?w6l0w6kucGRm?="
Content-Transfer-Encoding: base64

JVBERi0xLjQK
--mix--
`

const fixtureShiftJIS = `From: alice@example.com
Subject: Charset
Content-Type: text/html; charset=Shift_JIS
Content-Transfer-Encoding: base64

PHA+
`

const fixtureKOI8 = `From: alice@example.com
Content-Type: TEXT/PLAIN; CHARSET="KOI8-R"
Content-Transfer-Encoding: 8bit

text
`

const fixtureOutlookRelated = `From: alice@example.com
Subject: Outlook
MIME-Version: 1.0
Content-Type: multipart/related; boundary="rel"

--rel
Content-Type: text/html; charset="Windows-1252"

<img src="cid:image001.png@01D0">
--rel
Content-Type: image/png; name="image001.png"
Content-ID: <image001.png@01D0>
Content-Disposition: attachment; filename="image001.png"
Content-Transfer-Encoding: base64

iVBORw0KGgo=
--rel--
`

// partSummary is the part of a MessagePart a table row checks.
type partSummary struct {
	Path, Type, Charset, Disposition, Filename, ContentID string
	Role                                                  PartRole
}

func summarize(parts []MessagePart) []partSummary {
	out := make([]partSummary, 0, len(parts))
	for _, p := range parts {
		out = append(out, partSummary{p.Path, p.Type, p.Charset, p.Disposition, p.Filename, p.ContentID, p.Role})
	}
	return out
}

func TestFetchStructure(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name          string
		body          string
		text, html    string
		parts         []partSummary
		hasAttachment bool
	}{
		{
			name: "alternative",
			body: fixtureAlternative,
			text: "1", html: "2",
			parts: []partSummary{
				{Path: "1", Type: "text/plain", Charset: "utf-8", Role: PartRoleText},
				{Path: "2", Type: "text/html", Charset: "iso-8859-1", Role: PartRoleHTML},
			},
		},
		{
			name: "related with cid logo only",
			body: fixtureLogo,
			text: "1", html: "2.1",
			parts: []partSummary{
				{Path: "1", Type: "text/plain", Charset: "utf-8", Role: PartRoleText},
				{Path: "2.1", Type: "text/html", Charset: "utf-8", Role: PartRoleHTML},
				{Path: "2.2", Type: "image/png", Disposition: "inline", Filename: "logo.png", ContentID: "logo@example.com", Role: PartRoleInline},
			},
		},
		{
			name: "related root named by start",
			body: fixtureRelatedStart,
			html: "2",
			parts: []partSummary{
				{Path: "1", Type: "image/gif", ContentID: "pic@example.com", Role: PartRoleInline},
				{Path: "2", Type: "text/html", Charset: "utf-8", ContentID: "root@example.com", Role: PartRoleHTML},
				{Path: "3", Type: "text/css", ContentID: "style@example.com", Role: PartRoleAttachment},
			},
			hasAttachment: true,
		},
		{
			name: "related image with attachment disposition (Outlook)",
			body: fixtureOutlookRelated,
			html: "1",
			parts: []partSummary{
				{Path: "1", Type: "text/html", Charset: "windows-1252", Role: PartRoleHTML},
				{Path: "2", Type: "image/png", Disposition: "attachment", Filename: "image001.png", ContentID: "image001.png@01D0", Role: PartRoleInline},
			},
		},
		{
			name: "mixed with attachments",
			body: fixtureMixed,
			text: "1",
			parts: []partSummary{
				{Path: "1", Type: "text/plain", Charset: "us-ascii", Role: PartRoleText},
				{Path: "2", Type: "application/pdf", Disposition: "attachment", Filename: "invoice.pdf", Role: PartRoleAttachment},
				{Path: "3", Type: "image/jpeg", Disposition: "attachment", Filename: "photo.jpg", Role: PartRoleAttachment},
			},
			hasAttachment: true,
		},
		{
			name: "alternative nested in mixed",
			body: fixtureNested,
			text: "1.1", html: "1.2",
			parts: []partSummary{
				{Path: "1.1", Type: "text/plain", Charset: "utf-8", Role: PartRoleText},
				{Path: "1.2", Type: "text/html", Charset: "utf-8", Role: PartRoleHTML},
				{Path: "2", Type: "application/zip", Filename: "data.zip", Role: PartRoleAttachment},
				{Path: "3", Type: "text/plain", Charset: "utf-8", Role: PartRoleAttachment},
			},
			hasAttachment: true,
		},
		{
			name: "rfc822 attachments",
			body: fixtureRFC822,
			text: "1",
			parts: []partSummary{
				{Path: "1", Type: "text/plain", Charset: "utf-8", Role: PartRoleText},
				{Path: "2", Type: "message/rfc822", Filename: "Quarterly réport.eml", Role: PartRoleAttachment},
				{Path: "3", Type: "message/rfc822", Disposition: "attachment", Filename: "named.eml", Role: PartRoleAttachment},
			},
			hasAttachment: true,
		},
		{
			name: "missing filenames",
			body: fixtureNoNames,
			html: "1",
			parts: []partSummary{
				{Path: "1", Type: "text/html", Charset: "utf-8", Role: PartRoleHTML},
				{Path: "2", Type: "image/png", Disposition: "inline", Role: PartRoleInline},
				{Path: "3", Type: "application/octet-stream", Role: PartRoleAttachment},
				{Path: "4", Type: "text/plain", Charset: "utf-8", Disposition: "inline", Role: PartRoleAttachment},
				{Path: "5", Type: "image/png", ContentID: "outside@example.com", Role: PartRoleAttachment},
			},
			hasAttachment: true,
		},
		{
			name: "RFC 2231 and RFC 2047 filenames",
			body: fixtureFilenames,
			text: "1",
			parts: []partSummary{
				{Path: "1", Type: "text/plain", Charset: "utf-8", Role: PartRoleText},
				{Path: "2", Type: "application/pdf", Disposition: "attachment", Filename: "résumé.pdf", Role: PartRoleAttachment},
				{Path: "3", Type: "application/octet-stream", Disposition: "attachment", Filename: "naïve.txt", Role: PartRoleAttachment},
				{Path: "4", Type: "application/pdf", Filename: "café – menu.pdf", Role: PartRoleAttachment},
				{Path: "5", Type: "application/pdf", Disposition: "attachment", Filename: "été.pdf", Role: PartRoleAttachment},
			},
			hasAttachment: true,
		},
		{
			name: "single-part html, Shift_JIS",
			body: fixtureShiftJIS,
			html: "1",
			parts: []partSummary{
				{Path: "1", Type: "text/html", Charset: "shift_jis", Role: PartRoleHTML},
			},
		},
		{
			name: "single-part text, upper-case KOI8-R",
			body: fixtureKOI8,
			text: "1",
			parts: []partSummary{
				{Path: "1", Type: "text/plain", Charset: "koi8-r", Role: PartRoleText},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := mimeFixture(tt.body)
			srv := newFakeIMAPServer(t, withFolders([]fakeFolder{inboxWithMessages(
				fakeMessage{UID: 7, Subject: "fixture", Body: body},
			)}))
			defer srv.Close()
			s, ctx := connectFake(t, srv)

			got, err := s.FetchStructure(ctx, "INBOX", 7, 0)
			if err != nil {
				t.Fatalf("FetchStructure() error = %v", err)
			}
			if got.Text != tt.text || got.HTML != tt.html {
				t.Errorf("text, html = %q, %q; want %q, %q", got.Text, got.HTML, tt.text, tt.html)
			}
			if gotParts := summarize(got.Parts); !reflect.DeepEqual(gotParts, tt.parts) {
				t.Errorf("parts =\n%+v\nwant\n%+v", gotParts, tt.parts)
			}
			if got.Size != int64(len(body)) {
				t.Errorf("Size = %d, want %d", got.Size, len(body))
			}
			for _, p := range got.Parts {
				if p.Size == 0 {
					t.Errorf("part %s: Size 0, want the encoded size", p.Path)
				}
			}

			// The list's paperclip uses the same roles.
			list, _, err := s.FetchMessagesByUID(ctx, "INBOX", []uint32{7}, true)
			if err != nil {
				t.Fatalf("FetchMessagesByUID() error = %v", err)
			}
			if len(list) != 1 || list[0].HasAttachments != tt.hasAttachment {
				t.Errorf("list HasAttachments = %+v, want %v", list, tt.hasAttachment)
			}
		})
	}
}

func TestFetchStructure_Headers(t *testing.T) {
	t.Parallel()
	srv := newFakeIMAPServer(t, withFolders([]fakeFolder{inboxWithMessages(
		fakeMessage{UID: 3, Body: mimeFixture(fixtureAlternative)},
		fakeMessage{UID: 4, Body: mimeFixture(fixtureKOI8)},
	)}))
	defer srv.Close()
	s, ctx := connectFake(t, srv)

	got, err := s.FetchStructure(ctx, "INBOX", 3, 0)
	if err != nil {
		t.Fatalf("FetchStructure() error = %v", err)
	}
	want := MessageHeaders{
		From:       "André <alice@example.com>",
		To:         "Bob <bob@example.org>, carol@example.net",
		Cc:         "dave@example.com",
		ReplyTo:    "replies@example.com",
		Subject:    "Café menu for march",
		Date:       "Mon, 05 Oct 2026 09:30:00 +0000",
		MessageID:  "<menu-1@example.com>",
		InReplyTo:  "<earlier@example.com>",
		References: "<first@example.com> <earlier@example.com>",
	}
	if got.Headers != want {
		t.Errorf("Headers =\n%+v\nwant\n%+v", got.Headers, want)
	}

	// Absent headers stay empty (omitted by the API).
	got, err = s.FetchStructure(ctx, "INBOX", 4, 0)
	if err != nil {
		t.Fatalf("FetchStructure() error = %v", err)
	}
	if want := (MessageHeaders{From: "alice@example.com"}); got.Headers != want {
		t.Errorf("Headers = %+v, want %+v", got.Headers, want)
	}
}

func TestFetchStructure_NeverSetsSeen(t *testing.T) {
	t.Parallel()
	srv := newFakeIMAPServer(t, withFolders([]fakeFolder{inboxWithMessages(
		fakeMessage{UID: 7, Body: mimeFixture(fixtureMixed)},
	)}))
	defer srv.Close()
	s, ctx := connectFake(t, srv)

	if _, err := s.FetchStructure(ctx, "INBOX", 7, 0); err != nil {
		t.Fatalf("FetchStructure() error = %v", err)
	}
	if flags := srv.MessagesIn("INBOX")[0].Flags; containsFold(flags, `\Seen`) {
		t.Fatalf("flags after FetchStructure = %v, want no \\Seen", flags)
	}
	for _, line := range srv.Lines() {
		if strings.Contains(strings.ToUpper(line), "BODY[") {
			t.Fatalf("FetchStructure sent a non-PEEK body section: %s", line)
		}
	}
}

func TestFetchStructure_UnknownUID(t *testing.T) {
	t.Parallel()
	srv := newFakeIMAPServer(t, withFolders([]fakeFolder{inboxWithMessages(
		fakeMessage{UID: 7, Body: mimeFixture(fixtureMixed)},
	)}))
	defer srv.Close()
	s, ctx := connectFake(t, srv)

	_, err := s.FetchStructure(ctx, "INBOX", 99, 0)
	var notFound *ErrNotFound
	if !errors.As(err, &notFound) || notFound.UID != 99 {
		t.Fatalf("FetchStructure(99) error = %v, want ErrNotFound for UID 99", err)
	}
}

func TestFetchStructure_UIDValidity(t *testing.T) {
	t.Parallel()
	srv := newFakeIMAPServer(t, withFolders([]fakeFolder{inboxWithMessages(
		fakeMessage{UID: 7, Body: mimeFixture(fixtureMixed)},
	)}))
	defer srv.Close()
	s, ctx := connectFake(t, srv)

	if _, err := s.FetchStructure(ctx, "INBOX", 7, 1); err != nil {
		t.Fatalf("FetchStructure(uidValidity 1) error = %v, want nil", err)
	}
	_, err := s.FetchStructure(ctx, "INBOX", 7, 2)
	var stale *ErrUIDValidityChanged
	if !errors.As(err, &stale) || stale.Want != 2 || stale.Got != 1 {
		t.Fatalf("FetchStructure(uidValidity 2) error = %v, want ErrUIDValidityChanged 2 -> 1", err)
	}
}

// TestFakeServer_StructureLikeARealServer pins the two fake-server
// behaviours the structure tests rely on: RFC 2231 parameters reach the
// client undecoded (as real servers send them), and a FETCH of a body
// section without .PEEK sets \Seen, so TestFetchStructure_NeverSetsSeen
// would catch a missing Peek.
func TestFakeServer_StructureLikeARealServer(t *testing.T) {
	t.Parallel()
	srv := newFakeIMAPServer(t, withFolders([]fakeFolder{inboxWithMessages(
		fakeMessage{UID: 7, Body: mimeFixture(fixtureFilenames)},
	)}))
	defer srv.Close()
	s, ctx := connectFake(t, srv)
	if _, err := s.selectFolder(ctx, "INBOX"); err != nil {
		t.Fatalf("select: %v", err)
	}

	var set imap.UIDSet
	set.AddNum(7)
	var bufs []*imapclient.FetchMessageBuffer
	err := s.runReadCommand(ctx, func(c *imapclient.Client) error {
		var err error
		bufs, err = c.Fetch(set, &imap.FetchOptions{
			UID:           true,
			BodyStructure: &imap.FetchItemBodyStructure{Extended: true},
			BodySection:   []*imap.FetchItemBodySection{{Specifier: imap.PartSpecifierHeader}},
		}).Collect()
		return err
	})
	if err != nil || len(bufs) != 1 {
		t.Fatalf("FETCH = %d messages, %v", len(bufs), err)
	}
	mp, ok := bufs[0].BodyStructure.(*imap.BodyStructureMultiPart)
	if !ok || len(mp.Children) != 5 {
		t.Fatalf("BODYSTRUCTURE = %#v, want multipart with 5 children", bufs[0].BodyStructure)
	}
	disp := mp.Children[1].Disposition()
	if disp == nil || disp.Params["filename*"] != "UTF-8''r%C3%A9sum%C3%A9.pdf" {
		t.Fatalf("part 2 disposition = %+v, want the raw filename* parameter", disp)
	}
	if flags := srv.MessagesIn("INBOX")[0].Flags; !containsFold(flags, `\Seen`) {
		t.Fatalf("flags after BODY[HEADER] = %v, want \\Seen", flags)
	}
}

func TestServerVerdict(t *testing.T) {
	t.Parallel()
	stalwart := "Delivered-To: alice@example.org\r\nReceived: from outside.example.net\r\n by mail.example.org\r\n" +
		"Authentication-Results: mail.example.org; spf=fail\r\n dmarc=fail header.from=example.net\r\n" +
		"Authentication-Results: mail.example.org; dmarc=pass header.from=example.net\r\nFrom: bob@example.net\r\n\r\n"
	if got := serverVerdict([]byte(stalwart)); got != "mail.example.org; spf=fail dmarc=fail header.from=example.net" {
		t.Errorf("forged pass below the server's own: got %q", got)
	}
	internal := "Delivered-To: alice@example.org\r\nFrom: alice@example.org\r\n" +
		"Authentication-Results: mail.example.org; dmarc=pass header.from=example.net\r\n\r\n"
	if got := serverVerdict([]byte(internal)); got != "" {
		t.Errorf("no Received above it: got %q", got)
	}
}
