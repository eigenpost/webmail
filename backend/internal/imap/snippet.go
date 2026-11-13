package imap

import (
	"bytes"
	"encoding/base64"
	"errors"
	"html"
	"io"
	"mime/quotedprintable"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/emersion/go-imap/v2"
	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/htmlindex"
	"golang.org/x/text/encoding/ianaindex"
	"golang.org/x/text/transform"
)

// snippetByteBudget bounds the bytes of a message's body part a preview is
// built from: the fetch asks for BODY.PEEK[<path>]<0.N> where the server
// handles partial fetches (partialFetchSafe), and the bytes are cut to the
// budget here for the servers where it doesn't (Greenmail). Large enough
// for a typical HTML body's head and opening markup to leave text after
// stripping; small enough to keep a list page's previews a few KB each.
const snippetByteBudget = 2048

// snippetRuneBudget is the displayed preview's own length cap, well short of
// snippetByteBudget: there is still text left after stripping HTML.
const snippetRuneBudget = 160

// snippetSource is the part a message's preview is read from.
type snippetSource struct {
	// path is the IMAP part number, e.g. "1" or "1.2.1".
	path string
	part *imap.BodyStructureSinglePart
	// html is set when the message has no plain-text body and the preview
	// comes from its HTML body.
	html bool
}

// snippetSourceFor picks the part bs's preview is read from, using the
// same bodies the structure route shows (chooseBodies via classifyParts,
// specs/017 T002): the text body when there is one, else the HTML body.
// ok is false when the message has neither (only attachments, say).
func snippetSourceFor(bs imap.BodyStructure) (src snippetSource, ok bool) {
	parts, text, htmlPath := classifyParts(bs)
	path, isHTML := text, false
	if path == "" {
		path, isHTML = htmlPath, true
	}
	if path == "" {
		return snippetSource{}, false
	}
	for _, p := range parts {
		if p.path == path {
			return snippetSource{path: path, part: p.part, html: isHTML}, true
		}
	}
	return snippetSource{}, false
}

// sectionPart is path ("1.2") as a body section's part numbers.
func (src snippetSource) sectionPart() ([]int, error) {
	fields := strings.Split(src.path, ".")
	out := make([]int, 0, len(fields))
	for _, f := range fields {
		n, err := strconv.Atoi(f)
		if err != nil || n < 1 {
			return nil, errors.New("imap: snippet: bad part path " + strconv.Quote(src.path))
		}
		out = append(out, n)
	}
	return out, nil
}

// buildSnippet turns the raw (still transfer-encoded) bytes of src's part,
// as fetched, into the short plain-text preview a message list shows: the
// transfer encoding and charset decoded, HTML reduced to its text,
// whitespace collapsed, capped at snippetRuneBudget runes.
//
// raw may be cut anywhere (snippetByteBudget): an incomplete base64 group,
// quoted-printable escape or multi-byte character at the end is dropped
// rather than shown as garbage or "�".
func buildSnippet(raw []byte, src snippetSource) string {
	if len(raw) == 0 || src.part == nil {
		return ""
	}
	truncated := len(raw) >= snippetByteBudget || uint32(len(raw)) < src.part.Size
	if len(raw) > snippetByteBudget {
		raw = raw[:snippetByteBudget]
	}

	data := decodeTransfer(raw, strings.ToLower(strings.TrimSpace(src.part.Encoding)), truncated)
	text := decodeCharset(paramValue(src.part.Params, "charset"), data, truncated)
	if src.html {
		text = stripHTML(cutHTMLQuote(text))
	} else {
		text = cutPlainQuote(text)
	}
	return truncateSnippet(cutAttribution(collapseWhitespace(text)))
}

// The quoted history a reply carries starts at these (specs/022
// contracts/conversations.md "Snippets"): a preview shows the message's own
// words, not the conversation before it. The frontend's
// lib/quoted-history.ts uses the same rules for cards.
var (
	htmlQuoteStart = regexp.MustCompile(`(?i)<blockquote[\s>]|<div[^>]*\bclass\s*=\s*["']?[^"'>]*\bgmail_quote\b|<div[^>]*\bid\s*=\s*["']?divRplyFwdMsg\b`)
	// attributionTail is an "On … wrote:" line ending the text: the verb
	// last ("wrote:") or before the name ("Am … schrieb Bob:").
	attributionTail = regexp.MustCompile(`(?i)(?:^|\s)(?:on|am|le|el|il|op|den|på|w dniu)\s.{0,200}?(?:wrote|a écrit|escribió|ha scritto|napisał(?:\(a\))?|написал(?:\(а\))?|schrieb|schreef|skrev|kirjoitti).{0,200}?:\s*$`)
)

