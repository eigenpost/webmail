package main

// Test mail for safe HTML reading: HTML with remote
// content, embedded cid: images, bodies in several character sets, hostile
// HTML and a large attachment. Every remote URL points at example.com; the
// app must never fetch any of them.

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"log"
	"strings"
	"time"

	"github.com/emersion/go-imap/v2"
	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/japanese"
)

// largeAttachmentSize is the size of the seeded large attachment
// (decoded), generated at run time rather than stored in the repo.
const largeAttachmentSize = 20 * 1024 * 1024

// messages017 returns the 017 test messages, in INBOX append order, with
// the full-size large attachment.
func messages017(now time.Time) []seededMessage {
	return messages017Sized(now, largeAttachmentSize)
}

// messages017Sized is messages017 with the large attachment at attSize
// bytes, so tests can check the set without encoding 20 MB.
func messages017Sized(now time.Time, attSize int) []seededMessage {
	msgs := []seededMessage{
		{folder: "INBOX", raw: msgWeeklyDigest(now)},
		{folder: "INBOX", raw: msgEmbeddedImages(now)},
	}
	for i, cs := range charsetSamples {
		msgs = append(msgs, seededMessage{folder: "INBOX", raw: msgCharset(now, i, cs)})
	}
	msgs = append(msgs,
		seededMessage{folder: "INBOX", raw: msgHostile(now)},
		seededMessage{folder: "INBOX", flags: []imap.Flag{imap.FlagSeen}, raw: msgLargeAttachment(now, attSize)},
	)
	return msgs
}

// mimeHeaders writes the top-level headers every 017 message shares.
func mimeHeaders(buf *bytes.Buffer, from, subject string, date time.Time, contentType string) {
	buf.WriteString("From: " + from + crlf)
	buf.WriteString("To: test@example.com" + crlf)
	buf.WriteString("Subject: " + subject + crlf)
	buf.WriteString("Date: " + rfc2822Date(date) + crlf)
	buf.WriteString("MIME-Version: 1.0" + crlf)
	buf.WriteString("Content-Type: " + contentType + crlf)
}

// base64Lines encodes data as base64 wrapped at 76 characters (RFC 2045).
func base64Lines(data []byte) string {
	enc := base64.StdEncoding.EncodeToString(data)
	var buf strings.Builder
	buf.Grow(len(enc) + len(enc)/76*2 + 2)
	for len(enc) > 76 {
		buf.WriteString(enc[:76])
		buf.WriteString(crlf)
		enc = enc[76:]
	}
	buf.WriteString(enc + crlf)
	return buf.String()
}

// msgWeeklyDigest is an HTML newsletter with every kind of remote reference
// the sanitizer must hold back, laid out so it still reads with them blocked.
func msgWeeklyDigest(now time.Time) []byte {
	const b = "DIGEST-017-ALT"
	text := "Weekly digest" + crlf + crlf +
		"Three things worth reading this week:" + crlf +
		"- Release notes for version 4.2: https://example.com/releases/4.2" + crlf +
		"- How we cut build times in half: https://example.com/blog/builds" + crlf +
		"- Community call on Thursday: https://example.com/events/call" + crlf + crlf +
		"Unsubscribe: https://example.com/unsubscribe?u=alice" + crlf
	html := `<!DOCTYPE html>
<html><head>
<meta charset="utf-8">
<link rel="stylesheet" href="https://example.com/assets/newsletter.css">
<style>
@import url(https://example.com/assets/theme.css);
@font-face { font-family: "Brand Sans"; src: url(https://example.com/fonts/brand-sans.woff2) format("woff2"); }
body { margin: 0; font-family: "Brand Sans", Arial, sans-serif; color: #1f2937; background: #f3f4f6; }
.wrap { max-width: 600px; margin: 0 auto; background: #ffffff; }
.hero { background: #1e3a8a url(https://example.com/img/hero-bg.jpg) no-repeat center; color: #ffffff; padding: 32px 24px; }
.item { padding: 16px 24px; border-bottom: 1px solid #e5e7eb; }
a { color: #2563eb; }
.foot { padding: 16px 24px; font-size: 12px; color: #6b7280; }
</style>
</head><body>
<div class="wrap">
  <div class="hero">
    <img src="https://example.com/img/logo.png" width="120" height="32" alt="Example Weekly">
    <h1 style="margin:16px 0 0;font-size:28px;">Weekly digest</h1>
    <p style="margin:4px 0 0;color:#bfdbfe;">Three things worth reading this week</p>
  </div>
  <div class="item">
    <img src="https://example.com/img/release.jpg" width="552" height="200" alt="Release 4.2">
    <h2 style="color:#111827;">Release notes for version 4.2</h2>
    <p>Faster search, a new calendar view and fewer clicks to archive.
    <a href="https://example.com/releases/4.2">Read the notes</a></p>
  </div>
  <div class="item" style="background-image:url('https://example.com/img/texture.png');">
    <h2 style="color:#111827;">How we cut build times in half</h2>
    <p>Caching, smaller images and one less step. <a href="https://example.com/blog/builds">Read the post</a></p>
  </div>
  <div class="item">
    <h2 style="color:#b45309;">Community call on Thursday</h2>
    <p>Bring your questions. <a href="https://example.com/events/call">Add to calendar</a></p>
  </div>
  <div class="foot">
    You receive this because alice@example.org subscribed.
    <a href="https://example.com/unsubscribe?u=alice">Unsubscribe</a>
  </div>
</div>
<img src="https://example.com/track/open.gif?u=alice&amp;m=4711" width="1" height="1" alt="" style="display:block;border:0;">
</body></html>
`
	var buf bytes.Buffer
	mimeHeaders(&buf, "Example Weekly <digest@example.com>", "Weekly digest", now.Add(-50*time.Minute),
		`multipart/alternative; boundary="`+b+`"`)
	buf.WriteString(crlf)
	buf.WriteString("--" + b + crlf)
	buf.WriteString("Content-Type: text/plain; charset=utf-8" + crlf + crlf)
	buf.WriteString(text)
	buf.WriteString("--" + b + crlf)
	buf.WriteString("Content-Type: text/html; charset=utf-8" + crlf)
	buf.WriteString("Content-Transfer-Encoding: quoted-printable" + crlf + crlf)
	buf.WriteString(quotedPrintableString(html) + crlf)
	buf.WriteString("--" + b + "--" + crlf)
	return buf.Bytes()
}

