package imap

import (
	"bytes"
	"encoding/base64"
	"mime/quotedprintable"
	"strings"
	"testing"

	"github.com/emersion/go-imap/v2"
	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/japanese"
)

const eol = "\r\n"

// encodeIn returns s in enc (nil: UTF-8 as is).
func encodeIn(t *testing.T, enc encoding.Encoding, s string) string {
	t.Helper()
	if enc == nil {
		return s
	}
	out, err := enc.NewEncoder().String(s)
	if err != nil {
		t.Fatalf("encode %q: %v", s, err)
	}
	return out
}

// qpEncode returns s quoted-printable encoded.
func qpEncode(t *testing.T, s string) string {
	t.Helper()
	var buf bytes.Buffer
	w := quotedprintable.NewWriter(&buf)
	if _, err := w.Write([]byte(s)); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

// b64Lines returns s base64 encoded, wrapped at 76 characters.
func b64Lines(s string) string {
	enc := base64.StdEncoding.EncodeToString([]byte(s))
	var b strings.Builder
	for len(enc) > 76 {
		b.WriteString(enc[:76] + eol)
		enc = enc[76:]
	}
	b.WriteString(enc + eol)
	return b.String()
}

// singlePart is a one-part message with the given Content-Type and
// transfer encoding (none when cte is "").
func singlePart(contentType, cte, body string) string {
	h := "From: bob@example.net" + eol + "Subject: s" + eol + "MIME-Version: 1.0" + eol +
		"Content-Type: " + contentType + eol
	if cte != "" {
		h += "Content-Transfer-Encoding: " + cte + eol
	}
	return h + eol + body
}

// screenshotMessage mirrors the seeded "New header screenshot": mixed ›
// (alternative › (text, related › (html, logo, screenshot)), attachment).
func screenshotMessage() string {
	const mixed, alt, related = "M", "A", "R"
	img := b64Lines("\x89PNG fake image bytes")
	return "From: alice@example.org" + eol + "Subject: New header screenshot" + eol + "MIME-Version: 1.0" + eol +
		`Content-Type: multipart/mixed; boundary="` + mixed + `"` + eol + eol +
		"--" + mixed + eol +
		`Content-Type: multipart/alternative; boundary="` + alt + `"` + eol + eol +
		"--" + alt + eol +
		"Content-Type: text/plain; charset=utf-8" + eol + eol +
		"Hi," + eol + eol + "Here is the screenshot of the new header." + eol + eol + "Alice Example" + eol +
		"--" + alt + eol +
		`Content-Type: multipart/related; type="text/html"; boundary="` + related + `"` + eol + eol +
		"--" + related + eol +
		"Content-Type: text/html; charset=utf-8" + eol + eol +
		"<html><body><p>HTML side, not the preview</p><img src=\"cid:logo@example.com\"></body></html>" + eol +
		"--" + related + eol +
		"Content-Type: image/png" + eol + "Content-ID: <logo@example.com>" + eol +
		"Content-Transfer-Encoding: base64" + eol + eol + img +
		"--" + related + "--" + eol +
		"--" + alt + "--" + eol +
		"--" + mixed + eol +
		`Content-Type: text/plain; charset=utf-8; name="notes.txt"` + eol +
		`Content-Disposition: attachment; filename="notes.txt"` + eol +
		"Content-Transfer-Encoding: base64" + eol + eol + b64Lines("Attachment text, not the preview") +
		"--" + mixed + "--" + eol
}

// relatedHTMLOnly is mixed › (related › (html (quoted-printable), image),
// attachment): no plain-text body anywhere.
func relatedHTMLOnly(t *testing.T) string {
	html := "<!DOCTYPE html><html><head><title>Not shown</title><style>p { color: red; }</style></head>" +
		"<body><p>Café menu &amp; prices &#8212; see the photo</p><img src=\"cid:photo@example.com\"></body></html>"
	return "From: alice@example.org" + eol + "Subject: menu" + eol + "MIME-Version: 1.0" + eol +
		`Content-Type: multipart/mixed; boundary="X"` + eol + eol +
		"--X" + eol +
		`Content-Type: multipart/related; boundary="Y"` + eol + eol +
		"--Y" + eol +
		"Content-Type: text/html; charset=utf-8" + eol +
		"Content-Transfer-Encoding: quoted-printable" + eol + eol + qpEncode(t, html) + eol +
		"--Y" + eol +
		"Content-Type: image/jpeg" + eol + "Content-ID: <photo@example.com>" + eol +
		"Content-Transfer-Encoding: base64" + eol + eol + b64Lines("fake jpeg") +
		"--Y--" + eol +
		"--X" + eol +
		`Content-Type: application/pdf; name="menu.pdf"` + eol +
		`Content-Disposition: attachment; filename="menu.pdf"` + eol +
		"Content-Transfer-Encoding: base64" + eol + eol + b64Lines("%PDF fake") +
		"--X--" + eol
}

// cutAtBudget is "ok", padding and then tail, laid out so that
// snippetByteBudget ends inside tail's first character, which is
// firstLen bytes long in the body's encoding.
func cutAtBudget(tail string, firstLen int) string {
	pad := snippetByteBudget - len("ok") - (firstLen - 1)
	return "ok" + strings.Repeat(" ", pad) + tail
}

// TestFetchPreviews_Parts: previews read the text body (else the
// HTML body) chosen from BODYSTRUCTURE, fetch only that part, and decode
// its transfer encoding and charset.
func TestFetchPreviews_Parts(t *testing.T) {
	t.Parallel()
	type tc struct {
		name string
		body string
		want string
		// wantSection is the part fetched for the preview, "" for none.
		wantSection string
	}
	charsetCase := func(label, cs, cte string, enc encoding.Encoding, line string) tc {
		text := encodeIn(t, enc, "Charset check: "+label+eol+eol+line+eol)
		if cte == "quoted-printable" {
			text = qpEncode(t, text)
		}
		return tc{
			name:        "charset " + label,
			body:        singlePart("text/plain; charset="+cs, cte, text),
			want:        "Charset check: " + label + " " + line,
			wantSection: "BODY.PEEK[1]",
		}
	}
	tests := []tc{
		charsetCase("UTF-8 8bit", "utf-8", "8bit", nil, "Crème brûlée — naïve café, Zürich, Łódź, 日本語, Ελληνικά"),
		charsetCase("UTF-8 quoted-printable", "utf-8", "quoted-printable", nil, "Smörgåsbord – déjà vu — façade, Ærøskøbing, Привет"),
		charsetCase("ISO-8859-1", "iso-8859-1", "8bit", charmap.ISO8859_1, "Señor Müller - à la française, Ærø, garçon, ¿qué?"),
		charsetCase("windows-1252", "windows-1252", "quoted-printable", charmap.Windows1252, "“Quoted” – priced at €42 — it’s café time…"),
		charsetCase("Shift_JIS", "shift_jis", "8bit", japanese.ShiftJIS, "日本語のテスト ― こんにちは、カタカナ"),
		charsetCase("KOI8-R", "koi8-r", "8bit", charmap.KOI8R, "Привет, мир - съешь же ещё этих булок"),
		{
			name:        "nested mixed › alternative › text",
			body:        screenshotMessage(),
			want:        "Hi, Here is the screenshot of the new header. Alice Example",
			wantSection: "BODY.PEEK[1.1]",
		},
		{
			name:        "HTML only, inside related",
			body:        relatedHTMLOnly(t),
			want:        "Café menu & prices — see the photo",
			wantSection: "BODY.PEEK[1.1]",
		},
		{
			name: "base64 text part",
			body: "From: bob@example.net" + eol + "MIME-Version: 1.0" + eol +
				`Content-Type: multipart/mixed; boundary="B"` + eol + eol +
				"--B" + eol + "Content-Type: text/plain; charset=utf-8" + eol +
				"Content-Transfer-Encoding: base64" + eol + eol + b64Lines("Grüße aus Köln — bis bald") +
				"--B--" + eol,
			want:        "Grüße aus Köln — bis bald",
			wantSection: "BODY.PEEK[1]",
		},
		{
			name:        "quoted-printable single-part HTML",
			body:        singlePart("text/html; charset=utf-8", "quoted-printable", qpEncode(t, "<p>Café con leche</p>")),
			want:        "Café con leche",
			wantSection: "BODY.PEEK[1]",
		},
		{
			name:        "plain single part without MIME headers",
			body:        "From: bob@example.net" + eol + "Subject: s" + eol + eol + "Hi Alice," + eol + eol + "See you tomorrow.",
			want:        "Hi Alice, See you tomorrow.",
			wantSection: "BODY.PEEK[1]",
		},
		{
			name:        "UTF-8 character cut at the budget edge",
			body:        singlePart("text/plain; charset=utf-8", "8bit", cutAtBudget("日本", 3)),
			want:        "ok",
			wantSection: "BODY.PEEK[1]",
		},
		{
			// Without the trim, the cut bytes make the text invalid UTF-8
			// and the missing-charset rule would read it as windows-1252.
			name:        "UTF-8 character cut at the budget edge, no charset",
			body:        singlePart("text/plain", "8bit", cutAtBudget("日本", 3)),
			want:        "ok",
			wantSection: "BODY.PEEK[1]",
		},
		{
			name:        "Shift_JIS character cut at the budget edge",
			body:        singlePart("text/plain; charset=shift_jis", "8bit", encodeIn(t, japanese.ShiftJIS, cutAtBudget("日本", 2))),
			want:        "ok",
			wantSection: "BODY.PEEK[1]",
		},
		{
			name:        "base64 cut mid-group at the budget edge",
			body:        singlePart("text/plain; charset=utf-8", "base64", b64Lines(strings.Repeat("é", 1200))),
			want:        truncateSnippet(strings.Repeat("é", 1200)),
			wantSection: "BODY.PEEK[1]",
		},
		{
			name:        "quoted-printable escape cut at the budget edge",
			body:        singlePart("text/plain; charset=utf-8", "quoted-printable", "ok"+strings.Repeat(" ", snippetByteBudget-4)+"=C3=A9"),
			want:        "ok",
			wantSection: "BODY.PEEK[1]",
		},
		{
			name: "attachment only: no preview, nothing fetched",
			body: "From: bob@example.net" + eol + "MIME-Version: 1.0" + eol +
				`Content-Type: multipart/mixed; boundary="B"` + eol + eol +
				"--B" + eol + `Content-Type: application/pdf; name="a.pdf"` + eol +
				`Content-Disposition: attachment; filename="a.pdf"` + eol +
				"Content-Transfer-Encoding: base64" + eol + eol + b64Lines("%PDF") +
				"--B--" + eol,
			want: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := newFakeIMAPServer(t, withFolders([]fakeFolder{inboxWithMessages(
				fakeMessage{UID: 7, Subject: "s", Body: tt.body},
			)}))
			defer srv.Close()
			s, ctx := connectFake(t, srv)

			got, err := s.FetchPreviews(ctx, "INBOX", []uint32{7})
			if err != nil {
				t.Fatalf("FetchPreviews() error = %v", err)
			}
			if got[7] != tt.want {
				t.Errorf("preview = %q, want %q", got[7], tt.want)
			}
			if strings.ContainsRune(got[7], '�') {
				t.Errorf("preview %q contains U+FFFD", got[7])
			}

			var sections []string
			for _, line := range srv.Lines() {
				upper := strings.ToUpper(line)
				if !strings.Contains(upper, "FETCH") {
					continue
				}
				if strings.Contains(upper, "BODY[") {
					t.Errorf("FETCH without PEEK: %s", line)
				}
				if strings.Contains(upper, "[TEXT]") || strings.Contains(upper, "BODY.PEEK[]") {
					t.Errorf("preview fetched more than the body part: %s", line)
				}
				if i := strings.Index(upper, "BODY.PEEK["); i >= 0 {
					sections = append(sections, upper[i:i+strings.Index(upper[i:], "]")+1])
				}
			}
			switch {
			case tt.wantSection == "" && len(sections) != 0:
				t.Errorf("fetched %v, want no body section", sections)
			case tt.wantSection != "" && (len(sections) != 1 || sections[0] != tt.wantSection):
				t.Errorf("fetched %v, want exactly %s", sections, tt.wantSection)
			}

			for _, m := range srv.MessagesIn("INBOX") {
				for _, f := range m.Flags {
					if f == `\Seen` {
						t.Errorf("message marked \\Seen by a preview fetch")
					}
				}
			}
		})
	}
}

