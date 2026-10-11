package imap

import (
	"encoding/base64"
	"io"
	"mime/quotedprintable"
	"regexp"
	"strings"
	"unicode"
)

// snippetByteBudget bounds the raw BODY[TEXT] bytes mapFetchMessageBuffer
// (messages.go) hands to buildSnippet — applied client-side after the fetch
// returns, not as a server-side partial/byte-range request (messages.go's
// FetchOptions doc comment covers why: Greenmail, this project's own dev/
// test IMAP server, sends a non-compliant response for a partial BODY[]
// fetch that go-imap's decoder rejects outright). Large enough to usually
// survive a small MIME preamble/boundary/header block ahead of the actual
// text on a typical multipart/alternative message; small enough to keep
// what actually gets processed into a snippet bounded regardless of how
// large the message the wire fetch itself returned.
const snippetByteBudget = 2048

// snippetRuneBudget is the displayed preview's own length cap, well short of
// snippetByteBudget — the raw fetch is deliberately larger than what's ever
// shown, so there's still real content left after stripping a leading MIME
// header block or HTML tags.
const snippetRuneBudget = 160

// buildSnippet turns a message's raw, budget-truncated BODY[TEXT] bytes plus
// its top-level Content-Type/Content-Transfer-Encoding headers
// (mapFetchMessageBuffer's own BodySection[...].Bytes for each) into a short
// plain-text preview — the "first line or two of the body" any modern mail
// client's message list shows next to the subject.
//
// This is a best-effort heuristic, not a MIME parser: BODY[TEXT] returns the
// *entire* remaining message body as one blob, and for a multipart message
// that blob is the raw boundary/sub-header/sub-body structure concatenated
// together, not just the readable text. Precisely addressing one sub-part
// would require a BODYSTRUCTURE round trip per message (or a batched one)
// to learn its exact part number and encoding first — out of scope here for
// the same reason FetchBodyPart's own partPath addressing is (body.go's doc
// comment): this feature does not warrant a second round trip per message
// just to build a preview string. Instead, this scans the truncated blob
// itself for the first readable sub-part it can find, decodes the
// transfer-encoding it declares, strips HTML if that's what it declares,
// and returns "" when nothing recognizable survived — correct for the
// common cases (plain text, quoted-printable, a leading text/plain or
// text/html alternative), and deliberately silent rather than garbled for
// anything more exotic (nested multipart, non-UTF-8 charsets, base64
// truncated mid-sequence).
//
// rawHeaders exists for the case that scan can never handle on its own: a
// single-part message (no MIME multipart structure at all), whose actual
// Content-Type/Content-Transfer-Encoding live in the message's top-level
// headers — which BODY[TEXT] is defined to exclude entirely (RFC 3501 "the
// text of the message body, without headers"). Confirmed live (2026-08-08,
// research.md §21): a single-part quoted-printable HTML message showed up
// as raw, undecoded markup in the preview, because nothing in the TEXT
// section itself reveals that it needs decoding at all. When the scan below
// finds no embedded multipart structure, rawHeaders' declared Content-Type/
// encoding are used instead of assuming already-decoded plain text.
func buildSnippet(rawText, rawHeaders []byte) string {
	if len(rawText) == 0 {
		return ""
	}

	body, contentType, foundEmbeddedStructure := extractFirstTextPart(string(rawText))
	if !foundEmbeddedStructure {
		topContentType := strings.ToLower(extractHeaderValue(string(rawHeaders), "Content-Type"))
		topEncoding := strings.ToLower(extractHeaderValue(string(rawHeaders), "Content-Transfer-Encoding"))
		body = decodeTransferEncoding(body, topEncoding)
		contentType = topContentType
	}
	if strings.HasPrefix(contentType, "text/html") {
		body = stripHTML(body)
	}
	if looksLikeUnresolvedMIME(body) {
		// Whatever survived still looks like raw MIME structure (a nested
		// part we didn't unwrap, or a truncated header block) rather than
		// prose — showing it would read as garbage, so show nothing instead.
		return ""
	}

	return truncateSnippet(collapseWhitespace(body))
}

