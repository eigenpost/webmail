package api

import (
	"bytes"
	"encoding/base64"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/eigenpost/webmail/backend/internal/imap/imaptest"
	"github.com/eigenpost/webmail/backend/internal/imap/pool"
)

// partEngine serves one part with meta, recording the call.
func partEngine(content string, meta imap.BodyPartMeta) *fakeEngine {
	return &fakeEngine{
		FetchBodyPartFunc: func(folder string, uid uint32, partPath string) (io.ReadCloser, imap.BodyPartMeta, error) {
			return io.NopCloser(strings.NewReader(content)), meta, nil
		},
	}
}

func TestFetchBodyPart_PartHeaders(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name            string
		path            string
		meta            imap.BodyPartMeta
		wantCSP         string
		wantDisposition string
	}{
		{
			name:            "named part: inline, RFC 5987 encoded name",
			path:            "2",
			meta:            imap.BodyPartMeta{MIMEType: "application/octet-stream", Size: -1, Filename: "naïve – data.bin"},
			wantCSP:         "sandbox",
			wantDisposition: "inline; filename*=UTF-8''na%C3%AFve%20%E2%80%93%20data.bin",
		},
		{
			name:            "name with quotes, separators and a line break stays one header value",
			path:            "3",
			meta:            imap.BodyPartMeta{MIMEType: "text/html; charset=utf-8", Size: 5, Filename: "a\"b;c\r\nd/e.html"},
			wantCSP:         "sandbox",
			wantDisposition: "inline; filename*=UTF-8''a%22b%3Bc%0D%0Ad%2Fe.html",
		},
		{
			name:    "unnamed part: no disposition",
			path:    "1.2",
			meta:    imap.BodyPartMeta{MIMEType: "text/plain; charset=iso-8859-1", Size: 5},
			wantCSP: "sandbox",
		},
		{
			name: "whole message: only nosniff added",
			path: "-",
			meta: imap.BodyPartMeta{MIMEType: "message/rfc822", Encoding: "7bit", Size: 5, Filename: "ignored.eml"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			engine := partEngine("bytes", tt.meta)
			handler := NewImapHandlers(fixedImapResolver(engine))
			rec := serveStructure(t, handler, "/api/v1/accounts/acct1/folders/INBOX/messages/7/parts/"+tt.path)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200; body %s", rec.Code, rec.Body.String())
			}
			h := rec.Header()
			if got := h.Get("Content-Type"); got != tt.meta.MIMEType {
				t.Errorf("Content-Type = %q, want %q", got, tt.meta.MIMEType)
			}
			if got := h.Get("X-Content-Type-Options"); got != "nosniff" {
				t.Errorf("X-Content-Type-Options = %q, want nosniff", got)
			}
			if got := h.Get("Content-Security-Policy"); got != tt.wantCSP {
				t.Errorf("Content-Security-Policy = %q, want %q", got, tt.wantCSP)
			}
			if got := h.Get("Content-Disposition"); got != tt.wantDisposition {
				t.Errorf("Content-Disposition = %q, want %q", got, tt.wantDisposition)
			}
			wantLength := ""
			if tt.meta.Size >= 0 {
				wantLength = strconv.FormatInt(tt.meta.Size, 10)
			}
			if got := h.Get("Content-Length"); got != wantLength {
				t.Errorf("Content-Length = %q, want %q", got, wantLength)
			}
			if rec.Body.String() != "bytes" {
				t.Errorf("body = %q, want %q", rec.Body.String(), "bytes")
			}
		})
	}
}

func TestFetchBodyPart_UIDValidityQuery(t *testing.T) {
	t.Parallel()
	engine := partEngine("bytes", imap.BodyPartMeta{MIMEType: "text/plain", Size: 5})
	handler := NewImapHandlers(fixedImapResolver(engine))
	rec := serveStructure(t, handler, "/api/v1/accounts/acct1/folders/INBOX/messages/7/parts/1.2?uidValidity=42")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body %s", rec.Code, rec.Body.String())
	}
	if engine.gotUIDValidity != 42 || engine.gotPartPath != "1.2" || engine.gotUID != 7 {
		t.Errorf("FetchBodyPart(uid %d, uidValidity %d, part %q), want (7, 42, 1.2)", engine.gotUID, engine.gotUIDValidity, engine.gotPartPath)
	}

	// An invalid value never reaches the engine (an unset Func panics).
	rec = serveStructure(t, NewImapHandlers(fixedImapResolver(&fakeEngine{})), "/api/v1/accounts/acct1/folders/INBOX/messages/7/parts/1?uidValidity=x")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid uidValidity: status = %d, want 400; body %s", rec.Code, rec.Body.String())
	}
}

