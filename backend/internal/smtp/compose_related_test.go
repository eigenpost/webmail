package smtp

import (
	"bytes"
	"errors"
	"io"
	"mime"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-message"
)

// mimeNode is one entity of a parsed message: its media type, the
// disposition and Content-ID it carries, its decoded body (leaves only)
// and its children (multiparts only).
type mimeNode struct {
	Type        string
	Params      map[string]string
	Disposition string
	Filename    string
	ContentID   string
	Body        []byte
	Children    []mimeNode
}

// shape renders n's tree as "type[child,child]".
func (n mimeNode) shape() string {
	if len(n.Children) == 0 {
		return n.Type
	}
	parts := make([]string, 0, len(n.Children))
	for _, c := range n.Children {
		parts = append(parts, c.shape())
	}
	return n.Type + "[" + strings.Join(parts, ",") + "]"
}

// parseMIME parses raw with go-message into a mimeNode tree.
func parseMIME(t *testing.T, raw []byte) mimeNode {
	t.Helper()
	e, err := message.Read(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("parse message: %v\n%s", err, raw)
	}
	return entityNode(t, e)
}

func entityNode(t *testing.T, e *message.Entity) mimeNode {
	t.Helper()
	mediaType, params, err := e.Header.ContentType()
	if err != nil {
		t.Fatalf("Content-Type: %v", err)
	}
	n := mimeNode{Type: mediaType, Params: params, ContentID: e.Header.Get("Content-Id")}
	if v := e.Header.Get("Content-Disposition"); v != "" {
		disp, dparams, err := mime.ParseMediaType(v)
		if err != nil {
			t.Fatalf("Content-Disposition %q: %v", v, err)
		}
		n.Disposition, n.Filename = disp, dparams["filename"]
	}
	if mr := e.MultipartReader(); mr != nil {
		for {
			p, err := mr.NextPart()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				t.Fatalf("next part of %s: %v", mediaType, err)
			}
			n.Children = append(n.Children, entityNode(t, p))
		}
		return n
	}
	body, err := io.ReadAll(e.Body)
	if err != nil {
		t.Fatalf("read %s body: %v", mediaType, err)
	}
	n.Body = body
	return n
}

// composers are the two ways a message is composed: for delivery and for
// storing (draft or Sent copy). Both must give the same tree.
var composers = []struct {
	name    string
	compose func(t *testing.T, msg OutgoingMessage) []byte
}{
	{"delivered", func(t *testing.T, msg OutgoingMessage) []byte {
		t.Helper()
		r, _, err := composeMIME(msg)
		if err != nil {
			t.Fatalf("composeMIME: %v", err)
		}
		raw, err := io.ReadAll(r)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}},
	{"stored", func(t *testing.T, msg OutgoingMessage) []byte {
		t.Helper()
		raw, err := ComposeStored(msg, "id@example.com", time.Date(2026, 10, 27, 10, 0, 0, 0, time.UTC))
		if err != nil {
			t.Fatalf("ComposeStored: %v", err)
		}
		return raw
	}},
}

var (
	logoBytes = []byte("\x89PNG\r\n\x1a\n fake picture bytes")
	planBytes = []byte("%PDF-1.7 fake plan")
)

func logo(cid string) Attachment {
	return Attachment{Filename: "logo.png", MIMEType: "image/png", Content: bytes.NewReader(logoBytes), ContentID: cid}
}

func plan() Attachment {
	return Attachment{Filename: "plan.pdf", MIMEType: "application/pdf", Content: bytes.NewReader(planBytes)}
}

func inlineMessage(text string, atts ...Attachment) OutgoingMessage {
	return OutgoingMessage{
		From:        "alice@example.com",
		To:          []string{"bob@example.org"},
		Subject:     "Logo",
		TextBody:    text,
		HTMLBody:    `<p><img src="cid:a@b"></p>`,
		Attachments: atts,
	}
}

// checkInline asserts n is the inline picture with Content-ID <a@b>.
func checkInline(t *testing.T, n mimeNode) {
	t.Helper()
	if n.Type != "image/png" || n.Disposition != "inline" || n.Filename != "logo.png" || n.ContentID != "<a@b>" {
		t.Errorf("inline part = %s %s filename=%q Content-ID=%q, want image/png inline logo.png <a@b>", n.Type, n.Disposition, n.Filename, n.ContentID)
	}
	if !bytes.Equal(n.Body, logoBytes) {
		t.Errorf("inline part body = %q, want the picture's bytes", n.Body)
	}
}

