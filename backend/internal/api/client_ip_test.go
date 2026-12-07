package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/auth"
)

func TestClientIP(t *testing.T) {
	t.Parallel()
	proxies := []netip.Prefix{
		netip.MustParsePrefix("192.0.2.0/28"),       // the reverse proxy
		netip.MustParsePrefix("198.51.100.0/24"),    // an edge in front of it
		netip.MustParsePrefix("2001:db8:ffff::/48"), // an IPv6 proxy
	}
	tests := []struct {
		name    string
		remote  string
		xff     []string // one entry per header line
		trusted []netip.Prefix
		want    string
	}{
		{name: "no proxies trusted, no header", remote: "203.0.113.7:51000", want: "203.0.113.7"},
		{name: "untrusted connection, forged header ignored", remote: "203.0.113.7:51000", xff: []string{"203.0.113.99"}, trusted: proxies, want: "203.0.113.7"},
		{name: "no trustProxy, header ignored", remote: "192.0.2.1:443", xff: []string{"203.0.113.99"}, want: "192.0.2.1"},
		{name: "trusted proxy honoured", remote: "192.0.2.1:443", xff: []string{"203.0.113.7"}, trusted: proxies, want: "203.0.113.7"},
		{name: "client-written entries left of the real one ignored", remote: "192.0.2.1:443", xff: []string{"203.0.113.99, 203.0.113.7"}, trusted: proxies, want: "203.0.113.7"},
		{name: "chained trusted proxies", remote: "192.0.2.1:443", xff: []string{"203.0.113.99, 203.0.113.7, 198.51.100.20"}, trusted: proxies, want: "203.0.113.7"},
		{name: "chain across header lines", remote: "192.0.2.1:443", xff: []string{"203.0.113.99, 203.0.113.7", "198.51.100.20"}, trusted: proxies, want: "203.0.113.7"},
		{name: "every entry trusted, the connection", remote: "192.0.2.1:443", xff: []string{"192.0.2.2, 198.51.100.20"}, trusted: proxies, want: "192.0.2.1"},
		{name: "trusted connection, no header", remote: "192.0.2.1:443", trusted: proxies, want: "192.0.2.1"},
		{name: "address just outside the range", remote: "192.0.2.16:443", xff: []string{"203.0.113.7"}, trusted: proxies, want: "192.0.2.16"},
		{name: "IPv6 client through a trusted proxy", remote: "192.0.2.1:443", xff: []string{"2001:db8::7"}, trusted: proxies, want: "2001:db8::7"},
		{name: "IPv6 connection and proxy", remote: "[2001:db8:ffff::1]:443", xff: []string{"2001:db8::7, 2001:db8:ffff::2"}, trusted: proxies, want: "2001:db8::7"},
		{name: "IPv6 untrusted connection", remote: "[2001:db8::1]:51000", xff: []string{"203.0.113.99"}, trusted: proxies, want: "2001:db8::1"},
		{name: "IPv4-mapped connection is IPv4", remote: "[::ffff:192.0.2.1]:443", xff: []string{"::ffff:203.0.113.7"}, trusted: proxies, want: "203.0.113.7"},
		{name: "entry with a port", remote: "192.0.2.1:443", xff: []string{"203.0.113.7:51000"}, trusted: proxies, want: "203.0.113.7"},
		{name: "IPv6 entry with a port", remote: "192.0.2.1:443", xff: []string{"[2001:db8::7]:51000"}, trusted: proxies, want: "2001:db8::7"},
		{name: "spaces around entries", remote: "192.0.2.1:443", xff: []string{"  203.0.113.7 ,198.51.100.20  "}, trusted: proxies, want: "203.0.113.7"},
		{name: "malformed header, the connection", remote: "192.0.2.1:443", xff: []string{"not-an-ip"}, trusted: proxies, want: "192.0.2.1"},
		{name: "malformed entry right of the client, the connection", remote: "192.0.2.1:443", xff: []string{"203.0.113.7, garbage"}, trusted: proxies, want: "192.0.2.1"},
		{name: "malformed entry left of the client ignored", remote: "192.0.2.1:443", xff: []string{"garbage, 203.0.113.7"}, trusted: proxies, want: "203.0.113.7"},
		{name: "empty header", remote: "192.0.2.1:443", xff: []string{""}, trusted: proxies, want: "192.0.2.1"},
		{name: "unreadable remote address", remote: "somewhere", trusted: proxies, want: "invalid IP"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
			r.RemoteAddr = tt.remote
			for _, v := range tt.xff {
				r.Header.Add("X-Forwarded-For", v)
			}
			if got := ClientIP(r, tt.trusted).String(); got != tt.want {
				t.Fatalf("ClientIP = %s, want %s", got, tt.want)
			}
		})
	}
}