// TestListMessages_PreviewsFromParts: inline previews (not deferred) and
// search results go through the same part fetch.
func TestListMessages_PreviewsFromParts(t *testing.T) {
	t.Parallel()
	srv := newFakeIMAPServer(t, withFolders([]fakeFolder{inboxWithMessages(
		fakeMessage{UID: 1, Subject: "screenshot", Body: screenshotMessage()},
		fakeMessage{UID: 2, Subject: "koi8", Body: singlePart("text/plain; charset=koi8-r", "8bit", encodeIn(t, charmap.KOI8R, "Привет, мир"))},
	)}))
	defer srv.Close()
	s, ctx := connectFake(t, srv)

	list, _, err := s.ListMessages(ctx, "INBOX", FetchWindow{Limit: 10})
	if err != nil {
		t.Fatalf("ListMessages() error = %v", err)
	}
	want := map[uint32]string{1: "Hi, Here is the screenshot of the new header. Alice Example", 2: "Привет, мир"}
	for _, m := range list {
		if m.Snippet != want[m.UID] {
			t.Errorf("uid %d: Snippet %q, want %q", m.UID, m.Snippet, want[m.UID])
		}
	}
}

// TestDecodeCharset covers decodeCharset's fallbacks.
func TestDecodeCharset(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		label     string
		data      []byte
		truncated bool
		want      string
	}{
		{name: "missing, valid UTF-8", data: []byte("caf\xc3\xa9"), want: "café"},
		{name: "missing, not UTF-8: windows-1252", data: []byte("caf\xe9 \x93q\x94"), want: "café “q”"},
		{name: "us-ascii carrying 8-bit text", label: "us-ascii", data: []byte("caf\xe9"), want: "café"},
		{name: "iso-8859-1 reads as windows-1252", label: "ISO-8859-1", data: []byte("\x93hi\x94 \x80"), want: "“hi” €"},
		{name: "unknown label reads as UTF-8", label: "x-unknown-charset", data: []byte("caf\xc3\xa9"), want: "café"},
		{name: "IANA-only label", label: "latin1", data: []byte("caf\xe9"), want: "café"},
		{name: "cut UTF-8 character dropped", label: "utf-8", data: []byte("ok \xe6\x97"), truncated: true, want: "ok "},
		{name: "complete data keeps a bad tail visible", label: "utf-8", data: []byte("ok \xe6\x97"), want: "ok �"},
		{name: "cut Shift_JIS character dropped", label: "shift_jis", data: []byte("ok \x93"), truncated: true, want: "ok "},
		{name: "cut KOI8-R is single-byte", label: "koi8-r", data: []byte("\xf0\xd2"), truncated: true, want: "Пр"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := decodeCharset(tt.label, tt.data, tt.truncated); got != tt.want {
				t.Errorf("decodeCharset(%q, %q, %v) = %q, want %q", tt.label, tt.data, tt.truncated, got, tt.want)
			}
		})
	}
}