func TestFetchBodyPart_Errors(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		err        error
		wantStatus int
	}{
		{"unknown part", &imap.ErrNotFound{Folder: "INBOX", UID: 7, Part: "9"}, http.StatusNotFound},
		{"stale uidValidity", &imap.ErrUIDValidityChanged{Folder: "INBOX", Want: 2, Got: 1}, http.StatusConflict},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			engine := &fakeEngine{
				FetchBodyPartFunc: func(folder string, uid uint32, partPath string) (io.ReadCloser, imap.BodyPartMeta, error) {
					return nil, imap.BodyPartMeta{}, tt.err
				},
			}
			rec := serveStructure(t, NewImapHandlers(fixedImapResolver(engine)), "/api/v1/accounts/acct1/folders/INBOX/messages/7/parts/9")
			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d; body %s", rec.Code, tt.wantStatus, rec.Body.String())
			}
			if got := rec.Header().Get("Content-Security-Policy"); got != "" {
				t.Errorf("error response carries Content-Security-Policy %q", got)
			}
		})
	}
}

// TestFetchBodyPart_ThroughPool serves real parts from the fake IMAP
// server through a pooled session: decoded bytes, the part's headers, 404
// for a container and an unknown path, the message left unread.
func TestFetchBodyPart_ThroughPool(t *testing.T) {
	t.Parallel()
	binary := make([]byte, 0, 512)
	for c := range 256 {
		binary = append(binary, byte(c), byte(255-c))
	}
	body := strings.ReplaceAll(`From: alice@example.com
Subject: Report
Content-Type: multipart/mixed; boundary="mix"

--mix
Content-Type: multipart/alternative; boundary="alt"

--alt
Content-Type: text/plain; charset=ISO-8859-1
Content-Transfer-Encoding: quoted-printable

Caf=E9
--alt
Content-Type: text/html; charset=UTF-8

<p>Hi</p>
--alt--
--mix
Content-Type: application/pdf
Content-Transfer-Encoding: base64
Content-Disposition: attachment; filename*=UTF-8''r%C3%A9sum%C3%A9.pdf

`, "\n", "\r\n") + base64.StdEncoding.EncodeToString(binary) + "\r\n--mix--\r\n"

	srv := imaptest.NewServer(t, imaptest.WithFolders([]imaptest.Folder{{
		Name: "INBOX", Delimiter: "/", UIDValidity: 7, RealFetch: true,
		Messages: []imaptest.Message{{UID: 3, Body: body}},
	}}))
	defer srv.Close()
	resolve, _ := poolResolver(t, srv, pool.Config{})
	handler := NewImapHandlers(resolve)
	base := "/api/v1/accounts/acct1/folders/INBOX/messages/3/parts/"

	rec := serveStructure(t, handler, base+"2?uidValidity=7")
	if rec.Code != http.StatusOK {
		t.Fatalf("part 2: status = %d, want 200; body %s", rec.Code, rec.Body.String())
	}
	if !bytes.Equal(rec.Body.Bytes(), binary) {
		t.Errorf("part 2 = %d bytes, not the %d attached bytes", rec.Body.Len(), len(binary))
	}
	h := rec.Header()
	want := map[string]string{
		"Content-Type":            "application/pdf",
		"Content-Disposition":     "inline; filename*=UTF-8''r%C3%A9sum%C3%A9.pdf",
		"Content-Security-Policy": "sandbox",
		"X-Content-Type-Options":  "nosniff",
		"Content-Length":          "",
	}
	for k, v := range want {
		if got := h.Get(k); got != v {
			t.Errorf("part 2 %s = %q, want %q", k, got, v)
		}
	}

	rec = serveStructure(t, handler, base+"1.1")
	if rec.Code != http.StatusOK || rec.Body.String() != "Caf\xe9" {
		t.Fatalf("part 1.1: status %d, body %q; want 200, %q", rec.Code, rec.Body.String(), "Caf\xe9")
	}
	if got := rec.Header().Get("Content-Type"); got != "text/plain; charset=iso-8859-1" {
		t.Errorf("part 1.1 Content-Type = %q, want text/plain; charset=iso-8859-1", got)
	}

	for _, path := range []string{"1", "5", "1.3"} {
		rec = serveStructure(t, handler, base+path)
		if rec.Code != http.StatusNotFound {
			t.Errorf("part %s: status = %d, want 404; body %s", path, rec.Code, rec.Body.String())
		}
	}
	rec = serveStructure(t, handler, base+"2?uidValidity=8")
	if rec.Code != http.StatusConflict {
		t.Errorf("stale uidValidity: status = %d, want 409; body %s", rec.Code, rec.Body.String())
	}

	rec = serveStructure(t, handler, base+"-")
	if rec.Code != http.StatusOK || rec.Body.String() != body {
		t.Errorf("whole message: status %d, %d bytes; want 200 and the stored %d bytes", rec.Code, rec.Body.Len(), len(body))
	}
	if flags := srv.MessagesIn("INBOX")[0].Flags; len(flags) != 0 {
		t.Errorf("flags = %v, want none (never sets \\Seen)", flags)
	}
}
