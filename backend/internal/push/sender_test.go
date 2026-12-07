package push

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

// decryptForTest is the receiving side of RFC 8291, written out here so a
// test can check what the library sent: the record size, the padding and
// the payload.
func decryptForTest(t *testing.T, body []byte, uaKey *ecdh.PrivateKey, auth []byte) []byte {
	t.Helper()
	if len(body) < 21 {
		t.Fatalf("body is %d bytes", len(body))
	}
	salt := body[:16]
	if rs := binary.BigEndian.Uint32(body[16:20]); rs != recordSize {
		t.Fatalf("rs = %d, want %d", rs, recordSize)
	}
	idLen := int(body[20])
	senderPub, err := ecdh.P256().NewPublicKey(body[21 : 21+idLen])
	if err != nil {
		t.Fatal(err)
	}
	shared, err := uaKey.ECDH(senderPub)
	if err != nil {
		t.Fatal(err)
	}
	info := append([]byte("WebPush: info\x00"), uaKey.PublicKey().Bytes()...)
	info = append(info, senderPub.Bytes()...)
	ikm, err := hkdf.Key(sha256.New, shared, auth, string(info), 32)
	if err != nil {
		t.Fatal(err)
	}
	cek, err := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: aes128gcm\x00", 16)
	if err != nil {
		t.Fatal(err)
	}
	nonce, err := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: nonce\x00", 12)
	if err != nil {
		t.Fatal(err)
	}
	block, err := aes.NewCipher(cek)
	if err != nil {
		t.Fatal(err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	record, err := gcm.Open(nil, nonce, body[21+idLen:], nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(record) != paddedSize {
		t.Fatalf("record length = %d, want %d", len(record), paddedSize)
	}
	end := bytes.LastIndexByte(record, 0x02)
	if end < 0 {
		t.Fatal("no delimiter")
	}
	for _, b := range record[end+1:] {
		if b != 0 {
			t.Fatal("non-zero padding")
		}
	}
	return record[:end]
}

// subscription is a browser's side of a subscription: its key pair and auth
// secret.
func subscription(t *testing.T) (*ecdh.PrivateKey, []byte) {
	t.Helper()
	ua, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	auth := make([]byte, 16)
	if _, err := rand.Read(auth); err != nil {
		t.Fatal(err)
	}
	return ua, auth
}

// verifyVAPID checks an Authorization header as a push service would: the
// JWT is ES256-signed by the key the header names, which is ours, and its
// claims name the endpoint's origin, our contact and an expiry within a day.
func verifyVAPID(t *testing.T, header string, keys *Keys, endpoint, subject string) {
	t.Helper()
	rest, ok := strings.CutPrefix(header, "vapid t=")
	if !ok {
		t.Fatalf("Authorization = %q", header)
	}
	jwt, pub, ok := strings.Cut(rest, ", k=")
	if !ok || pub != keys.PublicKeyString() {
		t.Fatalf("Authorization = %q, want k=%s", header, keys.PublicKeyString())
	}
	parts := strings.Split(jwt, ".")
	if len(parts) != 3 {
		t.Fatalf("jwt %q", jwt)
	}
	dec := func(s string) []byte {
		t.Helper()
		b, err := base64.RawURLEncoding.DecodeString(s)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	var head map[string]string
	if err := json.Unmarshal(dec(parts[0]), &head); err != nil {
		t.Fatal(err)
	}
	if head["alg"] != "ES256" {
		t.Fatalf("jwt header %v", head)
	}
	var claims struct {
		Aud string `json:"aud"`
		Exp int64  `json:"exp"`
		Sub string `json:"sub"`
	}
	if err := json.Unmarshal(dec(parts[1]), &claims); err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(endpoint)
	if err != nil {
		t.Fatal(err)
	}
	if claims.Aud != u.Scheme+"://"+u.Host {
		t.Errorf("aud = %q", claims.Aud)
	}
	if claims.Sub != subject {
		t.Errorf("sub = %q, want %q", claims.Sub, subject)
	}
	if exp := time.Unix(claims.Exp, 0); time.Until(exp) <= 0 || time.Until(exp) > 24*time.Hour {
		t.Errorf("exp = %v, want within the next day", exp)
	}
	sig := dec(parts[2])
	if len(sig) != 64 {
		t.Fatalf("signature %d bytes, want raw r||s", len(sig))
	}
	pk, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), dec(pub))
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if !ecdsa.Verify(pk, digest[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		t.Fatal("VAPID signature doesn't verify against our public key")
	}
}

const devicePath = "/send/device-secret-token"

type fakePushService struct {
	mu       sync.Mutex
	statuses []int
	headers  []http.Header
	bodies   [][]byte
	extra    http.Header
}

func (f *fakePushService) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	f.mu.Lock()
	f.headers = append(f.headers, r.Header.Clone())
	f.bodies = append(f.bodies, body)
	status := http.StatusCreated
	if n := len(f.headers) - 1; n < len(f.statuses) {
		status = f.statuses[n]
	} else if len(f.statuses) > 0 {
		status = f.statuses[len(f.statuses)-1]
	}
	for k, v := range f.extra {
		w.Header()[k] = v
	}
	f.mu.Unlock()
	if r.Method != http.MethodPost || r.URL.Path != devicePath {
		status = http.StatusTeapot
	}
	w.WriteHeader(status)
}

func (f *fakePushService) calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.headers)
}