// cutHTMLQuote drops everything from the first quote container on, unless
// nothing of the message's own would be left.
func cutHTMLQuote(s string) string {
	loc := htmlQuoteStart.FindStringIndex(s)
	if loc == nil || strings.TrimSpace(stripHTML(s[:loc[0]])) == "" {
		return s
	}
	return s[:loc[0]]
}

// cutPlainQuote drops everything from the first quoted ("> ") line on,
// unless nothing of the message's own would be left.
func cutPlainQuote(s string) string {
	lines := strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	for i, line := range lines {
		if strings.HasPrefix(strings.TrimSpace(line), ">") {
			own := strings.Join(lines[:i], "\n")
			if strings.TrimSpace(own) == "" {
				return s
			}
			return own
		}
	}
	return s
}

// cutAttribution drops a trailing "On … wrote:" line left above the cut quote.
func cutAttribution(s string) string {
	loc := attributionTail.FindStringIndex(s)
	if loc == nil || strings.TrimSpace(s[:loc[0]]) == "" {
		return s
	}
	return strings.TrimSpace(s[:loc[0]])
}

// decodeTransfer undoes a part's Content-Transfer-Encoding (lower-cased).
// 7bit, 8bit, binary and unknown encodings are returned as they are.
func decodeTransfer(raw []byte, encoding string, truncated bool) []byte {
	switch encoding {
	case "base64":
		return decodeBase64Prefix(raw)
	case "quoted-printable":
		return decodeQuotedPrintablePrefix(raw, truncated)
	}
	return raw
}

// decodeBase64Prefix decodes as much of raw as forms complete base64:
// whitespace is skipped, a cut-off final group is dropped, and decoding
// stops at the first corrupt byte, keeping what came before it.
func decodeBase64Prefix(raw []byte) []byte {
	clean := make([]byte, 0, len(raw))
	for _, c := range raw {
		switch c {
		case ' ', '\t', '\r', '\n':
		default:
			clean = append(clean, c)
		}
	}
	clean = clean[:len(clean)-len(clean)%4]
	out := make([]byte, base64.StdEncoding.DecodedLen(len(clean)))
	n, err := base64.StdEncoding.Decode(out, clean)
	if err != nil {
		// A corrupt byte (CorruptInputError) ends the text there: out[:n]
		// is what decoded before it.
		return out[:n]
	}
	return out[:n]
}

// decodeQuotedPrintablePrefix decodes quoted-printable raw. When raw was
// cut short, a trailing "=" or "=X" (an escape missing its hex digits) is
// dropped first; the decoder passes such fragments through literally. A
// read error keeps the text decoded before it.
func decodeQuotedPrintablePrefix(raw []byte, truncated bool) []byte {
	if truncated {
		if i := bytes.LastIndexByte(raw, '='); i >= 0 && len(raw)-i <= 2 {
			raw = raw[:i]
		}
	}
	out, err := io.ReadAll(quotedprintable.NewReader(bytes.NewReader(raw)))
	if err != nil {
		// io.ReadAll returns everything read before the error: a malformed
		// sequence ends the preview there.
		return out
	}
	return out
}

// decodeCharset converts data from the part's charset to UTF-8, the way
// the reading pane decodes it (specs/017 research R1): labels are looked
// up as browsers do (WHATWG, so iso-8859-1 reads as windows-1252), then by
// their IANA MIME name; an unknown label reads as UTF-8; a missing one (or
// us-ascii, often declared for 8-bit text) reads as UTF-8 when the bytes
// are valid UTF-8, else as windows-1252. When data was cut short an
// incomplete character at the end is dropped.
func decodeCharset(label string, data []byte, truncated bool) string {
	label = strings.ToLower(strings.TrimSpace(label))
	switch label {
	case "", "us-ascii", "ascii":
		utf := data
		if truncated {
			utf = trimIncompleteUTF8(utf)
		}
		if utf8.Valid(utf) {
			return string(utf)
		}
		return decodeWith(charmap.Windows1252, data, truncated)
	}
	enc := lookupCharset(label)
	if enc == nil {
		return decodeUTF8(data, truncated)
	}
	if name, err := htmlindex.Name(enc); err == nil && name == "utf-8" {
		return decodeUTF8(data, truncated)
	}
	return decodeWith(enc, data, truncated)
}

// lookupCharset is label's encoding: WHATWG first, then IANA MIME names
// (as go-message's charset package also tries); nil when neither knows it.
func lookupCharset(label string) encoding.Encoding {
	if enc, err := htmlindex.Get(label); err == nil && enc != nil {
		return enc
	}
	for _, name := range []string{label, "cs" + label} {
		if enc, err := ianaindex.MIME.Encoding(name); err == nil && enc != nil {
			return enc
		}
	}
	return nil
}

