//go:build integration

package smtp

// Integration test suite for tasks-smtp.md S021, exercising the real
// Client.Send implementation (send.go, compose.go) against a real SMTP
// catcher (Mailpit, started via backend/docker-compose.test.yml) rather than
// the in-process fake server harness used by send_test.go/compose_test.go/
// capabilities_test.go.
//
// This file is guarded by the `integration` build tag (mirroring
// backend/internal/imap/integration_test.go's pattern; see quickstart.md
// Amendment §6's `-tags integration` invocation) so it is excluded from the
// default `go test ./...` loop: running it requires a live Mailpit
// container reachable at IMAPIO_TEST_SMTP_HOST/_PORT with its REST API at
// IMAPIO_TEST_SMTP_API_PORT, which is not available in every dev/CI
// environment. Each test skips cleanly (via integrationSMTPConfig's t.Skip)
// rather than failing when those env vars are unset, so
// `go test -tags integration ./...` is still safe to run without Docker/a
// live catcher present — it just skips.
//
// Mailpit accepts no authentication and, by default, accepts every message
// for every recipient with no scriptable per-recipient rejection rules
// (unlike Greenmail's IMAP side, Mailpit has no equivalent of a "bounce this
// address" config knob reachable via its REST API or env vars as of the
// image pinned here). The all-rejected/partial-rejection path is therefore
// already covered by send_test.go's fake-server-backed
// TestClient_Send_PartialRejection/TestClient_Send_AllRejected (S010) and is
// deliberately NOT re-attempted here against Mailpit — faking a rejection by,
// say, sending to a malformed address would test address parsing, not
// server-side rejection handling, which is not what this suite is for.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jimmy-yazji/imapio/backend/internal/imap"
)

// integrationSMTPConfig reads the IMAPIO_TEST_SMTP_* env vars documented in
// quickstart.md Amendment §6 and returns an SMTPConfig ready to pass to
// Client.Send/Capabilities, plus the Mailpit REST API base URL. It skips the
// calling test (rather than failing) when the required env vars aren't set,
// matching backend/internal/imap/integration_test.go's
// integrationConfig pattern.
func integrationSMTPConfig(t *testing.T) (SMTPConfig, string) {
	t.Helper()

	host := os.Getenv("IMAPIO_TEST_SMTP_HOST")
	portStr := os.Getenv("IMAPIO_TEST_SMTP_PORT")
	apiPortStr := os.Getenv("IMAPIO_TEST_SMTP_API_PORT")

	if host == "" || portStr == "" || apiPortStr == "" {
		t.Skip("set IMAPIO_TEST_SMTP_HOST/_PORT/_API_PORT to run integration tests against a real SMTP catcher (see quickstart.md Amendment §6)")
	}

	port, err := strconv.Atoi(portStr)
	if err != nil {
		t.Fatalf("invalid IMAPIO_TEST_SMTP_PORT %q: %v", portStr, err)
	}

	cfg := SMTPConfig{
		AccountID: "integration-test",
		Host:      host,
		Port:      port,
		// Mailpit's SMTP listener (container-internal 1025, mapped to host
		// 3025 in docker-compose.test.yml) offers no TLS/STARTTLS and no
		// auth; TLSModeNone + empty Username is dev/local-test only, same
		// caveat as the IMAP suite's TLSModeNone use against Greenmail.
		TLSMode: imap.TLSModeNone,
	}

	apiBase := fmt.Sprintf("http://%s:%s", host, apiPortStr)
	return cfg, apiBase
}

// mailpitMessageSummary is the subset of Mailpit's
// GET /api/v1/messages list-item shape this suite needs.
type mailpitMessageSummary struct {
	ID      string
	Subject string
	To      []mailpitAddress
}

type mailpitAddress struct {
	Name    string
	Address string
}

type mailpitListResponse struct {
	Messages []mailpitMessageSummary `json:"messages"`
}

// mailpitMessageDetail is the subset of Mailpit's
// GET /api/v1/message/{ID} shape this suite needs.
type mailpitMessageDetail struct {
	Subject     string
	Text        string
	Attachments []mailpitAttachment
}

type mailpitAttachment struct {
	FileName  string
	Size      int64
	Checksums mailpitChecksums
}

type mailpitChecksums struct {
	SHA256 string
}

