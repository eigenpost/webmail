package imap

import (
	"bytes"
	"encoding/base64"
	"errors"
	"io"
	"math/rand/v2"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/eigenpost/webmail/backend/internal/imap/imaptest"
)

// wrapBase64 encodes data as a mail body would carry it: base64 in
// 76-character lines.
func wrapBase64(data []byte) string {
	enc := base64.StdEncoding.EncodeToString(data)
	var b strings.Builder
	for len(enc) > 76 {
		b.WriteString(enc[:76])
		b.WriteString("\r\n")
		enc = enc[76:]
	}
	b.WriteString(enc)
	return b.String()
}

// everyByte is 1 KiB holding every byte value four times.
func everyByte() []byte {
	out := make([]byte, 0, 1024)
	for range 4 {
		for c := range 256 {
			out = append(out, byte(c))
		}
	}
	return out
}

// partsFixture is a message with one part of each kind FetchBodyPart
// serves: quoted-printable text in ISO-8859-1 (1.1), 8bit HTML (1.2.1), a
// base64 inline image (1.2.2), a base64 attachment with a non-ASCII name
// (2), an embedded message (3) and 7bit text without a charset (4).
// Paths 1 and 1.2 are containers.
func partsFixture() string {
	return mimeFixture(`From: alice@example.com
To: bob@example.org
Subject: Parts
MIME-Version: 1.0
Content-Type: multipart/mixed; boundary="mix"

--mix
Content-Type: multipart/alternative; boundary="alt"

--alt
Content-Type: text/plain; charset=ISO-8859-1
Content-Transfer-Encoding: quoted-printable

Caf=E9 menu, soft=
wrapped
--alt
Content-Type: multipart/related; boundary="rel"

--rel
Content-Type: text/html; charset=UTF-8
Content-Transfer-Encoding: 8bit

<p>Café — menu</p>
--rel
Content-Type: image/png
Content-Transfer-Encoding: base64
Content-ID: <logo@example.com>

`) + wrapBase64([]byte("\x89PNG\r\n\x1a\nfake image bytes")) + mimeFixture(`
--rel--
--alt--
--mix
Content-Type: application/octet-stream
Content-Transfer-Encoding: base64
Content-Disposition: attachment; filename*=UTF-8''na%C3%AFve%20%E2%80%93%20data.bin

`) + wrapBase64(everyByte()) + mimeFixture(`
--mix
Content-Type: message/rfc822

From: bob@example.org
Subject: Earlier note

Inner body.
--mix
Content-Type: text/plain
Content-Transfer-Encoding: 7bit

Plain words.
--mix--
`)
}

// readPart fetches uid 7's part at path, reads it to the end in small
// reads and closes it.
func readPart(t *testing.T, s *Session, path string) ([]byte, BodyPartMeta) {
	t.Helper()
	ctx := t.Context()
	rc, meta, err := s.FetchBodyPart(ctx, "INBOX", 7, 0, path)
	if err != nil {
		t.Fatalf("FetchBodyPart(%q) error = %v", path, err)
	}
	var got bytes.Buffer
	if _, err := io.CopyBuffer(&got, struct{ io.Reader }{rc}, make([]byte, 7)); err != nil {
		t.Fatalf("reading part %q: %v", path, err)
	}
	if err := rc.Close(); err != nil {
		t.Fatalf("Close() part %q: %v", path, err)
	}
	if !s.Usable() {
		t.Fatalf("session unusable after reading part %q to the end", path)
	}
	return got.Bytes(), meta
}

