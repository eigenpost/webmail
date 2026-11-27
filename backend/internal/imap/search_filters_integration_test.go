//go:build integration

package imap

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

// filterSeed is one message for the filter counts: who it's from and to,
// its flags, the day the server is told it arrived, and its MIME shape.
type filterSeed struct {
	from, to, cc string
	flags        []imap.Flag
	day          int // of November 2026
	// attachment, when non-zero, makes the message multipart/mixed with an
	// attachment of this many bytes; zero makes it plain text.
	attachment int
}

func (m filterSeed) raw(i int) []byte {
	var b strings.Builder
	fmt.Fprintf(&b, "From: %s\r\nTo: %s\r\n", m.from, m.to)
	if m.cc != "" {
		fmt.Fprintf(&b, "Cc: %s\r\n", m.cc)
	}
	date := time.Date(2026, time.November, m.day, 12, 0, 0, 0, time.UTC)
	fmt.Fprintf(&b, "Subject: filter seed %d\r\nDate: %s\r\nMessage-ID: <filter-seed-%d@example.com>\r\nMIME-Version: 1.0\r\n", i, date.Format(time.RFC1123Z), i)
	if m.attachment == 0 {
		b.WriteString("Content-Type: text/plain; charset=utf-8\r\n\r\nplain body\r\n")
		return []byte(b.String())
	}
	b.WriteString("Content-Type: multipart/mixed; boundary=\"seed\"\r\n\r\n")
	b.WriteString("--seed\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nsee attached\r\n")
	b.WriteString("--seed\r\nContent-Type: application/octet-stream\r\nContent-Disposition: attachment; filename=\"data.bin\"\r\nContent-Transfer-Encoding: base64\r\n\r\n")
	// Base64 of zeros, wrapped at 76 characters: 57 raw bytes per line.
	line := strings.Repeat("A", 76) + "\r\n"
	for n := 0; n < m.attachment; n += 57 {
		b.WriteString(line)
	}
	b.WriteString("--seed--\r\n")
	return []byte(b.String())
}

// TestEngine_Integration_SearchFilters seeds a folder whose messages each
// match a known set of filters, then checks each filter's count alone and
// for two pairs.
func TestEngine_Integration_SearchFilters(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	s := connectIntegrationSession(ctx, t)

	folder := fmt.Sprintf("filters-%d", time.Now().UnixNano())
	if err := s.CreateFolder(ctx, "", folder); err != nil {
		t.Fatalf("CreateFolder(%q): %v", folder, err)
	}
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := s.DeleteFolder(cleanupCtx, folder); err != nil {
			t.Errorf("DeleteFolder(%q): %v", folder, err)
		}
	})

	seeds := []filterSeed{
		{from: "alice@example.com", to: "bob@example.org", day: 10},
		{from: "carol@example.net", to: "dave@example.net", cc: "bob@example.org", flags: []imap.Flag{imap.FlagSeen, imap.FlagFlagged}, day: 20, attachment: 2 << 20},
		{from: "alice@example.com", to: "erin@example.net", flags: []imap.Flag{imap.FlagSeen}, day: 25, attachment: 1024},
		{from: "bob@example.org", to: "alice@example.com", flags: []imap.Flag{imap.FlagFlagged}, day: 27},
		{from: "dave@example.net", to: "bob@example.org", flags: []imap.Flag{imap.FlagSeen}, day: 28},
	}
	for i, m := range seeds {
		appendSeed(ctx, t, s, folder, m.raw(i+1), m.flags, time.Date(2026, time.November, m.day, 12, 0, 0, 0, time.UTC))
	}

	nov := func(d int) time.Time { return time.Date(2026, time.November, d, 0, 0, 0, 0, time.UTC) }
	tests := []struct {
		name    string
		filters SearchFilters
		want    int
	}{
		{"unread", SearchFilters{Unread: true}, 2},
		{"flagged", SearchFilters{Flagged: true}, 2},
		{"attachments", SearchFilters{Attachments: true}, 2},
		// Whole addresses: Greenmail reads a FROM, TO or CC value as an
		// address and matches it exactly, where IMAP and other servers
		// match any part.
		{"from", SearchFilters{From: "alice@example.com"}, 2},
		{"to or cc", SearchFilters{To: "bob@example.org"}, 3},
		{"since", SearchFilters{Since: nov(25)}, 3},
		{"until, inclusive", SearchFilters{Until: nov(20)}, 2},
		{"larger", SearchFilters{LargerBytes: 1 << 20}, 1},
		{"unread and flagged", SearchFilters{Unread: true, Flagged: true}, 1},
		{"from and attachments", SearchFilters{From: "alice@example.com", Attachments: true}, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, skipped, err := s.Search(ctx, folder, SearchQuery{Filters: tt.filters, Scope: SearchScopeFolder})
			if err != nil {
				t.Fatalf("Search() error = %v", err)
			}
			if len(skipped) != 0 {
				t.Errorf("skipped = %v, want none", skipped)
			}
			if len(got) != tt.want {
				t.Errorf("Search() = %d messages %v, want %d", len(got), resultUIDs(got), tt.want)
			}
		})
	}
}

// appendSeed appends raw to folder with flags and the given arrival time.
func appendSeed(ctx context.Context, t *testing.T, s *Session, folder string, raw []byte, flags []imap.Flag, received time.Time) {
	t.Helper()
	err := s.runCommand(ctx, func(c *imapclient.Client) error {
		cmd := c.Append(folder, int64(len(raw)), &imap.AppendOptions{Flags: flags, Time: received})
		if _, err := cmd.Write(raw); err != nil {
			return fmt.Errorf("write: %w (close: %v)", err, cmd.Close())
		}
		if err := cmd.Close(); err != nil {
			return fmt.Errorf("close: %w", err)
		}
		_, err := cmd.Wait()
		return err
	})
	if err != nil {
		t.Fatalf("append to %q: %v", folder, err)
	}
}
