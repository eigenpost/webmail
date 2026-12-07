// Command seed provisions the disposable dev Greenmail server
// (mail/compose.yaml) with the folder set and sample messages
// used for manually clicking through the frontend during development —
// Eigenpost's own backend has no IMAP-folder/message-creation capability by
// design (it only ever shows whatever a real account's server actually
// has), so this talks raw IMAP directly, from outside the app, using the
// same go-imap/v2 client backend/internal/imap already depends on (no
// second language/toolchain for project tooling).
//
// Most of the volume is generated filler (`generateBulkReceived`/
// `generateBulkSent`) — a few hundred messages per folder so pagination
// (load-more, `PAGE_SIZE` = 50 in `message-list/types.ts`), bulk-select, and
// scrolling can be exercised at something resembling real scale, not just the
// handful of hand-crafted messages below that each exist to exercise one
// specific parsing path (HTML, attachments, RFC 2047 encoded-word subjects,
// non-ASCII bodies).
//
// Idempotent for folders (an already-existing mailbox is reported and
// skipped, not treated as an error). For messages, a folder that already
// has at least one message is left alone unless -force is passed, so
// re-running this after the first successful seed doesn't keep piling up
// duplicate messages.
//
// Usage:
//
//	make seed            # in the mail stack's network
//	go run ./cmd/seed     # from the host, against localhost:3143
//	go run ./cmd/seed -only=023        # 023: Bulk (5,000) and 3 in Junk
//	go run ./cmd/seed -only=023 -new   # 023: one new INBOX message
//	go run ./cmd/seed -only=031        # 031: long senders, subjects, words and links
//	go run ./cmd/seed -only=035        # 035: Arabic and mixed-direction mail
//
// Env vars (all optional, defaults match mail/compose.yaml's greenmail
// service):
//
//	EIGENPOST_SEED_IMAP_HOST (default: localhost)
//	EIGENPOST_SEED_IMAP_PORT (default: 3143)
//	EIGENPOST_SEED_IMAP_USER (default: test)
//	EIGENPOST_SEED_IMAP_PASS (default: testpass)
//	EIGENPOST_SEED_ADDRESS   (default: test@example.com, the mailbox owner in the messages)
//
// On a server that marks its folders (SPECIAL-USE), mail meant for Sent, Trash, Junk and
// the rest goes to the folder marked for it, "Sent Items" say, rather than a second one.
package main

