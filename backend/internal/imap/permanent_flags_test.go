package imap

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"
)

// TestPermanentFlags covers Engine.PermanentFlags: the list comes from a
// fresh SELECT, so a change on the server shows
// on the next call even with the folder still selected.
func TestPermanentFlags(t *testing.T) {
	t.Parallel()
	folders := []fakeFolder{
		{Name: "INBOX", Delimiter: "/", Attributes: []string{`\HasNoChildren`}, UIDValidity: 1},
	}
	srv := newFakeIMAPServer(t, withFolders(folders))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	s := &Session{}
	if err := s.Connect(ctx, testSessionConfig(srv.Addr())); err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	defer s.Close(context.Background())

	got, err := s.PermanentFlags(ctx, "INBOX")
	if err != nil {
		t.Fatalf("PermanentFlags() error = %v", err)
	}
	if !slices.Contains(got, `\*`) || !slices.Contains(got, `\Answered`) {
		t.Fatalf("PermanentFlags() = %v, want the default list with \\* and \\Answered", got)
	}

	srv.SetPermanentFlags([]string{`\Seen`, `\Answered`})
	got, err = s.PermanentFlags(ctx, "INBOX")
	if err != nil {
		t.Fatalf("PermanentFlags() second call error = %v", err)
	}
	if want := []string{`\Seen`, `\Answered`}; !slices.Equal(got, want) {
		t.Fatalf("PermanentFlags() after change = %v, want %v", got, want)
	}

	_, err = s.PermanentFlags(ctx, "Missing")
	var notFound *ErrNotFound
	if !errors.As(err, &notFound) {
		t.Fatalf("PermanentFlags(Missing) error = %v, want ErrNotFound", err)
	}
}

func TestFlagPermitted(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		permanent []string
		flag      string
		want      bool
	}{
		{"keyword listed", []string{`\Seen`, `$Forwarded`}, `$Forwarded`, true},
		{"keyword listed, other case", []string{`$forwarded`}, `$Forwarded`, true},
		{"keyword through wildcard", []string{`\Seen`, `\*`}, `$Forwarded`, true},
		{"keyword not kept", []string{`\Seen`, `\Answered`}, `$Forwarded`, false},
		{"missing or empty list: attempt", nil, `$Forwarded`, true},
		{"empty slice: attempt", []string{}, `$Forwarded`, true},
		{"system flag listed", []string{`\Answered`}, `\Answered`, true},
		{"system flag not created by wildcard", []string{`\*`}, `\Answered`, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := FlagPermitted(tt.permanent, tt.flag); got != tt.want {
				t.Fatalf("FlagPermitted(%v, %q) = %v, want %v", tt.permanent, tt.flag, got, tt.want)
			}
		})
	}
}