type sendHarness struct {
	sender *Sender
	device Device
	keys   *Keys
	sleeps []time.Duration
	logs   *bytes.Buffer
}

func newSendHarness(t *testing.T, svc http.Handler) (*sendHarness, *httptest.Server, func([]byte) []byte) {
	t.Helper()
	srv := httptest.NewServer(svc)
	t.Cleanup(srv.Close)
	keys, err := GenerateKeys()
	if err != nil {
		t.Fatal(err)
	}
	ua, auth := subscription(t)
	h := &sendHarness{keys: keys, logs: &bytes.Buffer{}}
	h.sender = NewSender(slog.New(slog.NewTextHandler(h.logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	// The test server isn't a push service; TestSendRefusedEndpoint covers the check.
	h.sender.check = func(string) error { return nil }
	h.sender.now = func() time.Time { return time.Unix(1_800_000_000, 0) }
	h.sender.sleep = func(ctx context.Context, d time.Duration) error {
		h.sleeps = append(h.sleeps, d)
		return ctx.Err()
	}
	h.device = Device{
		Endpoint: srv.URL + devicePath,
		P256dh:   ua.PublicKey().Bytes(),
		Auth:     auth,
		Origin:   "https://mail.example.org",
	}
	return h, srv, func(body []byte) []byte { return decryptForTest(t, body, ua, auth) }
}

func TestSendHeadersAndBody(t *testing.T) {
	t.Parallel()
	svc := &fakePushService{}
	h, _, decrypt := newSendHarness(t, svc)
	payload := []byte(`{"kind":"arrived","title":"Alice"}`)
	if err := h.sender.Send(context.Background(), h.device, h.keys, payload); err != nil {
		t.Fatal(err)
	}
	if svc.calls() != 1 {
		t.Fatalf("calls = %d", svc.calls())
	}
	hdr := svc.headers[0]
	for k, want := range map[string]string{
		"Content-Encoding": "aes128gcm",
		"Content-Type":     "application/octet-stream",
		"Ttl":              "86400",
		"Urgency":          "high",
	} {
		if got := hdr.Get(k); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
	verifyVAPID(t, hdr.Get("Authorization"), h.keys, h.device.Endpoint, h.device.Origin)
	if got := decrypt(svc.bodies[0]); !bytes.Equal(got, payload) {
		t.Errorf("payload = %q", got)
	}
	if n := len(svc.bodies[0]); n != recordSize {
		t.Errorf("body is %d bytes, want %d: every push the same size", n, recordSize)
	}
}

// An endpoint that isn't a push service is never contacted, whatever the
// database says.
func TestSendRefusedEndpoint(t *testing.T) {
	t.Parallel()
	svc := &fakePushService{}
	h, _, _ := newSendHarness(t, svc)
	h.sender.check = CheckEndpoint
	if err := h.sender.Send(context.Background(), h.device, h.keys, []byte("x")); !errors.Is(err, ErrEndpointRefused) {
		t.Fatalf("err = %v, want ErrEndpointRefused", err)
	}
	if svc.calls() != 0 {
		t.Fatal("contacted a refused endpoint")
	}
	if NewSender(nil).check == nil {
		t.Fatal("a new sender doesn't check endpoints")
	}
}

func TestSendPayloadLimits(t *testing.T) {
	t.Parallel()
	svc := &fakePushService{}
	h, _, decrypt := newSendHarness(t, svc)
	full := bytes.Repeat([]byte("x"), MaxPayload)
	if err := h.sender.Send(context.Background(), h.device, h.keys, full); err != nil {
		t.Fatalf("largest payload: %v", err)
	}
	if got := decrypt(svc.bodies[0]); !bytes.Equal(got, full) {
		t.Fatal("largest payload changed in transit")
	}
	if err := h.sender.Send(context.Background(), h.device, h.keys, append(full, 'x')); !errors.Is(err, ErrPayloadTooLarge) {
		t.Fatalf("err = %v, want ErrPayloadTooLarge", err)
	}
	if svc.calls() != 1 {
		t.Fatalf("calls = %d, want only the one that fits", svc.calls())
	}
}

// One payload goes to several devices at once, so sending must not write
// into it, not even past its length.
func TestSendLeavesPayloadAlone(t *testing.T) {
	t.Parallel()
	svc := &fakePushService{}
	h, _, _ := newSendHarness(t, svc)
	buf := bytes.Repeat([]byte{0xAA}, 2048)
	payload := buf[:16]
	copy(payload, "hello, push test")
	if err := h.sender.Send(context.Background(), h.device, h.keys, payload); err != nil {
		t.Fatal(err)
	}
	if string(buf[:16]) != "hello, push test" || !bytes.Equal(buf[16:], bytes.Repeat([]byte{0xAA}, 2048-16)) {
		t.Fatal("Send wrote into the payload's backing array")
	}
}

func TestSendStatuses(t *testing.T) {
	t.Parallel()
	tests := []struct {
		status int
		want   error // nil for success; errGeneric for any other error
		calls  int
	}{
		{http.StatusCreated, nil, 1},
		{http.StatusOK, nil, 1},
		{http.StatusAccepted, nil, 1},
		{http.StatusNotFound, ErrGone, 1},
		{http.StatusGone, ErrGone, 1},
		{http.StatusBadRequest, errGeneric, 1},
		{http.StatusUnauthorized, errGeneric, 1},
		{http.StatusForbidden, errGeneric, 1},
		{http.StatusRequestEntityTooLarge, errGeneric, 1},
		{http.StatusFound, errGeneric, 1},
		{http.StatusTooManyRequests, errGeneric, 3},
		{http.StatusInternalServerError, errGeneric, 3},
		{http.StatusServiceUnavailable, errGeneric, 3},
	}
	for _, tt := range tests {
		t.Run(http.StatusText(tt.status), func(t *testing.T) {
			svc := &fakePushService{statuses: []int{tt.status}}
			if tt.status == http.StatusFound {
				svc.extra = http.Header{"Location": {"/elsewhere"}}
			}
			h, _, _ := newSendHarness(t, svc)
			err := h.sender.Send(context.Background(), h.device, h.keys, []byte("x"))
			switch {
			case tt.want == nil && err != nil:
				t.Fatalf("err = %v", err)
			case tt.want == errGeneric && (err == nil || errors.Is(err, ErrGone)):
				t.Fatalf("err = %v, want a plain error", err)
			case tt.want == ErrGone && !errors.Is(err, ErrGone):
				t.Fatalf("err = %v, want ErrGone", err)
			}
			if svc.calls() != tt.calls {
				t.Fatalf("calls = %d, want %d", svc.calls(), tt.calls)
			}
			if err != nil && strings.Contains(err.Error(), devicePath) {
				t.Fatalf("error names the endpoint path: %v", err)
			}
			if strings.Contains(h.logs.String(), devicePath) {
				t.Fatalf("log names the endpoint path: %s", h.logs)
			}
		})
	}
}

var errGeneric = errors.New("any error")

func TestSendRetry(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		statuses   []int
		retryAfter string
		wantSleeps []time.Duration
		wantErr    bool
	}{
		{"backoff then success", []int{503, 500, 201}, "", []time.Duration{time.Second, 4 * time.Second}, false},
		{"one retry", []int{429, 201}, "", []time.Duration{time.Second}, false},
		{"exhausted", []int{503}, "", []time.Duration{time.Second, 4 * time.Second}, true},
		{"retry-after seconds", []int{429, 429, 201}, "7", []time.Duration{7 * time.Second, 7 * time.Second}, false},
		{"retry-after capped", []int{429, 201}, "3600", []time.Duration{30 * time.Second}, false},
		{"retry-after date", []int{503, 201}, time.Unix(1_800_000_010, 0).UTC().Format(http.TimeFormat), []time.Duration{10 * time.Second}, false},
		{"retry-after junk", []int{503, 201}, "soon", []time.Duration{time.Second}, false},
		{"gone after retry", []int{503, 410}, "", []time.Duration{time.Second}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := &fakePushService{statuses: tt.statuses}
			if tt.retryAfter != "" {
				svc.extra = http.Header{"Retry-After": {tt.retryAfter}}
			}
			h, _, _ := newSendHarness(t, svc)
			err := h.sender.Send(context.Background(), h.device, h.keys, []byte("x"))
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v", err)
			}
			if len(h.sleeps) != len(tt.wantSleeps) {
				t.Fatalf("sleeps = %v, want %v", h.sleeps, tt.wantSleeps)
			}
			for i := range h.sleeps {
				if h.sleeps[i] != tt.wantSleeps[i] {
					t.Fatalf("sleeps = %v, want %v", h.sleeps, tt.wantSleeps)
				}
			}
			// Every attempt carries a whole body, not a drained reader.
			for i, b := range svc.bodies {
				if len(b) != recordSize {
					t.Fatalf("attempt %d body is %d bytes", i, len(b))
				}
			}
		})
	}
}

func TestSendCancelledDuringBackoff(t *testing.T) {
	t.Parallel()
	svc := &fakePushService{statuses: []int{503}}
	h, _, _ := newSendHarness(t, svc)
	ctx, cancel := context.WithCancel(context.Background())
	h.sender.sleep = func(context.Context, time.Duration) error {
		cancel()
		return context.Canceled
	}
	if err := h.sender.Send(ctx, h.device, h.keys, []byte("x")); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	if svc.calls() != 1 {
		t.Fatalf("calls = %d", svc.calls())
	}
}

func TestSendRealSleepHonoursContext(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	start := time.Now()
	if err := sleepCtx(ctx, time.Minute); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v", err)
	}
	if time.Since(start) > 5*time.Second {
		t.Fatal("sleep ignored the context")
	}
}