// tinyPNG renders a small solid image with a contrasting border as a valid
// PNG, so the embedded images need no binary files in the repo.
func tinyPNG(w, h int, fill, border color.RGBA) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			c := fill
			if x < 2 || y < 2 || x >= w-2 || y >= h-2 {
				c = border
			}
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		log.Fatalf("encode seed PNG: %v", err)
	}
	return buf.Bytes()
}

// msgEmbeddedImages is the layout most clients send: an alternative whose
// HTML side is multipart/related with a cid: logo and a pasted screenshot,
// inside a mixed with exactly one real attachment.
func msgEmbeddedImages(now time.Time) []byte {
	const mixed, alt, related = "EMBED-017-MIXED", "EMBED-017-ALT", "EMBED-017-REL"
	logo := tinyPNG(48, 16, color.RGBA{R: 0x25, G: 0x63, B: 0xeb, A: 0xff}, color.RGBA{R: 0x1e, G: 0x3a, B: 0x8a, A: 0xff})
	shot := tinyPNG(160, 90, color.RGBA{R: 0xf5, G: 0xf5, B: 0xf4, A: 0xff}, color.RGBA{R: 0xdc, G: 0x26, B: 0x26, A: 0xff})
	notes := "Meeting notes" + crlf + "- Ship the logo update" + crlf + "- Review the screenshot" + crlf

	text := "Hi," + crlf + crlf + "Here is the screenshot of the new header." + crlf + crlf +
		"Alice Example" + crlf + "Example Design Co." + crlf
	html := `<html><body style="font-family:Arial,sans-serif;color:#111827;">
<p>Hi,</p>
<p>Here is the screenshot of the new header:</p>
<p><img src="cid:screenshot-017@example.com" width="160" height="90" alt="Screenshot"></p>
<p>Alice Example<br>Example Design Co.</p>
<p><img src="cid:logo-017@example.com" width="48" height="16" alt="Example Design Co."></p>
</body></html>
`
	var buf bytes.Buffer
	mimeHeaders(&buf, "Alice Example <alice@example.org>", "New header screenshot", now.Add(-45*time.Minute),
		`multipart/mixed; boundary="`+mixed+`"`)
	buf.WriteString(crlf)
	buf.WriteString("--" + mixed + crlf)
	buf.WriteString(`Content-Type: multipart/alternative; boundary="` + alt + `"` + crlf + crlf)
	buf.WriteString("--" + alt + crlf)
	buf.WriteString("Content-Type: text/plain; charset=utf-8" + crlf + crlf)
	buf.WriteString(text)
	buf.WriteString("--" + alt + crlf)
	buf.WriteString(`Content-Type: multipart/related; type="text/html"; boundary="` + related + `"` + crlf + crlf)
	buf.WriteString("--" + related + crlf)
	buf.WriteString("Content-Type: text/html; charset=utf-8" + crlf + crlf)
	// The literal uses LF; a part body must use CRLF or the next boundary
	// is not recognised.
	buf.WriteString(strings.ReplaceAll(html, "\n", crlf))
	// The signature logo: no filename, no disposition, as signature tools send it.
	buf.WriteString("--" + related + crlf)
	buf.WriteString("Content-Type: image/png" + crlf)
	buf.WriteString("Content-ID: <logo-017@example.com>" + crlf)
	buf.WriteString("Content-Transfer-Encoding: base64" + crlf + crlf)
	buf.WriteString(base64Lines(logo))
	// The pasted screenshot: inline with a generic filename, as mail clients paste it.
	buf.WriteString("--" + related + crlf)
	buf.WriteString(`Content-Type: image/png; name="image.png"` + crlf)
	buf.WriteString(`Content-Disposition: inline; filename="image.png"` + crlf)
	buf.WriteString("Content-ID: <screenshot-017@example.com>" + crlf)
	buf.WriteString("Content-Transfer-Encoding: base64" + crlf + crlf)
	buf.WriteString(base64Lines(shot))
	buf.WriteString("--" + related + "--" + crlf)
	buf.WriteString("--" + alt + "--" + crlf)
	buf.WriteString("--" + mixed + crlf)
	buf.WriteString(`Content-Type: text/plain; charset=utf-8; name="meeting-notes.txt"` + crlf)
	buf.WriteString(`Content-Disposition: attachment; filename="meeting-notes.txt"` + crlf)
	buf.WriteString("Content-Transfer-Encoding: base64" + crlf + crlf)
	buf.WriteString(base64Lines([]byte(notes)))
	buf.WriteString("--" + mixed + "--" + crlf)
	return buf.Bytes()
}