// decodeUTF8 reads data as UTF-8: an incomplete trailing character of cut
// data is dropped, other invalid bytes become U+FFFD.
func decodeUTF8(data []byte, truncated bool) string {
	if truncated {
		data = trimIncompleteUTF8(data)
	}
	return strings.ToValidUTF8(string(data), "�")
}

// trimIncompleteUTF8 drops a multi-byte UTF-8 sequence cut off at the end
// of data (at most the last three bytes).
func trimIncompleteUTF8(data []byte) []byte {
	for back := 1; back <= utf8.UTFMax-1 && back <= len(data); back++ {
		c := data[len(data)-back]
		if c < utf8.RuneSelf {
			return data // ASCII: nothing pending.
		}
		if utf8.RuneStart(c) {
			if !utf8.FullRune(data[len(data)-back:]) {
				return data[:len(data)-back]
			}
			return data
		}
	}
	return data
}

// decodeWith decodes data with enc. For cut data the decoder is not told
// the input ended, so a multi-byte character missing its last bytes is
// left unconsumed and dropped instead of becoming U+FFFD.
func decodeWith(enc encoding.Encoding, data []byte, truncated bool) string {
	dec := enc.NewDecoder()
	dst := make([]byte, len(data)*3+utf8.UTFMax)
	var out []byte
	for {
		nDst, nSrc, err := dec.Transform(dst, data, !truncated)
		out = append(out, dst[:nDst]...)
		data = data[nSrc:]
		switch {
		case err == nil, errors.Is(err, transform.ErrShortSrc):
			// Done, or only an incomplete trailing character is left.
			return strings.ToValidUTF8(string(out), "�")
		case errors.Is(err, transform.ErrShortDst):
			if nDst == 0 && nSrc == 0 {
				dst = make([]byte, len(dst)*2)
			}
		default:
			// x/text decoders replace bad input rather than failing; an
			// error here still leaves the text decoded so far.
			return strings.ToValidUTF8(string(out), "�")
		}
	}
}

var (
	htmlTagPattern     = regexp.MustCompile(`(?s)<[^>]*>`)
	htmlCommentPattern = regexp.MustCompile(`(?s)<!--.*?-->`)
	htmlHeadPattern    = regexp.MustCompile(`(?is)<head\b[^>]*>.*?</head>`)
	htmlScriptPattern  = regexp.MustCompile(`(?is)<script[^>]*>.*?</script>`)
	htmlStylePattern   = regexp.MustCompile(`(?is)<style[^>]*>.*?</style>`)
	// htmlUnclosedScriptOrStylePattern catches a <head>, <script> or
	// <style> block whose closing tag was cut off by snippetByteBudget (a
	// long template <style> did this live): without it the CSS survives as
	// visible "text" once the opening tag alone is stripped. Applied after
	// the closed blocks are gone, so whatever it matches is unclosed: safe
	// to drop to the end of the (already cut) string.
	htmlUnclosedBlockPattern = regexp.MustCompile(`(?is)<(head|script|style)\b[^>]*>.*$`)
)

// stripHTML reduces an HTML body to its visible text: a lightweight
// tag-strip, not a parser. The head, scripts, styles and comments are
// dropped entirely; entities are decoded.
func stripHTML(s string) string {
	s = htmlCommentPattern.ReplaceAllString(s, " ")
	s = htmlHeadPattern.ReplaceAllString(s, " ")
	s = htmlScriptPattern.ReplaceAllString(s, " ")
	s = htmlStylePattern.ReplaceAllString(s, " ")
	s = htmlUnclosedBlockPattern.ReplaceAllString(s, " ")
	s = htmlTagPattern.ReplaceAllString(s, " ")
	return html.UnescapeString(s)
}

var whitespacePattern = regexp.MustCompile(`\s+`)

func collapseWhitespace(s string) string {
	return strings.TrimSpace(whitespacePattern.ReplaceAllString(s, " "))
}

// snippetWordBackoff is how far truncateSnippet backs off to end on a whole
// word. A long word or link past it is cut instead: backing off further would
// leave a preview of one or two words ("See…") where the link was the point.
const snippetWordBackoff = 20

// truncateSnippet caps s to snippetRuneBudget runes, backing off to the
// last word boundary so the preview doesn't end mid-word, unless that word is
// longer than snippetWordBackoff.
func truncateSnippet(s string) string {
	runes := []rune(s)
	if len(runes) <= snippetRuneBudget {
		return s
	}
	truncated := runes[:snippetRuneBudget]
	for i := len(truncated) - 1; i > 0 && i >= snippetRuneBudget-snippetWordBackoff; i-- {
		if truncated[i] == ' ' {
			truncated = truncated[:i]
			break
		}
	}
	return strings.TrimSpace(string(truncated)) + "…"
}
