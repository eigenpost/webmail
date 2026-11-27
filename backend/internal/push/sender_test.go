package push

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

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
	authz := hdr.Get("Authorization")
	if !strings.HasPrefix(authz, "vapid t=") || !strings.HasSuffix(authz, ", k="+h.keys.PublicKeyString()) {
		t.Errorf("Authorization = %q", authz)
	}
	if got := decrypt(svc.bodies[0]); !bytes.Equal(got, payload) {
		t.Errorf("payload = %q", got)
	}
}

func TestSendStatuses(t *testing.T) {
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
			// Every attempt carries the same body, not a drained reader.
			for i, b := range svc.bodies {
				if !bytes.Equal(b, svc.bodies[0]) || len(b) == 0 {
					t.Fatalf("attempt %d body differs", i)
				}
			}
		})
	}
}

func TestSendCancelledDuringBackoff(t *testing.T) {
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
	s := NewSender(nil)
	if s.client.Timeout != 10*time.Second {
		t.Fatalf("timeout = %v", s.client.Timeout)
	}
	if s.client.CheckRedirect == nil || !errors.Is(s.client.CheckRedirect(nil, nil), http.ErrUseLastResponse) {
		t.Fatal("redirects are followed")
	}
}