// TestDecodeTransfer covers cut and malformed transfer encodings.
func TestDecodeTransfer(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		encoding  string
		raw       string
		truncated bool
		want      string
	}{
		{name: "base64 with line breaks", encoding: "base64", raw: "aGVs\r\nbG8=\r\n", want: "hello"},
		{name: "base64 cut mid-group", encoding: "base64", raw: "aGVsbG8gd29y", truncated: true, want: "hello wor"},
		{name: "base64 cut one char into a group", encoding: "base64", raw: "aGVsbG8gd", truncated: true, want: "hello "},
		{name: "base64 corrupt byte keeps the prefix", encoding: "base64", raw: "aGVsbG8g*29y", want: "hello "},
		{name: "quoted-printable", encoding: "quoted-printable", raw: "caf=C3=A9 =\r\nok", want: "café ok"},
		{name: "quoted-printable cut after =", encoding: "quoted-printable", raw: "ok =", truncated: true, want: "ok"},
		{name: "quoted-printable cut after =X", encoding: "quoted-printable", raw: "ok =C", truncated: true, want: "ok"},
		{name: "7bit as is", encoding: "7bit", raw: "plain =C3", want: "plain =C3"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := string(decodeTransfer([]byte(tt.raw), tt.encoding, tt.truncated)); got != tt.want {
				t.Errorf("decodeTransfer(%q, %q) = %q, want %q", tt.raw, tt.encoding, got, tt.want)
			}
		})
	}
}