func TestFetchBodyPart_Parts(t *testing.T) {
	t.Parallel()
	srv := newFakeIMAPServer(t, withFolders([]fakeFolder{inboxWithMessages(
		fakeMessage{UID: 7, Body: partsFixture()},
	)}))
	defer srv.Close()
	s, _ := connectFake(t, srv)

	html := "<p>Café — menu</p>"
	tests := []struct {
		name, path string
		want       []byte
		wantMeta   BodyPartMeta
	}{
		{
			name: "quoted-printable text keeps its charset", path: "1.1",
			want:     []byte("Caf\xe9 menu, softwrapped"),
			wantMeta: BodyPartMeta{MIMEType: "text/plain; charset=iso-8859-1", Encoding: "quoted-printable", Size: -1},
		},
		{
			name: "8bit html passes through, nested path", path: "1.2.1",
			want:     []byte(html),
			wantMeta: BodyPartMeta{MIMEType: "text/html; charset=utf-8", Encoding: "8bit", Size: int64(len(html))},
		},
		{
			name: "base64 inline image, two levels down", path: "1.2.2",
			want:     []byte("\x89PNG\r\n\x1a\nfake image bytes"),
			wantMeta: BodyPartMeta{MIMEType: "image/png", Encoding: "base64", Size: -1},
		},
		{
			name: "base64 binary attachment round-trips exactly", path: "2",
			want:     everyByte(),
			wantMeta: BodyPartMeta{MIMEType: "application/octet-stream", Encoding: "base64", Size: -1, Filename: "naïve – data.bin"},
		},
		{
			name: "embedded message served as stored", path: "3",
			want:     []byte("From: bob@example.org\r\nSubject: Earlier note\r\n\r\nInner body."),
			wantMeta: BodyPartMeta{MIMEType: "message/rfc822", Encoding: "7bit", Size: 59, Filename: "Earlier note.eml"},
		},
		{
			name: "7bit text without a charset", path: "4",
			want:     []byte("Plain words."),
			wantMeta: BodyPartMeta{MIMEType: "text/plain", Encoding: "7bit", Size: 12},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, meta := readPart(t, s, tt.path)
			if !bytes.Equal(got, tt.want) {
				t.Errorf("part %s = %q, want %q", tt.path, got, tt.want)
			}
			if meta != tt.wantMeta {
				t.Errorf("part %s meta = %+v, want %+v", tt.path, meta, tt.wantMeta)
			}
		})
	}

	if flags := srv.MessagesIn("INBOX")[0].Flags; containsFold(flags, `\Seen`) {
		t.Errorf("flags after part fetches = %v, want no \\Seen", flags)
	}
	for _, line := range srv.Lines() {
		if strings.Contains(strings.ToUpper(line), "BODY[") {
			t.Errorf("FetchBodyPart sent a non-PEEK body section: %s", line)
		}
	}
	if n := srv.Logins(); n != 1 {
		t.Errorf("server saw %d logins, want 1 (one connection served every part)", n)
	}
}

func TestFetchBodyPart_UnknownOrContainerPath(t *testing.T) {
	t.Parallel()
	srv := newFakeIMAPServer(t, withFolders([]fakeFolder{inboxWithMessages(
		fakeMessage{UID: 7, Body: partsFixture()},
	)}))
	defer srv.Close()
	s, ctx := connectFake(t, srv)

	for _, path := range []string{"1", "1.2", "9", "1.2.3", "2.1", "0", "01", "1..2", "x", "1 BODY[]"} {
		rc, _, err := s.FetchBodyPart(ctx, "INBOX", 7, 0, path)
		var notFound *ErrNotFound
		if !errors.As(err, &notFound) {
			if rc != nil {
				rc.Close()
			}
			t.Fatalf("FetchBodyPart(%q) error = %v, want ErrNotFound", path, err)
		}
		if rc != nil {
			t.Fatalf("FetchBodyPart(%q) returned a reader with its error", path)
		}
	}
	if _, _, err := s.FetchBodyPart(ctx, "INBOX", 99, 0, "1"); !errors.As(err, new(*ErrNotFound)) {
		t.Fatalf("FetchBodyPart(uid 99) error = %v, want ErrNotFound", err)
	}
	// Refusals leave the session free for the next command.
	if got, _ := readPart(t, s, "4"); string(got) != "Plain words." {
		t.Fatalf("part 4 after refusals = %q", got)
	}
}

func TestFetchBodyPart_WholeMessageUnchanged(t *testing.T) {
	t.Parallel()
	body := partsFixture()
	srv := newFakeIMAPServer(t, withFolders([]fakeFolder{inboxWithMessages(
		fakeMessage{UID: 7, Body: body},
	)}))
	defer srv.Close()
	s, _ := connectFake(t, srv)

	for _, path := range []string{"", "-"} {
		got, meta := readPart(t, s, path)
		if !bytes.Equal(got, []byte(body)) {
			t.Errorf("whole message (%q) differs from the stored bytes", path)
		}
		want := BodyPartMeta{MIMEType: "message/rfc822", Encoding: "7bit", Size: int64(len(body))}
		if meta != want {
			t.Errorf("whole message (%q) meta = %+v, want %+v", path, meta, want)
		}
	}
	for _, cmd := range srv.Lines() {
		if strings.Contains(strings.ToUpper(cmd), "BODYSTRUCTURE") {
			t.Errorf("whole-message fetch asked for BODYSTRUCTURE: %s", cmd)
		}
	}
	if flags := srv.MessagesIn("INBOX")[0].Flags; containsFold(flags, `\Seen`) {
		t.Errorf("flags after whole-message fetches = %v, want no \\Seen", flags)
	}
}