// TestHandleLogin_TooManyAttempts: 429 too_many_attempts with Retry-After in
// whole seconds, rounded up; the client IP from a trusted proxy reaches the
// service.
func TestHandleLogin_TooManyAttempts(t *testing.T) {
	t.Parallel()
	tests := []struct {
		wait time.Duration
		want string
	}{
		{wait: 10 * time.Minute, want: "600"},
		{wait: 1500 * time.Millisecond, want: "2"},
		{wait: time.Millisecond, want: "1"},
	}
	for _, tt := range tests {
		t.Run(tt.want, func(t *testing.T) {
			var gotIP netip.Addr
			svc := &fakeAuthService{
				LoginFunc: func(req auth.LoginRequest) (auth.LoginResult, error) {
					gotIP = req.ClientIP
					return auth.LoginResult{}, &auth.ErrTooManyAttempts{RetryAfter: tt.wait}
				},
			}
			handler := NewAuthHandlers(svc, true, WithTrustedProxies([]netip.Prefix{netip.MustParsePrefix("192.0.2.0/24")}))
			req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(loginRequestJSON()))
			req.RemoteAddr = "192.0.2.1:443"
			req.Header.Set("X-Forwarded-For", "203.0.113.7")
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			wantTooManyResponse(t, rec, tt.want)
			if gotIP != netip.MustParseAddr("203.0.113.7") {
				t.Errorf("ClientIP = %s, want 203.0.113.7", gotIP)
			}
		})
	}
}

func TestHandleCompleteTwoFactorLogin_TooManyAttempts(t *testing.T) {
	t.Parallel()
	var gotIP netip.Addr
	svc := &fakeAuthService{
		CompleteTwoFactorLoginFunc: func(token, code string, ip netip.Addr) (auth.LoginResult, error) {
			gotIP = ip
			return auth.LoginResult{}, &auth.ErrTooManyAttempts{RetryAfter: 90 * time.Second}
		},
	}
	// No trusted proxies: the forged header is ignored.
	handler := NewAuthHandlers(svc, true)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login/2fa", strings.NewReader(`{"pendingLoginToken":"tok","code":"000000"}`))
	req.RemoteAddr = "[2001:db8::1]:51000"
	req.Header.Set("X-Forwarded-For", "203.0.113.7")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	wantTooManyResponse(t, rec, "90")
	if gotIP != netip.MustParseAddr("2001:db8::1") {
		t.Errorf("ClientIP = %s, want 2001:db8::1", gotIP)
	}
}

func wantTooManyResponse(t *testing.T, rec *httptest.ResponseRecorder, retryAfter string) {
	t.Helper()
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429; body = %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Retry-After"); got != retryAfter {
		t.Errorf("Retry-After = %q, want %q", got, retryAfter)
	}
	var body struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if body.Error != "too_many_attempts" {
		t.Errorf("error = %q, want too_many_attempts", body.Error)
	}
	if len(rec.Result().Cookies()) != 0 {
		t.Errorf("cookies set on a refused attempt")
	}
}
