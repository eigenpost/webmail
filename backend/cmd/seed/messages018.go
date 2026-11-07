package main

// Test mail for specs/018-reply-forward: a Reply-To with two addresses, a
// message of ours in Sent (Reply All must drop our own address), a long
// References chain, a message without a Message-ID, and subjects with the
// "AW:" and "Re[2]:" prefixes. The replies quote what they answer, as mail apps
// write them, so they read like real conversations.

import (
	"bytes"
	"fmt"
	"strings"
	"time"

	"github.com/emersion/go-imap/v2"
)

// messages018 returns the 018 test messages, in append order per folder.
func messages018(now time.Time) []seededMessage {
	return []seededMessage{
		{folder: "INBOX", raw: msgEventRegistration(now)},
		{folder: "INBOX", raw: msgLongThread(now)},
		{folder: "INBOX", raw: msgNoMessageID(now)},
		{folder: "INBOX", raw: msgQuarterlyFigures(now)},
		{folder: "INBOX", raw: msgVenue(now)},
		{folder: "Sent", flags: []imap.Flag{imap.FlagSeen}, raw: msgProjectPlan(now)},
	}
}

// header is one header field, written in order.
type header struct{ key, value string }

// plainMessage builds a single-part text/plain message from headers and body.
func plainMessage(headers []header, body string) []byte {
	var buf bytes.Buffer
	for _, h := range headers {
		buf.WriteString(h.key + ": " + h.value + crlf)
	}
	buf.WriteString("MIME-Version: 1.0" + crlf)
	buf.WriteString("Content-Type: text/plain; charset=utf-8" + crlf + crlf)
	buf.WriteString(strings.ReplaceAll(body, "\n", crlf))
	return buf.Bytes()
}

func eventRegistrationHeaders(now time.Time) []header {
	return []header{
		{"From", "Example Events <noreply@example.com>"},
		{"Reply-To", "Alice Example <alice@example.org>, events@example.net"},
		{"To", "test@example.com"},
		{"Subject", "Event registration"},
		{"Date", rfc2822Date(now.Add(-15 * time.Minute))},
		{"Message-ID", "<event-registration-018@example.com>"},
	}
}

func msgEventRegistration(now time.Time) []byte {
	return plainMessage(eventRegistrationHeaders(now),
		"Thanks for registering for the autumn meetup.\n\n"+
			"Replies to this message go to the organisers.\n")
}

// longThreadRefs is the References chain <r1@example.com> ... <r15@example.com>.
func longThreadRefs() []string {
	refs := make([]string, 15)
	for i := range refs {
		refs[i] = fmt.Sprintf("<r%d@example.com>", i+1)
	}
	return refs
}

func longThreadHeaders(now time.Time) []header {
	return []header{
		{"From", "Bob Example <bob@example.net>"},
		{"To", "test@example.com"},
		{"Subject", "Re: Long thread"},
		{"Date", rfc2822Date(now.Add(-13 * time.Minute))},
		{"Message-ID", "<r16@example.com>"},
		{"In-Reply-To", "<r15@example.com>"},
		// Folded per RFC 5322: continuation lines start with whitespace.
		{"References", strings.Join(longThreadRefs(), crlf+" ")},
	}
}

func msgLongThread(now time.Time) []byte {
	return plainMessage(longThreadHeaders(now),
		"One more reply in a long conversation.\n\nBob\n\n"+
			"On "+now.Add(-40*time.Minute).Format("Jan 2, 2006, 15:04")+", test@example.com wrote:\n"+
			"> Agreed, let's keep it short this time.\n"+
			">\n"+
			"> On "+now.Add(-55*time.Minute).Format("Jan 2, 2006, 15:04")+", Bob Example <bob@example.net> wrote:\n"+
			">> Can we wrap this up by Thursday?\n")
}

func noMessageIDHeaders(now time.Time) []header {
	return []header{
		{"From", "Bob Example <bob@example.net>"},
		{"To", "test@example.com"},
		{"Subject", "No message id"},
		{"Date", rfc2822Date(now.Add(-11 * time.Minute))},
	}
}

func msgNoMessageID(now time.Time) []byte {
	return plainMessage(noMessageIDHeaders(now),
		"This message has no Message-ID header.\n")
}

func quarterlyFiguresHeaders(now time.Time) []header {
	return []header{
		{"From", "Alice Example <alice@example.org>"},
		{"To", "test@example.com"},
		{"Subject", "AW: Quarterly figures"},
		{"Date", rfc2822Date(now.Add(-9 * time.Minute))},
		{"Message-ID", "<quarterly-figures-018@example.org>"},
	}
}

func msgQuarterlyFigures(now time.Time) []byte {
	return plainMessage(quarterlyFiguresHeaders(now),
		"The figures look right to me.\n\nAlice\n\n"+
			"Am "+now.Add(-30*time.Minute).Format("02.01.2006 um 15:04")+" schrieb test@example.com:\n"+
			"> Here are the quarterly figures. Can you check the totals?\n")
}

func venueHeaders(now time.Time) []header {
	return []header{
		{"From", "Bob Example <bob@example.net>"},
		{"To", "test@example.com"},
		{"Subject", "Re[2]: Venue"},
		{"Date", rfc2822Date(now.Add(-7 * time.Minute))},
		{"Message-ID", "<venue-018@example.net>"},
	}
}

func msgVenue(now time.Time) []byte {
	return plainMessage(venueHeaders(now),
		"The second room works too.\n\nBob\n\n"+
			"On "+now.Add(-20*time.Minute).Format("Jan 2, 2006, 15:04")+", test@example.com wrote:\n"+
			"> The big room is booked. Would the second one do?\n"+
			">\n"+
			"> On "+now.Add(-35*time.Minute).Format("Jan 2, 2006, 15:04")+", Bob Example <bob@example.net> wrote:\n"+
			">> Which room did we get for Friday?\n")
}

func projectPlanHeaders(now time.Time) []header {
	return []header{
		{"From", "test@example.com"},
		{"To", "Alice Example <alice@example.org>"},
		{"Cc", "Bob Example <bob@example.net>, test@example.com"},
		{"Subject", "Project plan"},
		{"Date", rfc2822Date(now.Add(-5 * time.Minute))},
		{"Message-ID", "<project-plan-018@example.com>"},
	}
}

func msgProjectPlan(now time.Time) []byte {
	return plainMessage(projectPlanHeaders(now),
		"Hi Alice,\n\nThe project plan is below; Bob, please check the dates.\n\n"+
			"1. Draft by Friday\n2. Review next week\n")
}
