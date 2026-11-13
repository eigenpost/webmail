package main

// Layout test mail for specs/031-quality-of-life: the lengths that break rows and
// headers. A long display name with a long address, a long address with no name, a
// long recipient list, a long subject, an unbroken word and a long link. Appended with
// -only=031 (make seed ONLY=031, ACCOUNT=alice for the dev Stalwart).

import (
	"fmt"
	"strings"
	"time"
)

const (
	longSenderName    = "Maximilian Alexander Featherstonehaugh-Worthington III (Regional Operations and Facilities)"
	longSenderAddress = "maximilian.alexander.featherstonehaugh-worthington.the.third@regional-operations.subsidiary.example.com"
	longBareAddress   = "notifications-do-not-reply-automated-system-generated-messages@long-subdomain.notifications.example.org"
)

// messages031 returns the layout test messages, newest last.
func messages031(now time.Time) []seededMessage {
	recipients := make([]string, 12)
	for i := range recipients {
		recipients[i] = fmt.Sprintf("Colleague Number %d With A Long Name <colleague.number.%d.with.a.long.address@department-%d.example.com>", i+1, i+1, i+1)
	}
	messages := []struct {
		from, to, subject, body string
		minutesAgo              int
	}{
		{longSenderName + " <" + longSenderAddress + ">", "test@example.com", "Facilities update", "A long display name and a long address in From.", 50},
		{longBareAddress, "test@example.com", "Your weekly summary", "A long address and no display name.", 40},
		{"Bob Example <bob@example.net>", "test@example.com, " + strings.Join(recipients, ", "), "Everyone on one thread", "Thirteen recipients, most of them long.", 30},
		{longSenderName + " <" + longSenderAddress + ">", "test@example.com", "Re: Fwd: Re: Quarterly planning for the regional offices, including the budget review, hiring plans, facilities, and the long overdue move of the internal tools to the new platform before the end of the year", "A long sender and a long subject together.", 20},
		{"Bob Example <bob@example.net>", "test@example.com", "Unbroken_identifier_ABCDEFGHIJKLMNOPQRSTUVWXYZ_0123456789_abcdefghijklmnopqrstuvwxyz", "One long word: Pneumonoultramicroscopicsilicovolcanoconiosis_and_more_characters_that_never_break_ABCDEFGHIJKLMNOPQRSTUVWXYZ.", 10},
		{"Bob Example <bob@example.net>", "test@example.com", "Link that runs long", "See https://example.com/projects/2026/quarterly-planning/regional-offices/budget-review/hiring/facilities/internal-tools/migration/final-report?section=appendix&version=17&lang=en for the details.", 5},
	}
	out := make([]seededMessage, 0, len(messages))
	for i, m := range messages {
		headers := []header{
			{"From", m.from},
			{"To", m.to},
			{"Subject", m.subject},
			{"Date", rfc2822Date(now.Add(-time.Duration(m.minutesAgo) * time.Minute))},
			{"Message-ID", fmt.Sprintf("<layout-%d-031@example.com>", i)},
		}
		out = append(out, seededMessage{folder: "INBOX", raw: plainMessage(headers, m.body+"\n")})
	}
	return out
}