// isBoundaryLine reports whether line (already trimmed of a trailing \r)
// looks like a MIME boundary delimiter — "--" followed by a token with no
// internal spaces (matches both a part's opening "--boundary" and a
// multipart's closing "--boundary--"). Ordinary prose essentially never
// produces a line matching this, which is what makes it safe to use both as
// the "is this MIME at all" gate and as the "where does this part's body
// end" scanner below.
func isBoundaryLine(line string) bool {
	return strings.HasPrefix(line, "--") && !strings.Contains(strings.TrimSpace(line), " ")
}

// extractFirstTextPart returns the body text to preview, the Content-Type
// it was declared under, and whether it found an embedded MIME sub-part
// structure at all (a boundary line and/or a "Content-Type:" header inside
// raw itself). foundEmbeddedStructure is false for the common single-part
// message case — raw is then returned as body verbatim, undecoded and with
// contentType "", since nothing about a single part's real encoding is
// visible inside BODY[TEXT] at all; buildSnippet's caller-supplied
// top-level headers cover that case instead.
func extractFirstTextPart(raw string) (body, contentType string, foundEmbeddedStructure bool) {
	lines := strings.Split(raw, "\n")
	i := 0
	for i < len(lines) && strings.TrimSpace(strings.TrimRight(lines[i], "\r")) == "" {
		i++
	}
	if i >= len(lines) {
		return "", "", false
	}

	first := strings.TrimRight(lines[i], "\r")
	looksLikeHeader := strings.HasPrefix(strings.ToLower(first), "content-type:")
	if !isBoundaryLine(first) && !looksLikeHeader {
		// No recognizable MIME structure at the very start of this truncated
		// slice — almost certainly a single-part message body (see doc
		// comment). Ordinary prose essentially never opens with a bare
		// "--boundary" line or a "Content-Type:" header, so this gate is
		// deliberately conservative: a false positive here would eat real
		// body text.
		return raw, "", false
	}
	if isBoundaryLine(first) {
		i++ // Step past the boundary line onto its part's own headers.
	}

	headerStart := i
	for i < len(lines) && strings.TrimRight(lines[i], "\r") != "" {
		i++
	}
	if i >= len(lines) {
		// The header block itself got truncated before a blank line —
		// nothing usable survived the byte budget for this message. Still
		// "found" embedded structure (a boundary/header WAS present) so the
		// caller doesn't misapply the single-part top-level-header fallback
		// to what is, in fact, a multipart message.
		return "", "", true
	}

	header := strings.Join(lines[headerStart:i], "\n")

	// The body runs until the next boundary line (this part's closing
	// delimiter, or the start of the next part) — without this cutoff, the
	// "body" would swallow every remaining part's own raw headers too.
	bodyLines := lines[i+1:]
	bodyEnd := len(bodyLines)
	for j, line := range bodyLines {
		if isBoundaryLine(strings.TrimRight(line, "\r")) {
			bodyEnd = j
			break
		}
	}
	body = strings.Join(bodyLines[:bodyEnd], "\n")
	contentType = strings.ToLower(extractHeaderValue(header, "Content-Type"))
	body = decodeTransferEncoding(body, strings.ToLower(extractHeaderValue(header, "Content-Transfer-Encoding")))
	return body, contentType, true
}

// decodeTransferEncoding decodes body per encoding (a lowercased
// Content-Transfer-Encoding header value) — shared by extractFirstTextPart
// (an embedded multipart sub-part's own declared encoding) and buildSnippet
// (a single-part message's top-level declared encoding), so the two cases
// can never silently diverge in how they decode the same two encodings.
// Unrecognized/empty encoding, or a decode that yields nothing, returns
// body unchanged (already-plain 7bit/8bit is the common case).
func decodeTransferEncoding(body, encoding string) string {
	switch encoding {
	case "quoted-printable":
		if decoded, _ := io.ReadAll(quotedprintable.NewReader(strings.NewReader(body))); len(decoded) > 0 {
			return string(decoded)
		}
	case "base64":
		if decoded := decodeBase64Prefix(body); decoded != "" {
			return decoded
		}
	}
	return body
}

// extractHeaderValue does a simple case-insensitive "Key: value" line scan
// over headerBlock — not RFC 2822 folded-header-aware, sufficient for the
// couple of well-known headers this file looks for within an already
// budget-truncated slice. For Content-Type, only the media type is
// returned (parameters like "; charset=utf-8" are dropped).
func extractHeaderValue(headerBlock, key string) string {
	for _, line := range strings.Split(headerBlock, "\n") {
		line = strings.TrimRight(line, "\r")
		name, value, ok := strings.Cut(line, ":")
		if !ok || !strings.EqualFold(strings.TrimSpace(name), key) {
			continue
		}
		value = strings.TrimSpace(value)
		if strings.EqualFold(key, "Content-Type") {
			if semi := strings.Index(value, ";"); semi != -1 {
				value = strings.TrimSpace(value[:semi])
			}
		}
		return value
	}
	return ""
}

