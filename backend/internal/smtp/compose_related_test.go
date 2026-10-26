package smtp

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

// Smoke check for specs/021 R4; the full structure vectors come after the
// owner's approval (tasks T018).
func TestComposeStored_InlinePictureMakesMultipartRelated(t *testing.T) {
	msg := OutgoingMessage{
		From:     "alice@example.com",
		To:       []string{"bob@example.org"},
		TextBody: "Logo",
		HTMLBody: `<p><img src="cid:logo@example.com"></p>`,
		Attachments: []Attachment{
			{Filename: "logo.png", MIMEType: "image/png", Content: bytes.NewReader([]byte("png")), ContentID: "logo@example.com"},
			{Filename: "plan.pdf", MIMEType: "application/pdf", Content: bytes.NewReader([]byte("pdf"))},
		},
	}
	raw, err := ComposeStored(msg, "id@example.com", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	out := string(raw)
	for _, want := range []string{
		"multipart/mixed",
		"multipart/related;",
		`type="multipart/alternative"`,
		"Content-Id: <logo@example.com>",
		"Content-Disposition: inline; filename=logo.png",
		"Content-Disposition: attachment; filename=plan.pdf",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("composed message lacks %q:\n%s", want, out)
		}
	}
}
