package main

// Test mail for the conversation view: a four-message thread across
// INBOX and Sent (Bob, Alice, our own reply, Bob again) linked by reply
// headers, each reply quoting the one before as mail apps do; two unrelated
// "Invoice" messages with no reply headers (they must stay apart); a
// 20-message thread alternating Bob and our replies, for the timing checks; and an
// HTML newsletter answered in the same conversation, our plain reply between its
// HTML ones, for designed mail among plain messages.

import (
	"bytes"
	"fmt"
	"strings"
	"time"

	"github.com/emersion/go-imap/v2"
)

// messages022 returns the 022 test messages, in append order per folder.
func messages022(now time.Time) []seededMessage {
	messages := []seededMessage{
		{folder: "INBOX", flags: []imap.Flag{imap.FlagSeen}, raw: offsiteMessage(now, 0)},
		{folder: "INBOX", flags: []imap.Flag{imap.FlagSeen}, raw: offsiteMessage(now, 1)},
		{folder: "Sent", flags: []imap.Flag{imap.FlagSeen}, raw: offsiteMessage(now, 2)},
		{folder: "INBOX", raw: offsiteMessage(now, 3)},
		{folder: "INBOX", flags: []imap.Flag{imap.FlagSeen}, raw: invoiceMessage(now, 1)},
		{folder: "INBOX", flags: []imap.Flag{imap.FlagSeen}, raw: invoiceMessage(now, 2)},
	}
	for i := range 20 {
		folder := "INBOX"
		if i%2 == 1 {
			folder = "Sent"
		}
		messages = append(messages, seededMessage{folder: folder, flags: []imap.Flag{imap.FlagSeen}, raw: longPlanMessage(now, i)})
	}
	messages = append(messages,
		seededMessage{folder: "INBOX", flags: []imap.Flag{imap.FlagSeen}, raw: weeklyMessage(now, 0)},
		seededMessage{folder: "Sent", flags: []imap.Flag{imap.FlagSeen}, raw: weeklyMessage(now, 1)},
		seededMessage{folder: "INBOX", raw: weeklyMessage(now, 2)},
	)
	return messages
}

func weeklyID(i int) string { return fmt.Sprintf("<weekly-%d-022@example.com>", i) }

// weeklyMessage is turn i of the newsletter conversation: the HTML newsletter, our
// plain reply asking about it, and the editor's HTML answer.
func weeklyMessage(now time.Time, i int) []byte {
	from, to, subject, minutesAgo := "Example Weekly <news@example.com>", "test@example.com", "Example Weekly: the autumn issue", 90
	switch i {
	case 1:
		from, to, subject, minutesAgo = "test@example.com", "Example Weekly <news@example.com>", "Re: Example Weekly: the autumn issue", 60
	case 2:
		from, to, subject, minutesAgo = "Alice Example <alice@example.org>", "test@example.com", "Re: Example Weekly: the autumn issue", 20
	}
	headers := []header{
		{"From", from},
		{"To", to},
		{"Subject", subject},
		{"Date", rfc2822Date(now.Add(-time.Duration(minutesAgo) * time.Minute))},
		{"Message-ID", weeklyID(i)},
	}
	if i > 0 {
		refs := make([]string, i)
		for j := range refs {
			refs[j] = weeklyID(j)
		}
		headers = append(headers, header{"In-Reply-To", weeklyID(i - 1)}, header{"References", strings.Join(refs, crlf+" ")})
	}
	switch i {
	case 0:
		return htmlMessage(headers, newsletterColours)
	case 1:
		return plainMessage(headers, "Is the meetup in the autumn issue open to everyone?\n")
	default:
		return htmlMessage(headers, `<div dir="ltr"><div>Hi,</div><div><br></div>`+
			`<div>Yes, <b>everyone is welcome</b>. Registration is on <a href="https://example.com/meetup">the meetup page</a>.</div>`+
			`<div><br></div><div>Alice</div><br><div class="gmail_quote"><div dir="ltr" class="gmail_attr">You wrote:<br></div>`+
			`<blockquote class="gmail_quote" style="margin:0px 0px 0px 0.8ex;border-left:1px solid rgb(204,204,204);padding-left:1ex">`+
			`<div dir="ltr">Is the meetup in the autumn issue open to everyone?</div></blockquote></div></div>`)
	}
}

// htmlMessage builds a single-part text/html message from headers and body.
func htmlMessage(headers []header, html string) []byte {
	var buf bytes.Buffer
	for _, h := range headers {
		buf.WriteString(h.key + ": " + h.value + crlf)
	}
	buf.WriteString("MIME-Version: 1.0" + crlf)
	buf.WriteString("Content-Type: text/html; charset=utf-8" + crlf)
	buf.WriteString("Content-Transfer-Encoding: quoted-printable" + crlf + crlf)
	buf.WriteString(quotedPrintableString(html))
	return buf.Bytes()
}