import (
	"bytes"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"log"
	"mime/quotedprintable"
	"net"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

var defaultFolders = []string{"Sent", "Drafts", "Trash", "Junk", "Archive"}

// defaultFolderUse is the SPECIAL-USE mark for each default folder.
var defaultFolderUse = map[string]imap.MailboxAttr{
	"Sent":    imap.MailboxAttrSent,
	"Drafts":  imap.MailboxAttrDrafts,
	"Trash":   imap.MailboxAttrTrash,
	"Junk":    imap.MailboxAttrJunk,
	"Archive": imap.MailboxAttrArchive,
}

// seedFolder maps a default folder to the server's own folder for that use, where it
// has one; folderName looks it up.
var seedFolder = map[string]string{}

func folderName(folder string) string {
	if name, ok := seedFolder[folder]; ok {
		return name
	}
	return folder
}

// seedOwner is the mailbox owner's address the messages use (EIGENPOST_SEED_ADDRESS).
const defaultOwner = "test@example.com"

var seedOwner = defaultOwner

func main() {
	force := flag.Bool("force", false, "seed messages into a folder even if it already has some")
	only := flag.String("only", "", `append just one spec's messages to the existing mail (e.g. "022"), without duplicating the rest`)
	newOnly := flag.Bool("new", false, `with -only=023: append just one new message to INBOX`)
	flag.Parse()
	if *newOnly && *only != "023" {
		log.Fatal("-new needs -only=023")
	}

	host := getenv("EIGENPOST_SEED_IMAP_HOST", "localhost")
	port := getenv("EIGENPOST_SEED_IMAP_PORT", "3143")
	user := getenv("EIGENPOST_SEED_IMAP_USER", "test")
	pass := getenv("EIGENPOST_SEED_IMAP_PASS", "testpass")
	seedOwner = getenv("EIGENPOST_SEED_ADDRESS", defaultOwner)

	addr := host + ":" + port
	c, err := imapclient.DialInsecure(addr, nil)
	if err != nil {
		log.Fatalf("could not connect to %s — is the greenmail container running? (%v)", addr, err)
	}
	defer func() {
		if err := c.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
			log.Printf("close connection to %s: %v", addr, err)
		}
	}()

	if err := c.Login(user, pass).Wait(); err != nil {
		log.Fatalf("login failed for %s@%s: %v", user, addr, err)
	}

	ensureFolders(c, defaultFolders)
	switch *only {
	case "":
		seedAllMessages(c, *force)
	case "023":
		seed023(c, *newOnly)
	default:
		seedOnly(c, *only)
	}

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
	// The server's own folders by use: mail goes there instead of into a second Trash.
	listed, err := c.List("", "*", &imap.ListOptions{ReturnSpecialUse: true}).Collect()
	if err != nil {
		log.Printf("LIST: %v (creating the default folders)", err)
	}
	for _, folder := range folders {
		use, ok := defaultFolderUse[folder]
		if !ok {
			continue
		}
		for _, data := range listed {
			if slices.Contains(data.Attrs, use) {
				seedFolder[folder] = data.Mailbox
				break
			}
		}
	}
	var created, skipped []string
	for _, folder := range folders {
		if name, ok := seedFolder[folder]; ok {
			skipped = append(skipped, name)
			continue
		}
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

// Data pools for `generateBulkReceived`/`generateBulkSent` — deterministic
// (index-driven, not `math/rand`) so a re-run with `-force` reproduces the
// exact same content, cycled/combined across pools for enough apparent
// variety that scrolling through hundreds of rows doesn't look obviously
// copy-pasted.
var (
	bulkFirstNames = []string{
		"Alex", "Jordan", "Taylor", "Morgan", "Casey", "Riley", "Sam", "Jamie",
		"Quinn", "Avery", "Drew", "Skyler", "Reese", "Rowan", "Dakota", "Emerson",
		"Finley", "Harper", "Kai", "Logan", "Priya", "Wei", "Fatima", "Lars",
	}
	bulkLastNames = []string{
		"Chen", "Patel", "Garcia", "Kim", "Nguyen", "Muller", "Silva", "Andersson",
		"Kowalski", "Rossi", "Dubois", "Johansson", "Yamamoto", "Osei", "Haddad",
		"Ivanov", "Costa", "Larsen", "Novak", "Santos",
	}
	bulkDomains = []string{"example.com", "example.org", "work.example", "mailbox.example"}
	bulkTopics  = []string{
		"the migration", "Q3 planning", "the onboarding flow", "the design review",
		"the API contract", "the customer call", "the release", "the budget",
		"the offsite", "the incident postmortem", "the hiring loop", "the roadmap",
		"the pricing page", "the security audit", "the vendor contract",
		"the launch checklist", "the support queue", "the data migration",
	}
	bulkSubjectTemplates = []string{
		"Re: %s update", "Quick question about %s", "%s — action needed",
		"Notes from the %s sync", "Reminder: %s tomorrow", "%s: weekly digest",
		"Follow-up on %s", "%s proposal draft", "Thoughts on %s?",
		"Status: %s", "%s — final call",
	}
	bulkBodies = []string{
		"Just wanted to loop back on this — let me know if you have five minutes this week.",
		"Attaching my notes below. Nothing urgent, just wanted it on record.",
		"Following up since I hadn't heard back — no rush, just checking in.",
		"This turned out bigger than expected, so flagging it early rather than late.",
		"Short version: we're on track. Longer version below if you want the details.",
		"Can we push this to next week? A couple of things came up on my end.",
		"Thanks for the quick turnaround on this — really appreciated.",
		"Sharing this in case it's useful for your side of things too.",
		"No action needed from you, just keeping you in the loop.",
		"Let's sync on this before the end of the week if possible.",
	}
	// Junk-flavored subjects, used only for the Junk folder so it doesn't just
	// look like more ordinary mail.
	bulkJunkSubjects = []string{
		"You've been selected — claim your prize now",
		"Limited time: 70% off everything",
		"Your account needs verification",
		"Congratulations, you're our lucky winner",
		"Act now — offer expires tonight",
		"Free trial ending — upgrade today",
		"Re: your recent inquiry (unsubscribe anytime)",
		"Exclusive deal just for you",
	}
)

// generateBulkReceived builds `count` synthetic received messages for
// `folder`, spread linearly from `newestAge` to `oldestAge` before `now`
// (oldest first, so append order — which becomes UID order on a real IMAP
// server — puts the newest generated message right before whatever
// hand-crafted messages the caller appends after it). `unreadFraction` of the
// batch (its newest end) is left without `\Seen`; every ~17th message also
// gets `\Flagged`, just for a little variety when testing flag-related UI.
func generateBulkReceived(folder string, count int, now time.Time, newestAge, oldestAge time.Duration, unreadFraction float64) []seededMessage {
	if count <= 0 {
		return nil
	}
	isJunk := folder == "Junk"
	msgs := make([]seededMessage, 0, count)
	unreadStart := int(float64(count) * (1 - unreadFraction))
	for i := range count {
		first := bulkFirstNames[i%len(bulkFirstNames)]
		last := bulkLastNames[(i/len(bulkFirstNames))%len(bulkLastNames)]
		domain := bulkDomains[i%len(bulkDomains)]
		senderEmail := strings.ToLower(first) + "." + strings.ToLower(last) + "@" + domain
		senderName := first + " " + last

		var subject string
		if isJunk {
			subject = bulkJunkSubjects[i%len(bulkJunkSubjects)]
		} else {
			topic := bulkTopics[i%len(bulkTopics)]
			subject = fmt.Sprintf(bulkSubjectTemplates[i%len(bulkSubjectTemplates)], topic)
		}
		body := bulkBodies[i%len(bulkBodies)]

		// oldest (i=0) at oldestAge, newest (i=count-1) at newestAge.
		frac := 0.0
		if count > 1 {
			frac = float64(i) / float64(count-1)
		}
		age := oldestAge - time.Duration(frac*float64(oldestAge-newestAge))
		date := now.Add(-age)

		var flags []imap.Flag
		if i < unreadStart {
			flags = append(flags, imap.FlagSeen)
		}
		if i%17 == 0 {
			flags = append(flags, imap.FlagFlagged)
		}

		raw := []byte(
			"From: " + senderName + " <" + senderEmail + ">" + crlf +
				"To: test@example.com" + crlf +
				"Subject: " + subject + crlf +
				"Date: " + rfc2822Date(date) + crlf +
				"Content-Type: text/plain; charset=utf-8" + crlf +
				crlf +
				body + crlf,
		)
		msgs = append(msgs, seededMessage{folder: folder, flags: flags, raw: raw})
	}
	return msgs
}

// generateBulkSent mirrors generateBulkReceived for the Sent folder: fixed
// `From: test@example.com`, varied `To:`, always `\Seen` (you've necessarily
// already "read" mail you sent).
func generateBulkSent(count int, now time.Time, newestAge, oldestAge time.Duration) []seededMessage {
	if count <= 0 {
		return nil
	}
	msgs := make([]seededMessage, 0, count)
	for i := range count {
		first := bulkFirstNames[i%len(bulkFirstNames)]
		last := bulkLastNames[(i/len(bulkFirstNames))%len(bulkLastNames)]
		domain := bulkDomains[i%len(bulkDomains)]
		recipientEmail := strings.ToLower(first) + "." + strings.ToLower(last) + "@" + domain
		topic := bulkTopics[i%len(bulkTopics)]
		subject := fmt.Sprintf(bulkSubjectTemplates[i%len(bulkSubjectTemplates)], topic)
		body := bulkBodies[(i+3)%len(bulkBodies)]

		frac := 0.0
		if count > 1 {
			frac = float64(i) / float64(count-1)
		}
		age := oldestAge - time.Duration(frac*float64(oldestAge-newestAge))
		date := now.Add(-age)

		raw := []byte(
			"From: test@example.com" + crlf +
				"To: " + recipientEmail + crlf +
				"Subject: " + subject + crlf +
				"Date: " + rfc2822Date(date) + crlf +
				"Content-Type: text/plain; charset=utf-8" + crlf +
				crlf +
				body + crlf,
		)
		msgs = append(msgs, seededMessage{folder: "Sent", flags: []imap.Flag{imap.FlagSeen}, raw: raw})
	}
	return msgs
}

func seedAllMessages(c *imapclient.Client, force bool) {
	now := time.Now()

	// Bulk filler (`generateBulkReceived`/`generateBulkSent` below) is appended
	// *before* the hand-crafted "hero" messages in each folder's slice, and is
	// itself built oldest-first — append order becomes UID order on a real IMAP
	// server, so this leaves the hand-crafted messages (which exercise specific
	// parsing paths: HTML, attachments, encoded-word subjects) sitting at the
	// newest/highest-UID end of each folder, exactly where a person clicking
	// through the dev app would look first, with hundreds of realistic messages
	// reachable below via "Load more" for pagination/bulk-select testing at
	// actual scale (`PAGE_SIZE` in `message-list.tsx` is 50).
	messages := []seededMessage{}
	messages = append(messages, generateBulkReceived("INBOX", 300, now, 4*24*time.Hour, 94*24*time.Hour, 0.20)...)
	messages = append(messages,
		seededMessage{folder: "INBOX", flags: nil, raw: msgWelcome(now)},
		seededMessage{folder: "INBOX", flags: nil, raw: msgCafeMeeting(now)},
		seededMessage{folder: "INBOX", flags: nil, raw: msgNewsletterHTML(now)},
		seededMessage{folder: "INBOX", flags: []imap.Flag{imap.FlagSeen}, raw: msgInvoiceWithAttachment(now)},
		seededMessage{folder: "INBOX", flags: []imap.Flag{imap.FlagSeen}, raw: msgRoadmapQuestion(now)},
	)
	messages = append(messages, messages017(now)...)
	messages = append(messages, generateBulkSent(40, now, 5*24*time.Hour, 80*24*time.Hour)...)
	messages = append(messages, seededMessage{folder: "Sent", flags: []imap.Flag{imap.FlagSeen}, raw: msgSentKickoff(now)})
	messages = append(messages, messages018(now)...)
	messages = append(messages, messages022(now)...)
	messages = append(messages, seededMessage{folder: "Drafts", flags: []imap.Flag{imap.FlagDraft, imap.FlagSeen}, raw: msgDraftBudget(now)})
	messages = append(messages, generateBulkReceived("Archive", 40, now, 4*24*time.Hour, 120*24*time.Hour, 0.05)...)
	messages = append(messages, seededMessage{folder: "Archive", flags: []imap.Flag{imap.FlagSeen}, raw: msgArchivedOldUpdate(now)})
	messages = append(messages, generateBulkReceived("Trash", 30, now, 1*24*time.Hour, 60*24*time.Hour, 0.05)...)
	messages = append(messages, seededMessage{folder: "Trash", flags: []imap.Flag{imap.FlagSeen, imap.FlagDeleted}, raw: msgTrashedPromo(now)})
	messages = append(messages, generateBulkReceived("Junk", 25, now, 1*24*time.Hour, 45*24*time.Hour, 0.85)...)

	byFolder := map[string][]seededMessage{}
	for _, m := range messages {
		byFolder[m.folder] = append(byFolder[m.folder], m)
	}

	for folder, msgs := range byFolder {
		folder = folderName(folder)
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

// seedOnly appends the messages a later spec added to an already-seeded mailbox, so its
// test mail can be added without reseeding (and duplicating) everything else.
func seedOnly(c *imapclient.Client, spec string) {
	sets := map[string]func(time.Time) []seededMessage{"022": messages022, "031": messages031, "035": messages035, "colours": messagesColours}
	set, ok := sets[spec]
	if !ok {
		log.Fatalf("-only %q: no such message set (have: 022, 023, 031, 035, colours)", spec)
	}
	msgs := set(time.Now())
	for _, m := range msgs {
		appendMessage(c, m)
	}
	fmt.Printf("Appended %d message(s) for %s\n", len(msgs), spec)
}

func appendMessage(c *imapclient.Client, m seededMessage) {
	folder := folderName(m.folder)
	raw := m.raw
	if seedOwner != defaultOwner {
		raw = bytes.ReplaceAll(raw, []byte(defaultOwner), []byte(seedOwner))
	}
	options := &imap.AppendOptions{Flags: m.flags}
	cmd := c.Append(folder, int64(len(raw)), options)
	if _, err := cmd.Write(raw); err != nil {
		log.Fatalf("APPEND to %s: write: %v", folder, err)
	}
	if err := cmd.Close(); err != nil {
		log.Fatalf("APPEND to %s: close: %v", folder, err)
	}
	if _, err := cmd.Wait(); err != nil {
		log.Fatalf("APPEND to %s: %v", folder, err)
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
	// Writes go to a bytes.Buffer, which cannot fail; an error here is a
	// broken invariant, so the seed stops rather than send a mangled body.
	if _, err := w.Write([]byte(s)); err != nil {
		log.Fatalf("quoted-printable encode: %v", err)
	}
	if err := w.Close(); err != nil {
		log.Fatalf("quoted-printable encode: %v", err)
	}
	return buf.String()
}

// msgWelcome is a bare single-part text/plain message — the simplest case,
// no encoding/charset tricks.
func msgWelcome(now time.Time) []byte {
	return []byte(
		"From: Eigenpost Team <team@example.com>" + crlf +
			"To: test@example.com" + crlf +
			"Subject: Welcome to Eigenpost" + crlf +
			"Date: " + rfc2822Date(now.Add(-2*time.Hour)) + crlf +
			"Content-Type: text/plain; charset=utf-8" + crlf +
			crlf +
			"Hi there," + crlf +
			crlf +
			"Welcome to Eigenpost — your mailbox is connected and ready to go. This is a" + crlf +
			"plain-text message with nothing fancy going on: no attachments, no HTML," + crlf +
			"just a bare text/plain body." + crlf +
			crlf +
			"— The Eigenpost Team" + crlf,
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
	text := "Eigenpost Weekly — HTML version not showing? Here's the plain-text copy.\r\n\r\nThis week: message actions shipped (mark read/unread, archive, delete, reply).\r\n"
	html := "<html><head><style>.hl { color: #2563eb; font-weight: 600; } body { font-family: sans-serif; }</style></head>" +
		"<body><p>Eigenpost <span class=\"hl\">Weekly</span></p>" +
		"<p style=\"color: #16a34a;\">This week: message actions shipped — mark read/unread, archive, delete, and reply.</p>" +
		"<p>Thanks for reading!</p></body></html>"

	var buf bytes.Buffer
	buf.WriteString("From: Eigenpost Newsletter <newsletter@example.com>" + crlf)
	buf.WriteString("To: test@example.com" + crlf)
	buf.WriteString("Subject: Your Weekly Eigenpost Newsletter" + crlf)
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

// msgDraftBudget is an unfinished draft, shaped like the drafts Eigenpost
// itself stores: a
// Bcc header and a Message-Id, flagged \Draft \Seen by the caller.
func msgDraftBudget(now time.Time) []byte {
	return []byte(
		"From: test@example.com" + crlf +
			"To: finance@example.com" + crlf +
			"Cc: team@example.com" + crlf +
			"Bcc: manager@example.com" + crlf +
			"Subject: Budget proposal (draft)" + crlf +
			"Date: " + rfc2822Date(now.Add(-2*time.Hour)) + crlf +
			"Message-Id: <seed-draft-budget@eigenpost.local>" + crlf +
			"Content-Type: text/plain; charset=utf-8" + crlf +
			crlf +
			"Hi all, here is a first pass at next quarter's numbers. Still to do:" + crlf +
			"- confirm the travel line" + crlf,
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