// TestBuildSnippet covers the text shaping of a decoded part.
func TestBuildSnippet(t *testing.T) {
	t.Parallel()
	plain := &imap.BodyStructureSinglePart{Type: "text", Subtype: "plain", Params: map[string]string{"charset": "utf-8"}, Encoding: "7bit"}
	html := &imap.BodyStructureSinglePart{Type: "text", Subtype: "html", Params: map[string]string{"charset": "utf-8"}, Encoding: "7bit"}
	tests := []struct {
		name string
		raw  string
		src  snippetSource
		want string
	}{
		{name: "empty", raw: "", src: snippetSource{path: "1", part: plain}, want: ""},
		{name: "whitespace collapses", raw: "Line one.\n\n\nLine   two.\r\n", src: snippetSource{path: "1", part: plain}, want: "Line one. Line two."},
		{name: "HTML stripped, scripts dropped", raw: "<p>Hello <b>world</b>!</p><script>evil()</script>", src: snippetSource{path: "1", part: html, html: true}, want: "Hello world !"},
		{name: "HTML text of a plain part is kept", raw: "use <b> for bold", src: snippetSource{path: "1", part: plain}, want: "use <b> for bold"},
		{
			name: "unclosed <style> cut by the budget leaves no CSS",
			raw:  "<html><body><p>Hi Alice, a new sign-in.</p></body></html><style>body { height: 100% !important; padd",
			src:  snippetSource{path: "1", part: html, html: true},
			want: "Hi Alice, a new sign-in.",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := buildSnippet([]byte(tt.raw), tt.src); got != tt.want {
				t.Errorf("buildSnippet(%q) = %q, want %q", tt.raw, got, tt.want)
			}
		})
	}

	long := buildSnippet([]byte(strings.Repeat("word ", 100)), snippetSource{path: "1", part: plain})
	if len([]rune(long)) > snippetRuneBudget+1 || !strings.HasSuffix(long, "…") || strings.Contains(long, "  ") {
		t.Errorf("long snippet = %q, want at most %d runes ending in an ellipsis", long, snippetRuneBudget+1)
	}
}

