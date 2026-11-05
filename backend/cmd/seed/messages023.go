package main

// Test mail for specs/023-everyday-essentials (`-only=023`): a folder "Bulk"
// holding 5,000 small messages for Delete all (topped up to that count, so a
// re-run after emptying it refills it), three spam messages in Junk for
// Spam / Not spam and Empty, and, with `-new`, one new INBOX message for the
// folder total's live update.

import (
	"fmt"
	"log"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

const (
	bulk023Folder = "Bulk"
	bulk023Count  = 5000
	// bulk023Batch is how many APPENDs are in flight before waiting for
	// their replies: one round trip per batch instead of per message.
	bulk023Batch = 250
)

// seed023 appends the 023 test mail; with newOnly just the one INBOX
// message.
func seed023(c *imapclient.Client, newOnly bool) {
	now := time.Now()
	if newOnly {
		appendMessage(c, seededMessage{folder: "INBOX", raw: newArrival023(now)})
		fmt.Println("Appended 1 message to INBOX")
		return
	}

	ensureFolders(c, []string{bulk023Folder})

	for i := range 3 {
		appendMessage(c, seededMessage{folder: "Junk", raw: spam023(now, i)})
	}
	fmt.Println("Appended 3 message(s) to Junk")

	status, err := c.Status(bulk023Folder, &imap.StatusOptions{NumMessages: true}).Wait()
	if err != nil {
		log.Fatalf("STATUS %s: %v", bulk023Folder, err)
	}
	have := 0
	if status.NumMessages != nil {
		have = int(*status.NumMessages)
	}
	need := bulk023Count - have
	if need <= 0 {
		fmt.Printf("%s already has %d message(s)\n", bulk023Folder, have)
		return
	}
	appendPipelined(c, bulk023Folder, need, func(i int) []byte { return bulk023(now, have+i) })
	fmt.Printf("Appended %d message(s) to %s (now %d)\n", need, bulk023Folder, bulk023Count)
}

// appendPipelined appends count messages, raw(i) for i in [0, count), to
// folder with \Seen, sending bulk023Batch APPENDs before waiting for their
// replies.
func appendPipelined(c *imapclient.Client, folder string, count int, raw func(int) []byte) {
	options := &imap.AppendOptions{Flags: []imap.Flag{imap.FlagSeen}}
	pending := make([]*imapclient.AppendCommand, 0, bulk023Batch)
	wait := func() {
		for _, cmd := range pending {
			if _, err := cmd.Wait(); err != nil {
				log.Fatalf("APPEND to %s: %v", folder, err)
			}
		}
		pending = pending[:0]
	}
	for i := range count {
		msg := raw(i)
		cmd := c.Append(folder, int64(len(msg)), options)
		if _, err := cmd.Write(msg); err != nil {
			log.Fatalf("APPEND to %s: write: %v", folder, err)
		}
		if err := cmd.Close(); err != nil {
			log.Fatalf("APPEND to %s: close: %v", folder, err)
		}
		pending = append(pending, cmd)
		if len(pending) == bulk023Batch {
			wait()
		}
	}
	wait()
}

// bulk023 is Bulk message n: small, plain, from Alice or Bob, a minute
// apart, newest last.
func bulk023(now time.Time, n int) []byte {
	from := "Alice Example <alice@example.org>"
	if n%2 == 1 {
		from = "Bob Example <bob@example.net>"
	}
	return plainMessage([]header{
		{"From", from},
		{"To", "test@example.com"},
		{"Subject", fmt.Sprintf("Bulk test %04d", n+1)},
		{"Date", rfc2822Date(now.Add(-time.Duration(bulk023Count-n) * time.Minute))},
	}, fmt.Sprintf("Bulk test message %d.\n", n+1))
}

var spamSubjects023 = []string{
	"You have won a prize",
	"Limited offer: 90% off",
	"Verify your account now",
}

// spam023 is Junk message i.
func spam023(now time.Time, i int) []byte {
	return plainMessage([]header{
		{"From", fmt.Sprintf("Offers <offers%d@example.net>", i+1)},
		{"To", "test@example.com"},
		{"Subject", spamSubjects023[i%len(spamSubjects023)]},
		{"Date", rfc2822Date(now.Add(-time.Duration(3-i) * time.Hour))},
	}, "Click here to claim it.\n")
}

// newArrival023 is the `-new` INBOX message; its subject carries the time
// so successive runs are told apart.
func newArrival023(now time.Time) []byte {
	return plainMessage([]header{
		{"From", "Bob Example <bob@example.net>"},
		{"To", "test@example.com"},
		{"Subject", "New arrival " + now.Format("15:04:05")},
		{"Date", rfc2822Date(now)},
	}, "A new message for the folder total.\n")
}
