package imap

import (
	"encoding/base64"
	"strings"
	"testing"
)

// TestBuildSnippet is a table-driven test for buildSnippet's best-effort
// extraction heuristic (snippet.go's own doc comment covers the scope this
// verifies against: plain text, quoted-printable, a leading text/plain or
// text/html alternative — not full BODYSTRUCTURE-aware MIME parsing).
func TestBuildSnippet(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{
			name: "empty input yields no snippet",
			raw:  "",
			want: "",
		},
		{
			name: "plain single-part body is used directly",
			raw:  "Hi Bob,\r\n\r\nCan we move our meeting to 3pm tomorrow?\r\n\r\nThanks,\r\nAlice",
			want: "Hi Bob, Can we move our meeting to 3pm tomorrow? Thanks, Alice",
		},
		{
			name: "plain body starting with a colon-containing line is not mistaken for a MIME header",
			raw:  "Re: your question — yes, that works for me.",
			want: "Re: your question — yes, that works for me.",
		},
		{
			name: "multipart/alternative: first text/plain sub-part is extracted",
			raw: "--boundary123\r\n" +
				"Content-Type: text/plain; charset=utf-8\r\n" +
				"\r\n" +
				"This is the plain text alternative.\r\n" +
				"--boundary123\r\n" +
				"Content-Type: text/html\r\n" +
				"\r\n" +
				"<p>This is the HTML alternative.</p>\r\n" +
				"--boundary123--",
			want: "This is the plain text alternative.",
		},
		{
			name: "multipart with a leading text/html part has its tags stripped",
			raw: "--abc\r\n" +
				"Content-Type: text/html; charset=utf-8\r\n" +
				"\r\n" +
				"<html><body><p>Hello <b>world</b>!</p><script>evil()</script></body></html>\r\n" +
				"--abc--",
			want: "Hello world !",
		},
		{
			name: "quoted-printable transfer encoding is decoded",
			raw: "--b\r\n" +
				"Content-Type: text/plain\r\n" +
				"Content-Transfer-Encoding: quoted-printable\r\n" +
				"\r\n" +
				"Caf=C3=A9 con leche\r\n" +
				"--b--",
			want: "Café con leche",
		},
		{
			name: "base64 transfer encoding is decoded",
			raw: "--b\r\n" +
				"Content-Type: text/plain\r\n" +
				"Content-Transfer-Encoding: base64\r\n" +
				"\r\n" +
				base64.StdEncoding.EncodeToString([]byte("Hello from base64 land.")) +
				"\r\n--b--",
			want: "Hello from base64 land.",
		},
		{
			name: "a header block truncated before its blank line yields no snippet rather than garbage",
			raw:  "--boundary\r\nContent-Type: text/plain\r\nContent-Transfer-Encoding: 7bit",
			want: "",
		},
		{
			name: "whitespace (including embedded newlines) collapses to single spaces",
			raw:  "Line one.\n\n\nLine   two.\r\n\r\nLine three.",
			want: "Line one. Line two. Line three.",
		},
		{
			name: "very long body is truncated at a word boundary with an ellipsis",
			raw:  strings.Repeat("word ", 100),
			want: strings.Repeat("word ", 32) + "word…", // exact boundary asserted structurally below, not by literal count
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := buildSnippet([]byte(tt.raw))
			if tt.name == "very long body is truncated at a word boundary with an ellipsis" {
				if len([]rune(got)) > snippetRuneBudget+1 { // +1 for the trailing ellipsis rune
					t.Errorf("buildSnippet() len = %d runes, want <= %d", len([]rune(got)), snippetRuneBudget+1)
				}
				if !strings.HasSuffix(got, "…") {
					t.Errorf("buildSnippet() = %q, want a truncated snippet ending in an ellipsis", got)
				}
				if strings.Contains(got, "  ") {
					t.Errorf("buildSnippet() = %q, want no double spaces", got)
				}
				return
			}
			if got != tt.want {
				t.Errorf("buildSnippet(%q) = %q, want %q", tt.raw, got, tt.want)
			}
		})
	}
}

func TestBuildSnippet_NestedMultipartLeftoverMIMEYieldsNoSnippetRatherThanGarbage(t *testing.T) {
	// A multipart/mixed whose first part is itself another multipart
	// (multipart/related) -- this file's single-level scan doesn't unwrap a
	// second boundary, so extraction should recognize the leftover
	// "Content-Type:" line still present in what it extracted and give up
	// cleanly rather than show raw MIME structure to the person reading it.
	raw := "--outer\r\n" +
		"Content-Type: multipart/related; boundary=inner\r\n" +
		"\r\n" +
		"--inner\r\n" +
		"Content-Type: text/plain\r\n" +
		"\r\n" +
		"nested body\r\n" +
		"--inner--\r\n" +
		"--outer--"

	got := buildSnippet([]byte(raw))
	if got != "" {
		t.Errorf("buildSnippet() = %q, want \"\" (unresolved nested MIME structure)", got)
	}
}
