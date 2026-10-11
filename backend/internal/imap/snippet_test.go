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
		// headers is the top-level Content-Type/Content-Transfer-Encoding
		// header-fields blob (messages.go's second BodySection item) --
		// only consulted when raw has no embedded multipart structure of
		// its own (research.md §21's single-part-message fallback).
		// Irrelevant (left "") for every multipart-shaped raw below.
		headers string
		want    string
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
		// Single-part message cases (research.md §21): raw itself has no
		// embedded multipart boundary/header at all -- BODY[TEXT] excludes
		// headers by definition, so the real Content-Type/encoding can only
		// come from the separately-fetched top-level headers blob.
		{
			name:    "single-part quoted-printable HTML: undecoded without top-level headers would show raw markup",
			raw:     "<!DOCTYPE html><html><body><p>Caf=C3=A9 con leche</p></body></html>",
			headers: "Content-Type: text/html; charset=utf-8\r\nContent-Transfer-Encoding: quoted-printable\r\n",
			want:    "Café con leche",
		},
		{
			name:    "single-part quoted-printable plain text",
			raw:     "Caf=C3=A9 con leche",
			headers: "Content-Type: text/plain; charset=utf-8\r\nContent-Transfer-Encoding: quoted-printable\r\n",
			want:    "Café con leche",
		},
		{
			name:    "single-part base64 HTML",
			raw:     base64.StdEncoding.EncodeToString([]byte("<p>Hello from base64 land.</p>")),
			headers: "Content-Type: text/html\r\nContent-Transfer-Encoding: base64\r\n",
			want:    "Hello from base64 land.",
		},
		{
			name:    "single-part message with no Content-Type header at all defaults to plain, shown as-is",
			raw:     "Hi Bob,\r\n\r\nSee you tomorrow.",
			headers: "",
			want:    "Hi Bob, See you tomorrow.",
		},
		{
			// Confirmed live (research.md §22): a real HTML email template's
			// <style> block was long enough that snippetByteBudget's 2048-byte
			// truncation cut off raw before "</style>" ever arrived -- exactly
			// what this reproduces (no closing tag anywhere in raw at all).
			// Without htmlUnclosedScriptOrStylePattern, the unmatched
			// htmlStylePattern would leave every CSS rule below as visible
			// "text" in the preview.
			name: "unclosed <style> block (truncated before its closing tag) yields no visible CSS",
			raw: "<!DOCTYPE html><html><head><style>" +
				"body { height: 100% !important; margin: 0 !important; padding: 0 !important; }" +
				".header { color: #2D8CFF; font-size: 20px; } .footer { font-size: 11px; color: #666",
			headers: "Content-Type: text/html; charset=utf-8\r\n",
			want:    "",
		},
		{
			// Same truncated-<style> shape, but the truncation cutoff happens
			// to land after some real, already-rendered body text too --
			// that text must still survive even though the trailing
			// unclosed <style> is dropped.
			name: "unclosed <style> block after real visible text: the text survives, the raw CSS after it doesn't",
			raw: "<html><body><p>Hi Alice, we detected a new sign-in.</p></body></html>" +
				"<style>body { height: 100% !important; margin: 0 !important; padd",
			headers: "Content-Type: text/html; charset=utf-8\r\n",
			want:    "Hi Alice, we detected a new sign-in.",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := buildSnippet([]byte(tt.raw), []byte(tt.headers))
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

	got := buildSnippet([]byte(raw), nil)
	if got != "" {
		t.Errorf("buildSnippet() = %q, want \"\" (unresolved nested MIME structure)", got)
	}
}
