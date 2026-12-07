package imap

import (
	"context"
	"slices"
	"testing"
	"time"
)

// TestSilentFolders names the folders whose new mail never notifies: the
// special-use Sent, Drafts, Trash and Junk (by attribute or by name), and
// those that only show mail kept elsewhere; ordinary folders are left out.
func TestSilentFolders(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, s := connectFakeSession(t, ctx, withFolders([]fakeFolder{
		{Name: "INBOX", Delimiter: "/", UIDValidity: 1},
		{Name: "Sent Items", Delimiter: "/", Attributes: []string{`\Sent`}, UIDValidity: 2},
		{Name: "Drafts", Delimiter: "/", UIDValidity: 3},
		{Name: "Bin", Delimiter: "/", Attributes: []string{`\Trash`}, UIDValidity: 4},
		{Name: "Junk", Delimiter: "/", Attributes: []string{`\Junk`}, UIDValidity: 5},
		{Name: "[Gmail]/All Mail", Delimiter: "/", Attributes: []string{`\All`}, UIDValidity: 6},
		{Name: "[Gmail]/Starred", Delimiter: "/", Attributes: []string{`\Flagged`}, UIDValidity: 7},
		{Name: "[Gmail]/Important", Delimiter: "/", Attributes: []string{`\IMPORTANT`}, UIDValidity: 8},
		{Name: "Work", Delimiter: "/", Attributes: []string{`\HasNoChildren`}, UIDValidity: 9},
		{Name: "Archive", Delimiter: "/", Attributes: []string{`\Archive`}, UIDValidity: 10},
	}))

	got, err := s.SilentFolders(ctx)
	if err != nil {
		t.Fatalf("SilentFolders() error = %v", err)
	}
	slices.Sort(got)
	want := []string{"Bin", "Drafts", "Junk", "Sent Items", "[Gmail]/All Mail", "[Gmail]/Important", "[Gmail]/Starred"}
	if !slices.Equal(got, want) {
		t.Fatalf("SilentFolders() = %v, want %v", got, want)
	}
}

func TestIsCollectionFolder(t *testing.T) {
	t.Parallel()
	tests := []struct {
		attrs []string
		want  bool
	}{
		{[]string{`\All`}, true},
		{[]string{`\Flagged`}, true},
		{[]string{`\Important`}, true},
		{[]string{`\HasNoChildren`, `\all`}, true},
		{[]string{`\FLAGGED`}, true},
		{[]string{`\iMpOrTaNt`}, true},
		{nil, false},
		{[]string{`\HasNoChildren`}, false},
		{[]string{`\Sent`, `\Junk`, `\Trash`, `\Drafts`, `\Archive`}, false},
		{[]string{`All`}, false},
	}
	for _, tt := range tests {
		if got := isCollectionFolder(tt.attrs); got != tt.want {
			t.Errorf("isCollectionFolder(%v) = %v, want %v", tt.attrs, got, tt.want)
		}
	}
}
