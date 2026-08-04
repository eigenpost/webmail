// Command seed provisions the disposable dev/test Greenmail server
// (backend/docker-compose.test.yml) with the folder set and sample messages
// used for manually clicking through the frontend during development —
// Imapio's own backend has no IMAP-folder/message-creation capability by
// design (it only ever shows whatever a real account's server actually
// has), so this talks raw IMAP directly, from outside the app, using the
// same go-imap/v2 client backend/internal/imap already depends on (no
// second language/toolchain for project tooling).
//
// Idempotent for folders (an already-existing mailbox is reported and
// skipped, not treated as an error). For messages, a folder that already
// has at least one message is left alone unless -force is passed, so
// re-running this after the first successful seed doesn't keep piling up
// duplicate messages.
//
// Usage:
//
//	docker compose -f backend/docker-compose.test.yml up -d greenmail
//	go run ./cmd/seed
//
// Env vars (all optional, defaults match docker-compose.test.yml's greenmail
// service):
//
//	IMAPIO_SEED_IMAP_HOST (default: localhost)
//	IMAPIO_SEED_IMAP_PORT (default: 3143)
//	IMAPIO_SEED_IMAP_USER (default: test)
//	IMAPIO_SEED_IMAP_PASS (default: testpass)
package main

import (
	"bytes"
	"encoding/base64"
	"flag"
	"fmt"
	"log"
	"mime/quotedprintable"
	"os"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

var defaultFolders = []string{"Sent", "Drafts", "Trash", "Junk", "Archive"}

func main() {
	force := flag.Bool("force", false, "seed messages into a folder even if it already has some")
	flag.Parse()

	host := getenv("IMAPIO_SEED_IMAP_HOST", "localhost")
	port := getenv("IMAPIO_SEED_IMAP_PORT", "3143")
	user := getenv("IMAPIO_SEED_IMAP_USER", "test")
	pass := getenv("IMAPIO_SEED_IMAP_PASS", "testpass")

	addr := host + ":" + port
	c, err := imapclient.DialInsecure(addr, nil)
	if err != nil {
		log.Fatalf("could not connect to %s — is the greenmail container running? (%v)", addr, err)
	}
	defer c.Close()

	if err := c.Login(user, pass).Wait(); err != nil {
		log.Fatalf("login failed for %s@%s: %v", user, addr, err)
	}

	ensureFolders(c, defaultFolders)
	seedAllMessages(c, *force)

	if err := c.Logout().Wait(); err != nil {
		log.Printf("logout: %v", err)
	}
}

func getenv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func ensureFolders(c *imapclient.Client, folders []string) {
	var created, skipped []string
	for _, folder := range folders {
		if err := c.Create(folder, nil).Wait(); err != nil {
			// Greenmail returns NO for an already-existing mailbox — the
			// common, expected case on a re-run, not a real failure.
			skipped = append(skipped, folder)
		} else {
			created = append(created, folder)
		}
	}
	if len(created) > 0 {
		fmt.Printf("Created folders: %v\n", created)
	}
	if len(skipped) > 0 {
		fmt.Printf("Folders already existed (skipped): %v\n", skipped)
	}
}

// seededMessage is one message to APPEND into a given folder.
type seededMessage struct {
	folder string
	flags  []imap.Flag
	raw    []byte
}

func seedAllMessages(c *imapclient.Client, force bool) {
	now := time.Now()
	messages := []seededMessage{
		{folder: "INBOX", flags: nil, raw: msgWelcome(now)},
		{folder: "INBOX", flags: nil, raw: msgCafeMeeting(now)},
		{folder: "INBOX", flags: nil, raw: msgNewsletterHTML(now)},
		{folder: "INBOX", flags: []imap.Flag{imap.FlagSeen}, raw: msgInvoiceWithAttachment(now)},
		{folder: "INBOX", flags: []imap.Flag{imap.FlagSeen}, raw: msgRoadmapQuestion(now)},
		{folder: "Sent", flags: []imap.Flag{imap.FlagSeen}, raw: msgSentKickoff(now)},
		{folder: "Archive", flags: []imap.Flag{imap.FlagSeen}, raw: msgArchivedOldUpdate(now)},
		{folder: "Trash", flags: []imap.Flag{imap.FlagSeen, imap.FlagDeleted}, raw: msgTrashedPromo(now)},
	}

	byFolder := map[string][]seededMessage{}
	for _, m := range messages {
		byFolder[m.folder] = append(byFolder[m.folder], m)
	}

	for folder, msgs := range byFolder {
		if !force {
			status, err := c.Status(folder, &imap.StatusOptions{NumMessages: true}).Wait()
			if err != nil {
				log.Printf("STATUS %s: %v (seeding anyway)", folder, err)
			} else if status.NumMessages != nil && *status.NumMessages > 0 {
				fmt.Printf("%s already has %d message(s), skipping (use -force to reseed)\n", folder, *status.NumMessages)
				continue
			}
		}
		for _, m := range msgs {
			appendMessage(c, m)
		}
		fmt.Printf("Seeded %d message(s) into %s\n", len(msgs), folder)
	}
}

func appendMessage(c *imapclient.Client, m seededMessage) {
	options := &imap.AppendOptions{Flags: m.flags}
	cmd := c.Append(m.folder, int64(len(m.raw)), options)
	if _, err := cmd.Write(m.raw); err != nil {
		log.Fatalf("APPEND to %s: write: %v", m.folder, err)
	}
	if err := cmd.Close(); err != nil {
		log.Fatalf("APPEND to %s: close: %v", m.folder, err)
	}
	if _, err := cmd.Wait(); err != nil {
		log.Fatalf("APPEND to %s: %v", m.folder, err)
	}
}

const crlf = "\r\n"

func rfc2822Date(t time.Time) string {
	return t.Format("Mon, 2 Jan 2006 15:04:05 -0700")
}

func encodeWordUTF8B(s string) string {
	return "=?UTF-8?B?" + base64.StdEncoding.EncodeToString([]byte(s)) + "?="
}

func quotedPrintableString(s string) string {
	var buf bytes.Buffer
	w := quotedprintable.NewWriter(&buf)
	_, _ = w.Write([]byte(s))
	_ = w.Close()
	return buf.String()
}

// msgWelcome is a bare single-part text/plain message — the simplest case,
// no encoding/charset tricks.
func msgWelcome(now time.Time) []byte {
	return []byte(
		"From: Imapio Team <team@example.com>" + crlf +
			"To: test@example.com" + crlf +
			"Subject: Welcome to Imapio" + crlf +
			"Date: " + rfc2822Date(now.Add(-2*time.Hour)) + crlf +
			"Content-Type: text/plain; charset=utf-8" + crlf +
			crlf +
			"Hi there," + crlf +
			crlf +
			"Welcome to Imapio — your mailbox is connected and ready to go. This is a" + crlf +
			"plain-text message with nothing fancy going on: no attachments, no HTML," + crlf +
			"just a bare text/plain body." + crlf +
			crlf +
			"— The Imapio Team" + crlf,
	)
}

// msgCafeMeeting exercises RFC 2047 encoded-word subject decoding and
// quoted-printable + non-ASCII UTF-8 body decoding (café, emoji).
func msgCafeMeeting(now time.Time) []byte {
	subject := encodeWordUTF8B("Café Meeting Notes ☕")
	body := quotedPrintableString(
		"Bonjour !" + crlf +
			crlf +
			"Quick recap from today's café meeting — plans are moving along nicely 🎉." + crlf +
			"A few non-ASCII characters to make sure decoding holds up: café, naïve," + crlf +
			"Zürich, 日本語, emoji 🚀✅." + crlf +
			crlf +
			"À bientôt," + crlf +
			"Nadia" + crlf,
	)
	return []byte(
		"From: Nadia Dubois <nadia@example.com>" + crlf +
			"To: test@example.com" + crlf +
			"Subject: " + subject + crlf +
			"Date: " + rfc2822Date(now.Add(-90*time.Minute)) + crlf +
			"Content-Type: text/plain; charset=utf-8" + crlf +
			"Content-Transfer-Encoding: quoted-printable" + crlf +
			crlf +
			body,
	)
}

// msgNewsletterHTML is a multipart/alternative text+HTML message with an
// inline <style> block and inline style="" attributes, exercising the
// sandboxed-iframe HTML rendering path (and confirming style survives
// sanitization).
func msgNewsletterHTML(now time.Time) []byte {
	boundary := "NEWSLETTER-BOUNDARY-0001"
	text := "Imapio Weekly — HTML version not showing? Here's the plain-text copy.\r\n\r\nThis week: message actions shipped (mark read/unread, archive, delete, reply).\r\n"
	html := "<html><head><style>.hl { color: #2563eb; font-weight: 600; } body { font-family: sans-serif; }</style></head>" +
		"<body><p>Imapio <span class=\"hl\">Weekly</span></p>" +
		"<p style=\"color: #16a34a;\">This week: message actions shipped — mark read/unread, archive, delete, and reply.</p>" +
		"<p>Thanks for reading!</p></body></html>"

	var buf bytes.Buffer
	buf.WriteString("From: Imapio Newsletter <newsletter@example.com>" + crlf)
	buf.WriteString("To: test@example.com" + crlf)
	buf.WriteString("Subject: Your Weekly Imapio Newsletter" + crlf)
	buf.WriteString("Date: " + rfc2822Date(now.Add(-26*time.Hour)) + crlf)
	buf.WriteString("Content-Type: multipart/alternative; boundary=\"" + boundary + "\"" + crlf)
	buf.WriteString(crlf)
	buf.WriteString("--" + boundary + crlf)
	buf.WriteString("Content-Type: text/plain; charset=utf-8" + crlf)
	buf.WriteString(crlf)
	buf.WriteString(text + crlf)
	buf.WriteString("--" + boundary + crlf)
	buf.WriteString("Content-Type: text/html; charset=utf-8" + crlf)
	buf.WriteString(crlf)
	buf.WriteString(html + crlf)
	buf.WriteString("--" + boundary + "--" + crlf)
	return buf.Bytes()
}

// msgInvoiceWithAttachment is a multipart/mixed message with a small
// text/plain attachment, exercising the attachment-listing/download path.
func msgInvoiceWithAttachment(now time.Time) []byte {
	boundary := "INVOICE-BOUNDARY-0002"
	attachmentContent := "Invoice #1042\r\nAmount due: $42.00\r\nDue date: 2026-08-15\r\n"
	attachmentB64 := base64.StdEncoding.EncodeToString([]byte(attachmentContent))

	var buf bytes.Buffer
	buf.WriteString("From: Billing <billing@example.com>" + crlf)
	buf.WriteString("To: test@example.com" + crlf)
	buf.WriteString("Subject: Invoice #1042" + crlf)
	buf.WriteString("Date: " + rfc2822Date(now.Add(-3*24*time.Hour)) + crlf)
	buf.WriteString("Content-Type: multipart/mixed; boundary=\"" + boundary + "\"" + crlf)
	buf.WriteString(crlf)
	buf.WriteString("--" + boundary + crlf)
	buf.WriteString("Content-Type: text/plain; charset=utf-8" + crlf)
	buf.WriteString(crlf)
	buf.WriteString("Hi," + crlf + crlf + "Please find invoice #1042 attached." + crlf + crlf + "Thanks," + crlf + "Billing Team" + crlf)
	buf.WriteString("--" + boundary + crlf)
	buf.WriteString("Content-Type: text/plain; name=\"invoice-1042.txt\"" + crlf)
	buf.WriteString("Content-Disposition: attachment; filename=\"invoice-1042.txt\"" + crlf)
	buf.WriteString("Content-Transfer-Encoding: base64" + crlf)
	buf.WriteString(crlf)
	buf.WriteString(attachmentB64 + crlf)
	buf.WriteString("--" + boundary + "--" + crlf)
	return buf.Bytes()
}

// msgRoadmapQuestion is a plain, already-read message from a named
// colleague — a natural candidate for manually testing Reply's quote/
// pre-fill behavior.
func msgRoadmapQuestion(now time.Time) []byte {
	return []byte(
		"From: Sam Rivera <sam@example.com>" + crlf +
			"To: test@example.com" + crlf +
			"Subject: Question about the roadmap" + crlf +
			"Date: " + rfc2822Date(now.Add(-5*time.Hour)) + crlf +
			"Content-Type: text/plain; charset=utf-8" + crlf +
			crlf +
			"Hey," + crlf +
			crlf +
			"Do we have a rough ETA on the search feature? A few people have been" + crlf +
			"asking and I want to set expectations correctly." + crlf +
			crlf +
			"Thanks," + crlf +
			"Sam" + crlf,
	)
}

func msgSentKickoff(now time.Time) []byte {
	return []byte(
		"From: test@example.com" + crlf +
			"To: team@example.com" + crlf +
			"Subject: Re: Project Kickoff" + crlf +
			"Date: " + rfc2822Date(now.Add(-6*time.Hour)) + crlf +
			"Content-Type: text/plain; charset=utf-8" + crlf +
			crlf +
			"Sounds good, see everyone there." + crlf,
	)
}

func msgArchivedOldUpdate(now time.Time) []byte {
	return []byte(
		"From: Status Bot <status@example.com>" + crlf +
			"To: test@example.com" + crlf +
			"Subject: [Resolved] Scheduled maintenance complete" + crlf +
			"Date: " + rfc2822Date(now.Add(-30*24*time.Hour)) + crlf +
			"Content-Type: text/plain; charset=utf-8" + crlf +
			crlf +
			"Scheduled maintenance completed successfully. No action needed." + crlf,
	)
}

func msgTrashedPromo(now time.Time) []byte {
	return []byte(
		"From: Deals <deals@example.com>" + crlf +
			"To: test@example.com" + crlf +
			"Subject: 50% off — today only!" + crlf +
			"Date: " + rfc2822Date(now.Add(-10*24*time.Hour)) + crlf +
			"Content-Type: text/plain; charset=utf-8" + crlf +
			crlf +
			"Don't miss out on huge savings. Unsubscribe anytime." + crlf,
	)
}
