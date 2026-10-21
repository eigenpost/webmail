package main

import (
	"bytes"
	"io"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-message"
	"github.com/emersion/go-message/mail"
)

func TestMessages018Parse(t *testing.T) {
	now := time.Date(2026, 10, 21, 12, 0, 0, 0, time.UTC)
	refs := make([]string, 15)
	for i := range refs {
		refs[i] = "<r" + itoa(i+1) + "@example.com>"
	}

	cases := []struct {
		name   string
		raw    []byte
		want   map[string]string // every header but Date, MIME-Version and Content-Type
		body   string
		folder string
	}{
		{name: "reply-to", raw: msgEventRegistration(now), folder: "INBOX", want: map[string]string{
			"From":       "Example Events <noreply@example.com>",
			"Reply-To":   "Alice Example <alice@example.org>, events@example.net",
			"To":         "test@example.com",
			"Subject":    "Event registration",
			"Message-Id": "<event-registration-018@example.com>",
		}, body: "autumn meetup"},
		{name: "long thread", raw: msgLongThread(now), folder: "INBOX", want: map[string]string{
			"From":        "Bob Example <bob@example.net>",
			"To":          "test@example.com",
			"Subject":     "Re: Long thread",
			"Message-Id":  "<r16@example.com>",
			"In-Reply-To": "<r15@example.com>",
			"References":  strings.Join(refs, " "),
		}, body: "long conversation"},
		{name: "no message id", raw: msgNoMessageID(now), folder: "INBOX", want: map[string]string{
			"From":    "Bob Example <bob@example.net>",
			"To":      "test@example.com",
			"Subject": "No message id",
		}, body: "no Message-ID"},
		{name: "AW prefix", raw: msgQuarterlyFigures(now), folder: "INBOX", want: map[string]string{
			"From":       "Alice Example <alice@example.org>",
			"To":         "test@example.com",
			"Subject":    "AW: Quarterly figures",
			"Message-Id": "<quarterly-figures-018@example.org>",
		}, body: "figures"},
		{name: "Re[2] prefix", raw: msgVenue(now), folder: "INBOX", want: map[string]string{
			"From":       "Bob Example <bob@example.net>",
			"To":         "test@example.com",
			"Subject":    "Re[2]: Venue",
			"Message-Id": "<venue-018@example.net>",
		}, body: "second room"},
		{name: "sent", raw: msgProjectPlan(now), folder: "Sent", want: map[string]string{
			"From":       "test@example.com",
			"To":         "Alice Example <alice@example.org>",
			"Cc":         "Bob Example <bob@example.net>, test@example.com",
			"Subject":    "Project plan",
			"Message-Id": "<project-plan-018@example.com>",
		}, body: "project plan"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e, err := message.Read(bytes.NewReader(tc.raw))
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			got := map[string]string{}
			var keys []string
			for f := e.Header.Fields(); f.Next(); {
				k := f.Key()
				if _, dup := got[k]; dup {
					t.Errorf("header %s appears twice", k)
				}
				got[k] = strings.Join(strings.Fields(f.Value()), " ")
				keys = append(keys, k)
			}
			sort.Strings(keys)

			mh := mail.Header{Header: e.Header}
			if d, err := mh.Date(); err != nil || d.IsZero() {
				t.Errorf("Date = %v, %v", d, err)
			}
			if ct, _, err := mh.ContentType(); err != nil || ct != "text/plain" {
				t.Errorf("Content-Type = %q, %v", ct, err)
			}
			for _, k := range []string{"Date", "Mime-Version", "Content-Type"} {
				delete(got, k)
			}
			for k, v := range tc.want {
				if got[k] != v {
					t.Errorf("%s = %q, want %q", k, got[k], v)
				}
			}
			for k := range got {
				if _, ok := tc.want[k]; !ok {
					t.Errorf("unexpected header %s (headers %v)", k, keys)
				}
			}
			for _, a := range []string{"From", "To", "Cc", "Reply-To"} {
				if tc.want[a] == "" {
					continue
				}
				if _, err := mh.AddressList(a); err != nil {
					t.Errorf("%s does not parse as addresses: %v", a, err)
				}
			}
			if tc.want["Message-Id"] != "" {
				if id, err := mh.MessageID(); err != nil || "<"+id+">" != tc.want["Message-Id"] {
					t.Errorf("MessageID() = %q, %v", id, err)
				}
			}
			if tc.want["References"] != "" {
				ids, err := mh.MsgIDList("References")
				if err != nil || len(ids) != 15 || ids[0] != "r1@example.com" || ids[14] != "r15@example.com" {
					t.Errorf("References = %v, %v", ids, err)
				}
			}
			body, err := io.ReadAll(e.Body)
			if err != nil {
				t.Fatalf("body: %v", err)
			}
			if !strings.Contains(string(body), tc.body) {
				t.Errorf("body %q lacks %q", body, tc.body)
			}
		})
	}

	msgs := messages018(now)
	if len(msgs) != len(cases) {
		t.Fatalf("messages018 returns %d messages, want %d", len(msgs), len(cases))
	}
	for _, tc := range cases {
		found := false
		for _, m := range msgs {
			if bytes.Equal(m.raw, tc.raw) {
				found = true
				if m.folder != tc.folder {
					t.Errorf("%s: folder %s, want %s", tc.name, m.folder, tc.folder)
				}
			}
		}
		if !found {
			t.Errorf("%s: not in messages018", tc.name)
		}
	}
}
