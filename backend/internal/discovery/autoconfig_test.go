package discovery

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/config"
)

const acDoc = `<?xml version="1.0"?>
<clientConfig version="1.1">
  <emailProvider id="example.com">
    <domain>example.com</domain>
    <incomingServer type="pop3">
      <hostname>pop.example.com</hostname><port>995</port><socketType>SSL</socketType>
      <username>%EMAILADDRESS%</username>
    </incomingServer>
    <incomingServer type="imap">
      <hostname>plain.example.com</hostname><port>143</port><socketType>plain</socketType>
      <username>%EMAILADDRESS%</username>
    </incomingServer>
    <incomingServer type="imap">
      <hostname>IMAP.Example.com.</hostname><port>993</port><socketType>SSL</socketType>
      <username>%EMAILLOCALPART%</username>
    </incomingServer>
    <incomingServer type="imap">
      <hostname>imap2.example.com</hostname><port>143</port><socketType>STARTTLS</socketType>
      <username>%EMAILADDRESS%</username>
    </incomingServer>
    <outgoingServer type="smtp">
      <hostname>smtp.example.com</hostname><port>587</port><socketType>STARTTLS</socketType>
      <username>%EMAILADDRESS%</username>
    </outgoingServer>
    <outgoingServer type="smtp">
      <hostname>smtp.example.com</hostname><port>25</port><socketType>plain</socketType>
    </outgoingServer>
  </emailProvider>
</clientConfig>`

func TestParseAutoconfig(t *testing.T) {
	imapC, smtpC, err := parseAutoconfig([]byte(acDoc))
	if err != nil {
		t.Fatal(err)
	}
	wantIMAP := []candidate{
		{endpoint: ep("imap.example.com", 993, config.TLS), username: config.UsernameLocalPart},
		{endpoint: ep("imap2.example.com", 143, config.StartTLS), username: config.UsernameEmail},
	}
	wantSMTP := []candidate{
		{endpoint: ep("smtp.example.com", 587, config.StartTLS), username: config.UsernameEmail},
	}
	if !equalCands(imapC, wantIMAP) {
		t.Errorf("imap = %+v, want %+v", imapC, wantIMAP)
	}
	if !equalCands(smtpC, wantSMTP) {
		t.Errorf("smtp = %+v, want %+v", smtpC, wantSMTP)
	}
}

func TestParseAutoconfigRejects(t *testing.T) {
	cases := []struct {
		name    string
		doc     string
		wantErr bool
	}{
		{"not xml", "this is not xml", true},
		{"truncated", `<clientConfig><emailProvider><incomingServer type="imap">`, true},
		{"wrong root", `<html><body>hello</body></html>`, true},
		{"empty", ``, true},
		{"bad port", `<clientConfig><emailProvider><incomingServer type="imap"><hostname>imap.example.com</hostname><port>99999</port><socketType>SSL</socketType></incomingServer></emailProvider></clientConfig>`, false},
		{"bad host", `<clientConfig><emailProvider><incomingServer type="imap"><hostname>imap.example.com/x</hostname><port>993</port><socketType>SSL</socketType></incomingServer></emailProvider></clientConfig>`, false},
		{"plain only", `<clientConfig><emailProvider><incomingServer type="imap"><hostname>imap.example.com</hostname><port>143</port><socketType>plain</socketType></incomingServer></emailProvider></clientConfig>`, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			imapC, smtpC, err := parseAutoconfig([]byte(tc.doc))
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tc.wantErr)
			}
			if len(imapC)+len(smtpC) != 0 {
				t.Fatalf("got candidates %+v %+v", imapC, smtpC)
			}
		})
	}
}

func equalCands(a, b []candidate) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestAutoconfigURLs(t *testing.T) {
	got := autoconfigURLs("alice+x@example.com", "example.com")
	want := []string{
		"https://autoconfig.example.com/mail/config-v1.1.xml?emailaddress=alice%2Bx%40example.com",
		"https://example.com/.well-known/autoconfig/mail/config-v1.1.xml",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("urls = %q, want %q", got, want)
	}
}

// testFetcher points every dial at srv (its certificate covers example.com
// and *.example.com) and trusts its certificate.
func testFetcher(srv *httptest.Server) *httpFetcher {
	addr := srv.Listener.Addr().String()
	dial := func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	}
	tr, ok := srv.Client().Transport.(*http.Transport)
	if !ok {
		panic("httptest client transport is not *http.Transport")
	}
	return newHTTPFetcher(dial, &tls.Config{RootCAs: tr.TLSClientConfig.RootCAs})
}

func TestFetchNoRedirects(t *testing.T) {
	var followed atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/autoconfig/mail/config-v1.1.xml", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://example.com/elsewhere", http.StatusFound)
	})
	mux.HandleFunc("/elsewhere", func(w http.ResponseWriter, _ *http.Request) {
		followed.Add(1)
		if _, err := w.Write([]byte(acDoc)); err != nil {
			t.Errorf("write: %v", err)
		}
	})
	srv := httptest.NewTLSServer(mux)
	defer srv.Close()

	_, err := testFetcher(srv).Fetch(context.Background(), "https://example.com/.well-known/autoconfig/mail/config-v1.1.xml")
	if err == nil || !strings.Contains(err.Error(), "status 302") {
		t.Fatalf("err = %v, want status 302", err)
	}
	if n := followed.Load(); n != 0 {
		t.Fatalf("redirect followed %d times", n)
	}
}

func TestFetchBodyCap(t *testing.T) {
	cases := []struct {
		name    string
		size    int
		wantErr error
	}{
		{"at cap", maxAutoconfigBody, nil},
		{"over cap", maxAutoconfigBody + 1, errTooLarge},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if _, err := w.Write([]byte(strings.Repeat("x", tc.size))); err != nil {
					t.Errorf("write: %v", err)
				}
			}))
			defer srv.Close()
			body, err := testFetcher(srv).Fetch(context.Background(), "https://autoconfig.example.com/mail/config-v1.1.xml")
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if tc.wantErr == nil && len(body) != tc.size {
				t.Fatalf("body = %d bytes, want %d", len(body), tc.size)
			}
		})
	}
}

func TestFetchRefusesNonHTTPS(t *testing.T) {
	f := newHTTPFetcher(NewSafeDialer(newFakeDNS()).DialContext, nil)
	if _, err := f.Fetch(context.Background(), "http://example.com/x"); err == nil {
		t.Fatal("plain http fetch was allowed")
	}
}

// The real fetcher dials through the guard: an autoconfig host that
// resolves to loopback is never contacted.
func TestFetchThroughGuardRefusesLoopback(t *testing.T) {
	dns := newFakeDNS().host("autoconfig.example.com", "127.0.0.1")
	f := newHTTPFetcher(NewSafeDialer(dns).DialContext, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, err := f.Fetch(ctx, "https://autoconfig.example.com/mail/config-v1.1.xml?emailaddress=alice%40example.com")
	if !errors.Is(err, ErrBlockedAddress) {
		t.Fatalf("err = %v, want ErrBlockedAddress", err)
	}
}