// TestSnippet_QuotedHistory: a preview stops where the quoted history starts.
func TestSnippet_QuotedHistory(t *testing.T) {
	t.Parallel()
	plain := func(text string) string {
		return cutAttribution(collapseWhitespace(cutPlainQuote(text)))
	}
	html := func(text string) string {
		return cutAttribution(collapseWhitespace(stripHTML(cutHTMLQuote(text))))
	}
	tests := []struct {
		name, got, want string
	}{
		{"plain reply", plain("Ten is fine.\n\nOn Oct 27, 2026, 10:36, Alice <a@example.org> wrote:\n> The 14th works."), "Ten is fine."},
		{"html reply", html(`<p>Looks good.</p><p>On Oct 26, Alice wrote:</p><blockquote type=cite><p>Hi</p></blockquote>`), "Looks good."},
		{"german attribution", plain("Passt.\n\nAm 26.10.2026 um 16:35 schrieb test@example.com:\n> Here."), "Passt."},
		{"gmail quote", html(`<div>Sure.</div><div class="gmail_quote"><div>On Mon, Bob wrote:</div><blockquote>x</blockquote></div>`), "Sure."},
		{"outlook", html(`<p>Done.</p><div id="divRplyFwdMsg"><b>From:</b> Bob</div><p>old text</p>`), "Done."},
		{"only a quote", plain("> only a quote"), "> only a quote"},
		{"colon in own words", plain("Meet on Monday: room 2."), "Meet on Monday: room 2."},
		{"no quote", plain("Plain message, no quote."), "Plain message, no quote."},
	}
	for _, tc := range tests {
		if tc.got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, tc.got, tc.want)
		}
	}
}

// TestTruncateSnippetLongWord: a long link early in the text is cut, not dropped,
// so the preview isn't just the word before it.
func TestTruncateSnippetLongWord(t *testing.T) {
	t.Parallel()
	link := "https://example.com/" + strings.Repeat("path/", 40)
	got := truncateSnippet("See " + link + " for the details.")
	if !strings.HasPrefix(got, "See https://example.com/path/") || !strings.HasSuffix(got, "…") {
		t.Fatalf("truncateSnippet() = %q, want the link cut at the budget", got)
	}
	if n := len([]rune(got)); n != snippetRuneBudget+1 {
		t.Fatalf("length = %d, want %d", n, snippetRuneBudget+1)
	}

	// A short last word still ends on a whole word.
	words := strings.Repeat("word ", 40)
	if got := truncateSnippet(words); !strings.HasSuffix(got, "word…") {
		t.Fatalf("truncateSnippet(words) = %q, want it to end on a whole word", got)
	}
}