// findMailpitMessageBySubject polls Mailpit's REST API (apiBase, per
// integrationSMTPConfig) for a message with the given subject, retrying for
// up to 10s to tolerate the brief delay between SMTP DATA completing and
// Mailpit indexing the message for its list API. Fails the test if no
// matching message appears in time.
func findMailpitMessageBySubject(ctx context.Context, t *testing.T, apiBase, subject string) mailpitMessageSummary {
	t.Helper()

	deadline := time.Now().Add(10 * time.Second)
	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiBase+"/api/v1/messages", nil)
		if err != nil {
			t.Fatalf("building Mailpit list request: %v", err)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("querying Mailpit /api/v1/messages: %v (is the mailpit container from backend/docker-compose.test.yml running and reachable at %s?)", err, apiBase)
		}
		var list mailpitListResponse
		derr := json.NewDecoder(resp.Body).Decode(&list)
		resp.Body.Close()
		if derr != nil {
			t.Fatalf("decoding Mailpit /api/v1/messages response: %v", derr)
		}

		for _, m := range list.Messages {
			if m.Subject == subject {
				return m
			}
		}

		if time.Now().After(deadline) {
			t.Fatalf("no Mailpit message with subject %q appeared within 10s (got %d message(s) total)", subject, len(list.Messages))
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// fetchMailpitMessageDetail fetches the full message detail (including
// attachment checksums) for the message with the given Mailpit ID.
func fetchMailpitMessageDetail(ctx context.Context, t *testing.T, apiBase, id string) mailpitMessageDetail {
	t.Helper()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiBase+"/api/v1/message/"+id, nil)
	if err != nil {
		t.Fatalf("building Mailpit detail request: %v", err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("querying Mailpit /api/v1/message/%s: %v", id, err)
	}
	defer resp.Body.Close()

	var detail mailpitMessageDetail
	if err := json.NewDecoder(resp.Body).Decode(&detail); err != nil {
		t.Fatalf("decoding Mailpit /api/v1/message/%s response: %v", id, err)
	}
	return detail
}

// TestClient_Integration_FullSend sends a message with a small attachment
// via a real Client.Send call against Mailpit, then polls Mailpit's REST API
// to confirm the message actually arrived with the right subject, recipient,
// and attachment, per quickstart.md Amendment §6's "full send" case.
func TestClient_Integration_FullSend(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	cfg, apiBase := integrationSMTPConfig(t)

	subject := fmt.Sprintf("imapio-integration-full-send-%d", time.Now().UnixNano())
	attachmentContent := "hello from the integration attachment\n"

	client := &Client{}
	result, err := client.Send(ctx, cfg, OutgoingMessage{
		From:     "sender@example.com",
		To:       []string{"recipient@example.com"},
		Subject:  subject,
		TextBody: "Hello from TestClient_Integration_FullSend.",
		Attachments: []Attachment{
			{
				Filename: "note.txt",
				MIMEType: "text/plain",
				Content:  strings.NewReader(attachmentContent),
			},
		},
	})
	if err != nil {
		t.Fatalf("Send() error = %v, want nil (is the mailpit container from backend/docker-compose.test.yml running and reachable at %s:%d?)", err, cfg.Host, cfg.Port)
	}
	if len(result.Rejected) != 0 {
		t.Fatalf("Send() Rejected = %+v, want empty", result.Rejected)
	}
	if len(result.Accepted) != 1 || result.Accepted[0] != "recipient@example.com" {
		t.Fatalf("Send() Accepted = %+v, want [recipient@example.com]", result.Accepted)
	}

	summary := findMailpitMessageBySubject(ctx, t, apiBase, subject)

	foundRecipient := false
	for _, to := range summary.To {
		if to.Address == "recipient@example.com" {
			foundRecipient = true
			break
		}
	}
	if !foundRecipient {
		t.Errorf("Mailpit message To = %+v, want recipient@example.com present", summary.To)
	}

	detail := fetchMailpitMessageDetail(ctx, t, apiBase, summary.ID)
	if len(detail.Attachments) != 1 {
		t.Fatalf("Mailpit message Attachments = %+v, want exactly 1", detail.Attachments)
	}
	if detail.Attachments[0].FileName != "note.txt" {
		t.Errorf("Mailpit attachment FileName = %q, want %q", detail.Attachments[0].FileName, "note.txt")
	}

	wantSum := sha256.Sum256([]byte(attachmentContent))
	if got := detail.Attachments[0].Checksums.SHA256; got != hex.EncodeToString(wantSum[:]) {
		t.Errorf("Mailpit attachment SHA256 = %q, want %q (content mismatch)", got, hex.EncodeToString(wantSum[:]))
	}
}

// TestClient_Integration_StreamedAttachment sends a message with a several-
// MB attachment via a real Client.Send call against Mailpit, then compares a
// SHA-256 hash of what Mailpit actually received (via its per-attachment
// Checksums.SHA256, confirmed against a live Mailpit instance during this
// suite's development — see Mailpit's REST API) against a hash of what was
// sent, proving the multi-MB body arrived byte-for-byte intact. This
// mirrors internal/imap/integration_test.go's
// TestEngine_Integration_StreamedFetch in spirit (streamed handling of a
// multi-MB payload against a real server, not just the fake one), and
// incidentally exercises compose.go's io.Pipe-based streaming
// (writeAttachment's io.Copy from Attachment.Content) against a real TCP
// connection rather than the in-process fake server harness.
func TestClient_Integration_StreamedAttachment(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	cfg, apiBase := integrationSMTPConfig(t)

	// Build a deliberately large (~5MiB) synthetic attachment out of
	// pseudo-random bytes (a fixed seed keeps the test deterministic) so
	// this test proves streaming/integrity against a real, multi-MB
	// payload rather than a small fixture.
	const attachmentSize = 5 * 1024 * 1024
	payload := make([]byte, attachmentSize)
	rand.New(rand.NewSource(42)).Read(payload)

	wantSum := sha256.Sum256(payload)
	wantSumHex := hex.EncodeToString(wantSum[:])

	subject := fmt.Sprintf("imapio-integration-streamed-attachment-%d", time.Now().UnixNano())

	sendStart := time.Now()
	client := &Client{}
	result, err := client.Send(ctx, cfg, OutgoingMessage{
		From:     "sender@example.com",
		To:       []string{"recipient@example.com"},
		Subject:  subject,
		TextBody: "Hello from TestClient_Integration_StreamedAttachment.",
		Attachments: []Attachment{
			{
				Filename: "bigfile.bin",
				MIMEType: "application/octet-stream",
				Content:  &byteReader{data: payload},
			},
		},
	})
	sendLatency := time.Since(sendStart)
	if err != nil {
		t.Fatalf("Send() error = %v, want nil", err)
	}
	if len(result.Rejected) != 0 {
		t.Fatalf("Send() Rejected = %+v, want empty", result.Rejected)
	}
	t.Logf("Send() of a ~%dMiB attachment completed in %v", attachmentSize/(1024*1024), sendLatency)

	summary := findMailpitMessageBySubject(ctx, t, apiBase, subject)
	detail := fetchMailpitMessageDetail(ctx, t, apiBase, summary.ID)

	if len(detail.Attachments) != 1 {
		t.Fatalf("Mailpit message Attachments = %+v, want exactly 1", detail.Attachments)
	}
	att := detail.Attachments[0]
	if att.Size != attachmentSize {
		t.Errorf("Mailpit attachment Size = %d, want %d", att.Size, attachmentSize)
	}
	if att.Checksums.SHA256 != wantSumHex {
		t.Errorf("Mailpit attachment SHA256 = %q, want %q (the ~%dMiB attachment did not arrive intact)", att.Checksums.SHA256, wantSumHex, attachmentSize/(1024*1024))
	}
}

// byteReader is a minimal io.Reader over an in-memory byte slice that
// deliberately hands back small chunks (never the whole slice in one Read
// call), so this test's Send call demonstrably reads the attachment
// incrementally rather than in one io.ReadAll-style gulp — matching
// compose_test.go's fake-server-backed assertion in spirit, just against a
// real server here.
type byteReader struct {
	data []byte
	pos  int
}

func (r *byteReader) Read(p []byte) (int, error) {
	if r.pos >= len(r.data) {
		return 0, io.EOF
	}
	// Cap each Read to at most 8KiB regardless of the caller's buffer size,
	// forcing multiple Read calls for a multi-MB payload.
	const chunk = 8 * 1024
	n := copy(p[:min(len(p), chunk)], r.data[r.pos:])
	r.pos += n
	return n, nil
}