// TestCompose_InlinePartVectors covers specs/021 contracts/compose-api.md's
// inline-part test vectors, parsed back with go-message.
func TestCompose_InlinePartVectors(t *testing.T) {
	for _, c := range composers {
		t.Run(c.name, func(t *testing.T) {
			t.Run("contentId with htmlBody is an inline part of multipart/related", func(t *testing.T) {
				root := parseMIME(t, c.compose(t, inlineMessage("Logo", logo("a@b"))))
				if got, want := root.shape(), "multipart/related[multipart/alternative[text/plain,text/html],image/png]"; got != want {
					t.Fatalf("tree = %s, want %s", got, want)
				}
				if root.Params["type"] != "multipart/alternative" {
					t.Errorf("related type = %q, want multipart/alternative", root.Params["type"])
				}
				alt := root.Children[0]
				if string(alt.Children[1].Body) != `<p><img src="cid:a@b"></p>` {
					t.Errorf("html part = %q", alt.Children[1].Body)
				}
				checkInline(t, root.Children[1])
			})

			t.Run("html only: related holds the html part", func(t *testing.T) {
				root := parseMIME(t, c.compose(t, inlineMessage("", logo("a@b"))))
				if got, want := root.shape(), "multipart/related[text/html,image/png]"; got != want {
					t.Fatalf("tree = %s, want %s", got, want)
				}
				if root.Params["type"] != "text/html" {
					t.Errorf("related type = %q, want text/html", root.Params["type"])
				}
				checkInline(t, root.Children[1])
			})

			t.Run("plus an ordinary attachment: mixed holds related and the attachment", func(t *testing.T) {
				root := parseMIME(t, c.compose(t, inlineMessage("Logo", logo("a@b"), plan())))
				if got, want := root.shape(), "multipart/mixed[multipart/related[multipart/alternative[text/plain,text/html],image/png],application/pdf]"; got != want {
					t.Fatalf("tree = %s, want %s", got, want)
				}
				rel := root.Children[0]
				if rel.Params["type"] != "multipart/alternative" {
					t.Errorf("related type = %q, want multipart/alternative", rel.Params["type"])
				}
				checkInline(t, rel.Children[1])
				pdf := root.Children[1]
				if pdf.Disposition != "attachment" || pdf.Filename != "plan.pdf" || pdf.ContentID != "" || !bytes.Equal(pdf.Body, planBytes) {
					t.Errorf("attachment = %s filename=%q Content-ID=%q body=%q, want attachment plan.pdf without Content-ID", pdf.Disposition, pdf.Filename, pdf.ContentID, pdf.Body)
				}
			})

			t.Run("contentId without htmlBody is an ordinary attachment", func(t *testing.T) {
				msg := inlineMessage("Logo", logo("a@b"))
				msg.HTMLBody = ""
				root := parseMIME(t, c.compose(t, msg))
				if got, want := root.shape(), "multipart/mixed[text/plain,image/png]"; got != want {
					t.Fatalf("tree = %s, want %s", got, want)
				}
				att := root.Children[1]
				if att.Disposition != "attachment" || att.Filename != "logo.png" || att.ContentID != "" || !bytes.Equal(att.Body, logoBytes) {
					t.Errorf("attachment = %s filename=%q Content-ID=%q, want attachment logo.png without Content-ID", att.Disposition, att.Filename, att.ContentID)
				}
			})

			t.Run("inline parts keep their order after the body", func(t *testing.T) {
				second := Attachment{Filename: "sig.gif", MIMEType: "image/gif", Content: strings.NewReader("GIF89a"), ContentID: "sig@example.com"}
				root := parseMIME(t, c.compose(t, inlineMessage("Logo", plan(), logo("a@b"), second)))
				if got, want := root.shape(), "multipart/mixed[multipart/related[multipart/alternative[text/plain,text/html],image/png,image/gif],application/pdf]"; got != want {
					t.Fatalf("tree = %s, want %s", got, want)
				}
				if cid := root.Children[0].Children[2].ContentID; cid != "<sig@example.com>" {
					t.Errorf("second inline Content-ID = %q, want <sig@example.com>", cid)
				}
			})
		})
	}
}

// TestCompose_InlineCountsTowardCap: inline parts are inside the composed
// message, so they count toward its cap.
func TestCompose_InlineCountsTowardCap(t *testing.T) {
	restore := SetMaxMessageBytesForTest(4 << 10)
	defer restore()
	big := Attachment{Filename: "big.png", MIMEType: "image/png", Content: bytes.NewReader(bytes.Repeat([]byte{0x89}, 8<<10)), ContentID: "a@b"}
	_, err := ComposeStored(inlineMessage("Logo", big), "id@example.com", time.Now())
	if !errors.Is(err, ErrMessageTooLarge) {
		t.Fatalf("err = %v, want ErrMessageTooLarge", err)
	}
}
