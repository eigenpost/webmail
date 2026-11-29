package compose

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// The reply and forward subject vectors of the compose contract.
func TestReplyAndForwardSubject(t *testing.T) {
	for _, tt := range []struct {
		subject, action, want string
	}{
		{"Lunch", "reply", "Re: Lunch"},
		{"Re: Lunch", "reply", "Re: Lunch"},
		{"AW: Lunch", "reply", "AW: Lunch"},
		{"RE:Lunch", "reply", "RE:Lunch"},
		{"Re[2]: Lunch", "reply", "Re[2]: Lunch"},
		{"Lunch", "forward", "Fwd: Lunch"},
		{"Re: Lunch", "forward", "Fwd: Re: Lunch"},
		{"Fwd: Lunch", "forward", "Fwd: Lunch"},
		{"WG: Lunch", "forward", "WG: Lunch"},
	} {
		got := ReplySubject(tt.subject)
		if tt.action == "forward" {
			got = ForwardSubject(tt.subject)
		}
		if got != tt.want {
			t.Errorf("%s %q = %q, want %q", tt.action, tt.subject, got, tt.want)
		}
	}
}

func refIDs(from, to int) []string {
	var out []string
	for i := from; i <= to; i++ {
		out = append(out, fmt.Sprintf("<r%d@x>", i))
	}
	return out
}

// The References vectors of the compose contract.
func TestReplyReferences(t *testing.T) {
	for _, tt := range []struct {
		name       string
		references string
		want       []string
	}{
		{"none", "", []string{"<a@x>"}},
		{"two", "<r1@x> <r2@x>", []string{"<r1@x>", "<r2@x>", "<a@x>"}},
		{"fifteen", strings.Join(refIDs(1, 15), " "), append(append([]string{"<r1@x>"}, refIDs(7, 15)...), "<a@x>")},
	} {
		inReplyTo, refs := ReplyReferences(tt.references, "<a@x>")
		if inReplyTo != "<a@x>" || !slices.Equal(refs, tt.want) {
			t.Errorf("%s: In-Reply-To %q, References %v, want %v", tt.name, inReplyTo, refs, tt.want)
		}
	}
	if inReplyTo, refs := ReplyReferences("<r1@x>", ""); inReplyTo != "" || refs != nil {
		t.Errorf("no Message-Id: %q %v, want none", inReplyTo, refs)
	}
	if inReplyTo, _ := ReplyReferences("", "a@x"); inReplyTo != "<a@x>" {
		t.Errorf("bare Message-Id: %q", inReplyTo)
	}
}

func addressStrings(as []Address) string {
	parts := make([]string, 0, len(as))
	for _, a := range as {
		parts = append(parts, a.String())
	}
	return strings.Join(parts, ", ")
}

// The reply recipients vectors of the compose contract.
func TestReplyRecipients(t *testing.T) {
	own := []string{"me@example.org"}
	for i, tt := range []struct {
		original              Original
		replyTo, allTo, allCc string
	}{
		{Original{From: "alice@example.com", To: "me@example.org"}, "alice@example.com", "alice@example.com", ""},
		{Original{From: "alice@example.com", ReplyTo: "list@example.net", To: "me@example.org"}, "list@example.net", "list@example.net", ""},
		{Original{From: "alice@example.com", To: "me@example.org, bob@example.com", Cc: "carol@example.net"}, "alice@example.com", "alice@example.com", "bob@example.com, carol@example.net"},
		{Original{From: "me@example.org", To: "alice@example.com", Cc: "bob@example.com"}, "alice@example.com", "alice@example.com", "bob@example.com"},
		{Original{From: "me@example.org", To: "me@example.org"}, "me@example.org", "me@example.org", ""},
		{Original{From: "Alice <ALICE@example.com>", To: "me@example.org", Cc: "alice@example.com"}, "Alice <ALICE@example.com>", "Alice <ALICE@example.com>", ""},
	} {
		to, cc := ReplyRecipients(tt.original, ReplySender, own)
		if got := addressStrings(to); got != tt.replyTo || len(cc) != 0 {
			t.Errorf("row %d reply: To %q Cc %q, want To %q", i+1, got, addressStrings(cc), tt.replyTo)
		}
		to, cc = ReplyRecipients(tt.original, ReplyAll, own)
		if got, gotCc := addressStrings(to), addressStrings(cc); got != tt.allTo || gotCc != tt.allCc {
			t.Errorf("row %d reply all: To %q Cc %q, want To %q Cc %q", i+1, got, gotCc, tt.allTo, tt.allCc)
		}
	}
}