// decodeBase64Prefix decodes s as base64 after stripping whitespace, best
// effort. A byte-budget truncation almost always cuts off mid-group; rather
// than fail the whole decode, this trims back to the last complete 4-byte
// group the truncation left intact.
func decodeBase64Prefix(s string) string {
	var clean strings.Builder
	for _, r := range s {
		if !unicode.IsSpace(r) {
			clean.WriteRune(r)
		}
	}
	trimmed := clean.String()
	trimmed = trimmed[:len(trimmed)-len(trimmed)%4]
	if trimmed == "" {
		return ""
	}
	decoded, err := base64.StdEncoding.DecodeString(trimmed)
	if err != nil {
		return ""
	}
	return string(decoded)
}

var (
	htmlTagPattern    = regexp.MustCompile(`(?s)<[^>]*>`)
	htmlScriptPattern = regexp.MustCompile(`(?is)<script[^>]*>.*?</script>`)
	htmlStylePattern  = regexp.MustCompile(`(?is)<style[^>]*>.*?</style>`)
	// htmlUnclosedScriptOrStylePattern catches a <script>/<style> block whose
	// closing tag never arrived within the byte-budget-truncated raw input
	// (snippetByteBudget) -- confirmed live: a real HTML-email template's
	// <style> block was long enough that truncation cut it off before
	// "</style>", so htmlStylePattern above found no match at all and its
	// raw, un-stripped CSS rules survived as visible "text" once
	// htmlTagPattern below stripped only the opening "<style ...>" tag
	// itself. Applied only after the two patterns above have already
	// removed every *properly closed* block, so any "<script"/"<style"
	// this still matches is, by construction, an unclosed/truncated one --
	// safe to drop from there to the end of the (already-truncated) string.
	htmlUnclosedScriptOrStylePattern = regexp.MustCompile(`(?is)<(script|style)\b[^>]*>.*$`)
	htmlEntities                     = map[string]string{
		"&nbsp;": " ", "&amp;": "&", "&lt;": "<", "&gt;": ">", "&quot;": `"`, "&#39;": "'", "&apos;": "'",
	}
)

// stripHTML reduces an HTML body to its visible text — a lightweight
// tag-strip, not a real parser, matching this file's overall best-effort
// scope. <script>/<style> contents are dropped entirely rather than left as
// visible noise in the preview.
func stripHTML(s string) string {
	s = htmlScriptPattern.ReplaceAllString(s, " ")
	s = htmlStylePattern.ReplaceAllString(s, " ")
	s = htmlUnclosedScriptOrStylePattern.ReplaceAllString(s, " ")
	s = htmlTagPattern.ReplaceAllString(s, " ")
	for entity, replacement := range htmlEntities {
		s = strings.ReplaceAll(s, entity, replacement)
	}
	return s
}

var whitespacePattern = regexp.MustCompile(`\s+`)

func collapseWhitespace(s string) string {
	return strings.TrimSpace(whitespacePattern.ReplaceAllString(s, " "))
}

// looksLikeUnresolvedMIME is a last-resort safety net: if header syntax is
// still visible after extraction/stripping, something wasn't unwrapped
// (typically a nested multipart this file's single-level scan doesn't
// follow) — better to show no preview than a "Content-Type: ..." fragment.
func looksLikeUnresolvedMIME(s string) bool {
	lower := strings.ToLower(s)
	return strings.Contains(lower, "content-type:") || strings.Contains(lower, "content-transfer-encoding:")
}

// truncateSnippet caps s to snippetRuneBudget runes, backing off to the
// last word boundary so the preview doesn't end mid-word.
func truncateSnippet(s string) string {
	runes := []rune(s)
	if len(runes) <= snippetRuneBudget {
		return s
	}
	truncated := runes[:snippetRuneBudget]
	for i := len(truncated) - 1; i > 0; i-- {
		if truncated[i] == ' ' {
			truncated = truncated[:i]
			break
		}
	}
	return strings.TrimSpace(string(truncated)) + "…"
}