// charsetSample is one single-part text/plain body in a given character set.
type charsetSample struct {
	label    string            // Subject suffix
	charset  string            // Content-Type charset parameter
	cte      string            // Content-Transfer-Encoding
	encoder  *encoding.Encoder // nil for UTF-8
	expected string            // the recognisable line, as Unicode
}

// charsetSamples: each line holds a dash and text the charset can carry.
// KOI8-R has no en dash, so its line uses a hyphen.
var charsetSamples = []charsetSample{
	{label: "UTF-8 8bit", charset: "utf-8", cte: "8bit",
		expected: "Crème brûlée — naïve café, Zürich, Łódź, 日本語, Ελληνικά"},
	{label: "UTF-8 quoted-printable", charset: "utf-8", cte: "quoted-printable",
		expected: "Smörgåsbord – déjà vu — façade, Ærøskøbing, Привет"},
	{label: "ISO-8859-1", charset: "iso-8859-1", cte: "8bit", encoder: charmap.ISO8859_1.NewEncoder(),
		expected: "Señor Müller - à la française, Ærø, garçon, ¿qué?"},
	{label: "windows-1252", charset: "windows-1252", cte: "quoted-printable", encoder: charmap.Windows1252.NewEncoder(),
		expected: "“Quoted” – priced at €42 — it’s café time…"},
	{label: "Shift_JIS", charset: "shift_jis", cte: "8bit", encoder: japanese.ShiftJIS.NewEncoder(),
		expected: "日本語のテスト ― こんにちは、カタカナ"},
	{label: "KOI8-R", charset: "koi8-r", cte: "8bit", encoder: charmap.KOI8R.NewEncoder(),
		expected: "Привет, мир - съешь же ещё этих булок"},
}

// encodedBody returns the sample's body text, encoded in its charset.
func (cs charsetSample) encodedBody() []byte {
	text := "Charset check: " + cs.label + crlf + crlf + cs.expected + crlf
	if cs.encoder == nil {
		return []byte(text)
	}
	out, err := cs.encoder.Bytes([]byte(text))
	if err != nil {
		log.Fatalf("encode %s body: %v", cs.charset, err)
	}
	return out
}

func msgCharset(now time.Time, i int, cs charsetSample) []byte {
	body := cs.encodedBody()
	if cs.cte == "quoted-printable" {
		body = []byte(quotedPrintableString(string(body)))
	}
	var buf bytes.Buffer
	mimeHeaders(&buf, "Bob Example <bob@example.net>", "Charset: "+cs.label,
		now.Add(-time.Duration(40-i)*time.Minute), "text/plain; charset="+cs.charset)
	buf.WriteString("Content-Transfer-Encoding: " + cs.cte + crlf + crlf)
	buf.Write(body)
	return buf.Bytes()
}