func TestFetchBodyPart_UIDValidity(t *testing.T) {
	t.Parallel()
	srv := newFakeIMAPServer(t, withFolders([]fakeFolder{inboxWithMessages(
		fakeMessage{UID: 7, Body: partsFixture()},
	)}))
	defer srv.Close()
	s, ctx := connectFake(t, srv)

	for _, path := range []string{"4", "-"} {
		rc, _, err := s.FetchBodyPart(ctx, "INBOX", 7, 1, path)
		if err != nil {
			t.Fatalf("FetchBodyPart(%q, uidValidity 1) error = %v", path, err)
		}
		if _, err := io.ReadAll(rc); err != nil {
			t.Fatalf("reading %q: %v", path, err)
		}
		if err := rc.Close(); err != nil {
			t.Fatalf("Close %q: %v", path, err)
		}

		_, _, err = s.FetchBodyPart(ctx, "INBOX", 7, 2, path)
		var stale *ErrUIDValidityChanged
		if !errors.As(err, &stale) || stale.Want != 2 || stale.Got != 1 {
			t.Fatalf("FetchBodyPart(%q, uidValidity 2) error = %v, want ErrUIDValidityChanged 2 -> 1", path, err)
		}
	}
}

// TestFetchBodyPart_LargePartStreams: a 5 MiB base64 attachment is
// decoded as it arrives. The server holds the literal at its halfway
// point; the reader must hand out over a megabyte of decoded bytes before
// the server sends the rest, so the part is never held whole in memory.
func TestFetchBodyPart_LargePartStreams(t *testing.T) {
	t.Parallel()
	data := make([]byte, 5<<20)
	rng := rand.New(rand.NewPCG(17, 2026))
	for i := range data {
		data[i] = byte(rng.UintN(256))
	}
	body := mimeFixture(`From: alice@example.com
Subject: Big
Content-Type: multipart/mixed; boundary="mix"

--mix
Content-Type: text/plain

See attached.
--mix
Content-Type: application/octet-stream
Content-Transfer-Encoding: base64
Content-Disposition: attachment; filename="big.bin"

`) + wrapBase64(data) + "\r\n--mix--\r\n"

	release := make(chan struct{})
	srv := newFakeIMAPServer(t, withFolders([]fakeFolder{inboxWithMessages(
		fakeMessage{UID: 7, Body: body},
	)}), imaptest.WithSectionPause(release))
	defer srv.Close()
	s, ctx := connectFake(t, srv)

	rc, meta, err := s.FetchBodyPart(ctx, "INBOX", 7, 0, "2")
	if err != nil {
		t.Fatalf("FetchBodyPart() error = %v", err)
	}
	defer rc.Close()
	if meta.Size != -1 {
		t.Errorf("meta.Size = %d, want -1 (decoded length unknown up front)", meta.Size)
	}

	const before = 1 << 20
	got := make([]byte, 0, len(data))
	buf := make([]byte, 32<<10)
	early := make(chan error, 1)
	go func() {
		for len(got) < before {
			n, err := rc.Read(buf)
			got = append(got, buf[:n]...)
			if err != nil {
				early <- err
				return
			}
		}
		early <- nil
	}()
	select {
	case err := <-early:
		if err != nil {
			t.Fatalf("read before the server finished: %v after %d bytes", err, len(got))
		}
	case <-time.After(10 * time.Second):
		srv.Close() // ends the blocked read before the reader is closed
		<-early
		t.Fatalf("no %d decoded bytes while the server held the second half of the literal", before)
	}
	if len(got) >= len(data) {
		t.Fatalf("read %d bytes before the server sent the second half; the test proves nothing", len(got))
	}

	close(release)
	for {
		n, err := rc.Read(buf)
		got = append(got, buf[:n]...)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("Read() error = %v after %d bytes", err, len(got))
		}
	}
	if !bytes.Equal(got, data) {
		t.Fatalf("decoded %d bytes, not the %d attached bytes", len(got), len(data))
	}
	if err := rc.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	if !s.Usable() {
		t.Fatal("session unusable after the full read")
	}
}

func TestBase64Filter(t *testing.T) {
	t.Parallel()
	tests := []struct{ name, in, want string }{
		{"lines and spaces", "aGVs\r\nbG8g \t d29y\nbGQ=\r\n", "hello world"},
		{"missing padding, two short", "aGVsbG8", "hello"},
		{"missing padding, one short", "aGVsbA", "hell"},
		{"padded", "aGk=", "hi"},
		{"empty", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r, identity := transferDecoder("base64", iotest.OneByteReader(strings.NewReader(tt.in)))
			if identity {
				t.Fatal("base64 reported as an identity encoding")
			}
			got, err := io.ReadAll(r)
			if err != nil {
				t.Fatalf("ReadAll() error = %v", err)
			}
			if string(got) != tt.want {
				t.Errorf("decoded %q, want %q", got, tt.want)
			}
		})
	}
}