func TestSendTransportErrorHidesPath(t *testing.T) {
	t.Parallel()
	svc := &fakePushService{}
	h, srv, _ := newSendHarness(t, svc)
	srv.Close()
	err := h.sender.Send(context.Background(), h.device, h.keys, []byte("x"))
	if err == nil {
		t.Fatal("no error from a closed server")
	}
	if strings.Contains(err.Error(), devicePath) {
		t.Fatalf("error names the endpoint path: %v", err)
	}
}

func TestSendBadDeviceKeys(t *testing.T) {
	t.Parallel()
	svc := &fakePushService{}
	h, _, _ := newSendHarness(t, svc)
	h.device.Auth = h.device.Auth[:8]
	if err := h.sender.Send(context.Background(), h.device, h.keys, []byte("x")); !errors.Is(err, ErrKeyLength) {
		t.Fatalf("err = %v", err)
	}
	if svc.calls() != 0 {
		t.Fatal("posted with bad keys")
	}
}

func TestSenderClient(t *testing.T) {
	t.Parallel()
	s := NewSender(nil)
	if s.client.Timeout != 10*time.Second {
		t.Fatalf("timeout = %v", s.client.Timeout)
	}
	if s.client.CheckRedirect == nil || !errors.Is(s.client.CheckRedirect(nil, nil), http.ErrUseLastResponse) {
		t.Fatal("redirects are followed")
	}
}