func TestParseAddressList(t *testing.T) {
	for _, tt := range []struct{ header, want string }{
		{`"Doe, Alice" <alice@example.com>, bob@example.org`, `"Doe, Alice" <alice@example.com>, bob@example.org`},
		{`Doe, Alice <alice@example.com>`, `"Doe, Alice" <alice@example.com>`},
		{`Team: alice@example.com, bob@example.org;`, `alice@example.com, bob@example.org`},
		{`bob@example.org (Bob)`, `Bob <bob@example.org>`},
		{`undisclosed-recipients:;`, ``},
	} {
		if got := addressStrings(ParseAddressList(tt.header)); got != tt.want {
			t.Errorf("ParseAddressList(%q) = %q, want %q", tt.header, got, tt.want)
		}
	}
}

// The plain-text quote vectors of the compose contract, in English.
func TestReplyAndForwardBody(t *testing.T) {
	reply := ReplyBody("en", "Sure.", "", Original{Date: "Mon, 2 Nov 2026 10:00:00 +0100", From: "Alice <alice@example.com>", Text: "Lunch?\n\nAt 12"})
	if want := "Sure.\n\nOn Mon, 2 Nov 2026 10:00:00 +0100, Alice wrote:\n> Lunch?\n>\n> At 12"; reply != want {
		t.Errorf("reply = %q, want %q", reply, want)
	}
	reply = ReplyBody("en", "Sure.", "", Original{From: "alice@example.com", Text: "Lunch?"})
	if want := "Sure.\n\nalice@example.com wrote:\n> Lunch?"; reply != want {
		t.Errorf("reply without a date = %q, want %q", reply, want)
	}
	forward := ForwardBody("en", "FYI", "", Original{From: "alice@example.com", Date: "Mon, 2 Nov 2026 10:00:00 +0100", Subject: "Lunch", To: "me@example.org", Text: "Lunch?"})
	if want := "FYI\n\n---------- Forwarded message ----------\nFrom: alice@example.com\nDate: Mon, 2 Nov 2026 10:00:00 +0100\nSubject: Lunch\nTo: me@example.org\n\nLunch?"; forward != want {
		t.Errorf("forward = %q, want %q", forward, want)
	}
}

func TestBodies_SignatureBeforeTheQuote(t *testing.T) {
	if got, want := NewBody("Hi", "Alice"), "Hi\n\n-- \nAlice"; got != want {
		t.Errorf("new = %q, want %q", got, want)
	}
	if got, want := NewBody("Hi", ""), "Hi"; got != want {
		t.Errorf("new without a signature = %q, want %q", got, want)
	}
	got := ReplyBody("en", "Sure.", "Alice", Original{From: "bob@example.org", Text: "Lunch?  \r\n> earlier\r\n\r\n"})
	if want := "Sure.\n\n-- \nAlice\n\nbob@example.org wrote:\n> Lunch?  \n>> earlier"; got != want {
		t.Errorf("reply with a signature = %q, want %q", got, want)
	}
	got = ForwardBody("en", "FYI", "Alice", Original{From: "bob@example.org", Cc: "carol@example.net", Text: "x"})
	if want := "FYI\n\n-- \nAlice\n\n---------- Forwarded message ----------\nFrom: bob@example.org\nCc: carol@example.net\n\nx"; got != want {
		t.Errorf("forward with a signature = %q, want %q", got, want)
	}
}
