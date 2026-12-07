package main

import (
	"bytes"
	"errors"
	"image/png"
	"io"
	"mime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-message"
	"github.com/emersion/go-message/charset"
)

func init() {
	// go-message decodes non-UTF-8 charsets only with this hook installed.
	message.CharsetReader = charset.Reader
}

// leaf is one non-multipart part of a parsed message.
type leaf struct {
	path        string // e.g. "1.2.1"
	contentType string
	charset     string
	disposition string
	filename    string
	contentID   string
	body        []byte // decoded transfer encoding and charset
}

// walk parses raw with go-message and returns its leaf parts in order.
func walk(t *testing.T, raw []byte) []leaf {
	t.Helper()
	e, err := message.Read(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	var out []leaf
	var visit func(e *message.Entity, path string)
	visit = func(e *message.Entity, path string) {
		if mr := e.MultipartReader(); mr != nil {
			for i := 1; ; i++ {
				p, err := mr.NextPart()
				if errors.Is(err, io.EOF) {
					return
				}
				if err != nil {
					t.Fatalf("part %s.%d: %v", path, i, err)
				}
				child := path + "." + itoa(i)
				if path == "" {
					child = itoa(i)
				}
				visit(p, child)
			}
		}
		ct, params, err := e.Header.ContentType()
		if err != nil {
			t.Fatalf("part %s content type: %v", path, err)
		}
		var disp, name string
		if v := e.Header.Get("Content-Disposition"); v != "" {
			d, dp, err := mime.ParseMediaType(v)
			if err != nil {
				t.Fatalf("part %s disposition: %v", path, err)
			}
			disp, name = d, dp["filename"]
		}
		body, err := io.ReadAll(e.Body)
		if err != nil {
			t.Fatalf("part %s body: %v", path, err)
		}
		if path == "" {
			path = "1"
		}
		out = append(out, leaf{
			path: path, contentType: ct, charset: strings.ToLower(params["charset"]),
			disposition: disp, filename: name, contentID: e.Header.Get("Content-ID"), body: body,
		})
	}
	visit(e, "")
	return out
}

func itoa(i int) string { return strconv.Itoa(i) }

func types(parts []leaf) string {
	s := make([]string, len(parts))
	for i, p := range parts {
		s[i] = p.path + " " + p.contentType
	}
	return strings.Join(s, ", ")
}

func TestMessages017Parse(t *testing.T) {
	now := time.Date(2026, 10, 16, 12, 0, 0, 0, time.UTC)

	t.Run("weekly digest", func(t *testing.T) {
		parts := walk(t, msgWeeklyDigest(now))
		if got, want := types(parts), "1 text/plain, 2 text/html"; got != want {
			t.Fatalf("parts = %q, want %q", got, want)
		}
		html := string(parts[1].body)
		for _, s := range []string{
			`<link rel="stylesheet" href="https://example.com/`,
			"@import url(https://example.com/",
			"@font-face",
			"url(https://example.com/fonts/",
			"background-image:url('https://example.com/",
			`<img src="https://example.com/img/logo.png"`,
			`width="1" height="1"`,
		} {
			if !strings.Contains(html, s) {
				t.Errorf("html lacks %q", s)
			}
		}
	})

	t.Run("embedded images", func(t *testing.T) {
		parts := walk(t, msgEmbeddedImages(now))
		want := "1.1 text/plain, 1.2.1 text/html, 1.2.2 image/png, 1.2.3 image/png, 2 text/plain"
		if got := types(parts); got != want {
			t.Fatalf("parts = %q, want %q", got, want)
		}
		html := string(parts[1].body)
		for _, p := range parts[2:4] {
			if _, err := png.Decode(bytes.NewReader(p.body)); err != nil {
				t.Errorf("part %s is not a valid PNG: %v", p.path, err)
			}
			cid := strings.Trim(p.contentID, "<>")
			if !strings.Contains(html, "cid:"+cid) {
				t.Errorf("html does not reference cid:%s", cid)
			}
		}
		attachments := 0
		for _, p := range parts {
			if p.disposition == "attachment" {
				attachments++
			}
		}
		if attachments != 1 || parts[4].filename != "meeting-notes.txt" {
			t.Errorf("want exactly one attachment meeting-notes.txt, got %d (%q)", attachments, parts[4].filename)
		}
	})

	t.Run("charsets", func(t *testing.T) {
		for i, cs := range charsetSamples {
			raw := msgCharset(now, i, cs)
			parts := walk(t, raw)
			if len(parts) != 1 || parts[0].contentType != "text/plain" || parts[0].charset != cs.charset {
				t.Errorf("%s: parts %q charset %q", cs.label, types(parts), parts[0].charset)
				continue
			}
			if !strings.Contains(string(parts[0].body), cs.expected) {
				t.Errorf("%s: body %q lacks %q", cs.label, parts[0].body, cs.expected)
			}
			// Non-UTF-8 bodies must really be in their charset, not UTF-8.
			if cs.encoder != nil && bytes.Contains(raw, []byte(cs.expected)) {
				t.Errorf("%s: body is stored as UTF-8", cs.label)
			}
		}
	})

	t.Run("hostile", func(t *testing.T) {
		parts := walk(t, msgHostile(now))
		if got, want := types(parts), "1 text/html, 2 text/html, 3 image/svg+xml"; got != want {
			t.Fatalf("parts = %q, want %q", got, want)
		}
		html := string(parts[0].body)
		for _, s := range []string{
			"<script>", "onload=", "onerror=", "<form action=", `http-equiv="refresh"`,
			"<base href=", "<iframe", "<object", "<embed", `href="javascript:`, "<svg", "position: fixed",
		} {
			if !strings.Contains(html, s) {
				t.Errorf("html lacks %q", s)
			}
		}
		for _, p := range parts[1:] {
			if p.disposition != "attachment" || !strings.Contains(string(p.body), "<script>") {
				t.Errorf("part %s: disposition %q, want a scripted attachment", p.path, p.disposition)
			}
		}
	})

	t.Run("large attachment", func(t *testing.T) {
		// A small size proves the structure; the seed's own size is checked below.
		const size = 64 * 1024
		raw := msgLargeAttachment(now, size)
		parts := walk(t, raw)
		if got, want := types(parts), "1 text/plain, 2 application/octet-stream"; got != want {
			t.Fatalf("parts = %q, want %q", got, want)
		}
		if n := len(parts[1].body); n != size {
			t.Errorf("attachment is %d bytes, want %d", n, size)
		}
		if !bytes.Equal(parts[1].body, largeAttachmentBytes(size)) {
			t.Error("attachment bytes are not deterministic")
		}
		if !bytes.Equal(raw, msgLargeAttachment(now, size)) {
			t.Error("two builds of the message differ")
		}
	})

	// The set is checked with a small attachment: encoding the real 20 MB
	// takes seconds under the race detector. messages017 passes
	// largeAttachmentSize to the same builder.
	const size = 64 * 1024
	msgs := messages017Sized(now, size)
	if n := len(msgs); n != 4+len(charsetSamples) {
		t.Errorf("messages017 returns %d messages", n)
	}
	last := walk(t, msgs[len(msgs)-1].raw)
	if len(last) != 2 || len(last[1].body) != size {
		t.Errorf("last message is not the large attachment at the asked size: %s", types(last))
	}
}