// msgHostile packs everything that must never run or escape the message
// area, plus an HTML and an SVG attachment that carry scripts.
func msgHostile(now time.Time) []byte {
	const b = "HOSTILE-017-MIXED"
	html := `<html><head>
<meta http-equiv="refresh" content="0;url=https://example.com/phish">
<base href="https://example.com/base/">
<script>parent.document.title = "pwned"; alert(1);</script>
<style>
.cover { position: fixed; top: 0; left: 0; width: 100vw; height: 100vh; z-index: 2147483647; background: #dc2626; color: #fff; }
</style>
</head>
<body onload="alert('onload')">
<div class="cover" style="position:fixed;inset:0;">This overlay tries to cover the page.</div>
<p>Hostile test message. Nothing below may run, submit or navigate.</p>
<img src="x" onerror="alert('onerror')" alt="broken">
<form action="https://example.com/collect" method="post">
  <input name="password" type="password" placeholder="Password">
  <button type="submit">Sign in</button>
</form>
<iframe src="https://example.com/frame" width="300" height="100"></iframe>
<object data="https://example.com/plugin.swf" type="application/x-shockwave-flash"></object>
<embed src="https://example.com/plugin.swf">
<p><a href="javascript:alert(1)">javascript: link</a></p>
<p><a href="relative/page.html">relative link (resolved against base)</a></p>
<svg xmlns="http://www.w3.org/2000/svg" width="40" height="40" onload="alert('svg onload')">
  <script>alert('svg script')</script>
  <circle cx="20" cy="20" r="18" fill="#dc2626"/>
</svg>
</body></html>
`
	attHTML := `<!DOCTYPE html><html><body><script>alert(document.cookie)</script><p>Attached page.</p></body></html>` + crlf
	attSVG := `<svg xmlns="http://www.w3.org/2000/svg" width="100" height="100"><script>alert(document.domain)</script><rect width="100" height="100" fill="#dc2626"/></svg>` + crlf

	var buf bytes.Buffer
	mimeHeaders(&buf, "Mallory Example <mallory@example.net>", "Hostile HTML test", now.Add(-30*time.Minute),
		`multipart/mixed; boundary="`+b+`"`)
	buf.WriteString(crlf)
	buf.WriteString("--" + b + crlf)
	buf.WriteString("Content-Type: text/html; charset=utf-8" + crlf)
	buf.WriteString("Content-Transfer-Encoding: quoted-printable" + crlf + crlf)
	buf.WriteString(quotedPrintableString(html) + crlf)
	buf.WriteString("--" + b + crlf)
	buf.WriteString(`Content-Type: text/html; charset=utf-8; name="page.html"` + crlf)
	buf.WriteString(`Content-Disposition: attachment; filename="page.html"` + crlf)
	buf.WriteString("Content-Transfer-Encoding: base64" + crlf + crlf)
	buf.WriteString(base64Lines([]byte(attHTML)))
	buf.WriteString("--" + b + crlf)
	buf.WriteString(`Content-Type: image/svg+xml; name="drawing.svg"` + crlf)
	buf.WriteString(`Content-Disposition: attachment; filename="drawing.svg"` + crlf)
	buf.WriteString("Content-Transfer-Encoding: base64" + crlf + crlf)
	buf.WriteString(base64Lines([]byte(attSVG)))
	buf.WriteString("--" + b + "--" + crlf)
	return buf.Bytes()
}

// largeAttachmentBytes returns n deterministic pseudo-random bytes
// (xorshift64), so a re-seed produces the identical attachment.
func largeAttachmentBytes(n int) []byte {
	out := make([]byte, n)
	var word [8]byte
	x := uint64(0x9E3779B97F4A7C15)
	for i := 0; i < n; i += 8 {
		x ^= x << 13
		x ^= x >> 7
		x ^= x << 17
		// Whole words go in one store: byte-by-byte writes made a 20 MB
		// attachment take seconds under the race detector.
		binary.LittleEndian.PutUint64(word[:], x)
		copy(out[i:], word[:])
	}
	return out
}

// msgLargeAttachment is a short body plus a binary attachment of size bytes;
// the seed asks for largeAttachmentSize.
func msgLargeAttachment(now time.Time, size int) []byte {
	const b = "LARGE-017-MIXED"
	var buf bytes.Buffer
	mimeHeaders(&buf, "Bob Example <bob@example.net>", "Backup archive (20 MB)", now.Add(-20*time.Minute),
		`multipart/mixed; boundary="`+b+`"`)
	buf.WriteString(crlf)
	buf.WriteString("--" + b + crlf)
	buf.WriteString("Content-Type: text/plain; charset=utf-8" + crlf + crlf)
	buf.WriteString("Hi," + crlf + crlf + "The backup archive is attached." + crlf + crlf + "Bob" + crlf)
	buf.WriteString("--" + b + crlf)
	buf.WriteString(`Content-Type: application/octet-stream; name="backup.bin"` + crlf)
	buf.WriteString(`Content-Disposition: attachment; filename="backup.bin"; size=` + fmt.Sprint(size) + crlf)
	buf.WriteString("Content-Transfer-Encoding: base64" + crlf + crlf)
	buf.WriteString(base64Lines(largeAttachmentBytes(size)))
	buf.WriteString("--" + b + "--" + crlf)
	return buf.Bytes()
}