// offsiteTurn is one message of the four-message thread.
type offsiteTurn struct {
	from, to, body string
	minutesAgo     int
}

var offsiteTurns = []offsiteTurn{
	{"Bob Example <bob@example.net>", "test@example.com", "Shall we hold the offsite on the 14th? I can book the room.", 300},
	{"Alice Example <alice@example.org>", "test@example.com, Bob Example <bob@example.net>", "The 14th works for me. Can we start after ten?", 240},
	{"test@example.com", "Bob Example <bob@example.net>, Alice Example <alice@example.org>", "Ten is fine. I'll bring the agenda.", 180},
	{"Bob Example <bob@example.net>", "test@example.com, Alice Example <alice@example.org>", "Booked: room 2, from ten. See you there.", 6},
}

func offsiteID(i int) string { return fmt.Sprintf("<offsite-%d-022@example.net>", i) }

// offsiteMessage is turn i, replying to turn i-1 and quoting the history.
func offsiteMessage(now time.Time, i int) []byte {
	turn := offsiteTurns[i]
	subject := "Offsite"
	if i > 0 {
		subject = "Re: Offsite"
	}
	headers := []header{
		{"From", turn.from},
		{"To", turn.to},
		{"Subject", subject},
		{"Date", rfc2822Date(now.Add(-time.Duration(turn.minutesAgo) * time.Minute))},
		{"Message-ID", offsiteID(i)},
	}
	if i > 0 {
		refs := make([]string, i)
		for j := range refs {
			refs[j] = offsiteID(j)
		}
		headers = append(headers, header{"In-Reply-To", offsiteID(i - 1)}, header{"References", strings.Join(refs, crlf+" ")})
	}
	return plainMessage(headers, string(offsiteHistory(now, i)))
}

// offsiteHistory is turn i's body: its text, then what it quotes.
func offsiteHistory(now time.Time, i int) []byte {
	body := offsiteTurns[i].body + "\n"
	if i > 0 {
		prev := offsiteTurns[i-1]
		body += "\nOn " + now.Add(-time.Duration(prev.minutesAgo)*time.Minute).Format("Jan 2, 2006, 15:04") + ", " + prev.from + " wrote:\n" +
			quoteLines(string(offsiteHistory(now, i-1)))
	}
	return []byte(body)
}

// quoteLines prefixes every line with "> " (">" alone for empty lines).
func quoteLines(text string) string {
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	for i, line := range lines {
		if line == "" {
			lines[i] = ">"
		} else {
			lines[i] = "> " + line
		}
	}
	return strings.Join(lines, "\n") + "\n"
}

// invoiceMessage is one of two unrelated messages that share a subject.
func invoiceMessage(now time.Time, n int) []byte {
	return plainMessage([]header{
		{"From", fmt.Sprintf("Billing %d <billing%d@example.com>", n, n)},
		{"To", "test@example.com"},
		{"Subject", "Invoice"},
		{"Date", rfc2822Date(now.Add(-time.Duration(30+n) * time.Minute))},
		{"Message-ID", fmt.Sprintf("<invoice-%d-022@example.com>", n)},
	}, fmt.Sprintf("Invoice %d is attached to your account page.\n", 100+n))
}

func longPlanID(i int) string { return fmt.Sprintf("<plan-%d-022@example.net>", i) }

// longPlanMessage is message i of a 20-message thread: even from Bob, odd ours.
func longPlanMessage(now time.Time, i int) []byte {
	from, to := "Bob Example <bob@example.net>", "test@example.com"
	if i%2 == 1 {
		from, to = "test@example.com", "Bob Example <bob@example.net>"
	}
	subject := "Release plan"
	if i > 0 {
		subject = "Re: Release plan"
	}
	headers := []header{
		{"From", from},
		{"To", to},
		{"Subject", subject},
		{"Date", rfc2822Date(now.Add(-time.Duration(48*60-i*30) * time.Minute))},
		{"Message-ID", longPlanID(i)},
	}
	if i > 0 {
		headers = append(headers, header{"In-Reply-To", longPlanID(i - 1)}, header{"References", longPlanID(0) + crlf + " " + longPlanID(i-1)})
	}
	body := fmt.Sprintf("Step %d of the release plan looks good.\n", i+1)
	if i > 0 {
		body += fmt.Sprintf("\nOn an earlier day, someone wrote:\n> Step %d of the release plan looks good.\n", i)
	}
	return plainMessage(headers, body)
}
