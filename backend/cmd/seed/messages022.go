package main

// Test mail for specs/022-conversation-view: a four-message thread across
// INBOX and Sent (Bob, Alice, our own reply, Bob again) linked by reply
// headers, each reply quoting the one before as mail apps do; two unrelated
// "Invoice" messages with no reply headers (they must stay apart); and a
// 20-message thread alternating Bob and our replies, for the timing checks.

import (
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
	return messages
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
