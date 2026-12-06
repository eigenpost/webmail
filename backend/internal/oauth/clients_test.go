package oauth

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/discovery"
)

// docServer serves a client metadata document over TLS; body builds it from the document's own
// address. hits counts fetches.
func docServer(t *testing.T, body func(self string) string) (srv *httptest.Server, id string, hits *atomic.Int32) {
	t.Helper()
	hits = &atomic.Int32{}
	srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		if _, err := fmt.Fprint(w, body("https://"+r.Host+r.URL.Path)); err != nil {
			t.Errorf("serve document: %v", err)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, srv.URL + "/client.json", hits
}

// testDocuments trusts srv's certificate and dials it directly. Only the guard tests use the
// real dial rules.
func testDocuments(srv *httptest.Server, now func() time.Time) *documents {
	d := newDocuments((&net.Dialer{}).DialContext, now)
	d.http.Transport = srv.Client().Transport
	return d
}

func goodDocument(self string) string {
	return `{"client_id":"` + self + `","client_name":"Example Assistant","redirect_uris":["https://assistant.example.org/callback"]}`
}

func TestDocumentFetched(t *testing.T) {
	srv, id, hits := docServer(t, goodDocument)
	c := &clock{t: time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)}
	d := testDocuments(srv, c.now)
	got, err := d.get(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != id || got.Name != "Example Assistant" || !got.Document || len(got.RedirectURIs) != 1 {
		t.Fatalf("client %+v", got)
	}
	if _, err := d.get(context.Background(), id); err != nil || hits.Load() != 1 {
		t.Fatalf("second get: %v, %d fetches", err, hits.Load())
	}
	c.advance(documentTTL)
	if _, err := d.get(context.Background(), id); err != nil || hits.Load() != 2 {
		t.Fatalf("after an hour: %v, %d fetches", err, hits.Load())
	}
}

func TestDocumentRefused(t *testing.T) {
	for name, body := range map[string]func(string) string{
		"client_id not its address": func(string) string {
			return goodDocument("https://other.example.net/client.json")
		},
		"no redirect URIs": func(self string) string {
			return `{"client_id":"` + self + `","client_name":"A","redirect_uris":[]}`
		},
		"no name": func(self string) string {
			return `{"client_id":"` + self + `","redirect_uris":["https://a.example.org/cb"]}`
		},
		"http redirect URI": func(self string) string {
			return `{"client_id":"` + self + `","client_name":"A","redirect_uris":["http://a.example.org/cb"]}`
		},
		"not JSON": func(string) string { return "<html></html>" },
		"over 64 KB": func(self string) string {
			return `{"client_id":"` + self + `","client_name":"A","redirect_uris":["https://a.example.org/cb"],"pad":"` +
				strings.Repeat("x", maxDocumentBytes) + `"}`
		},
	} {
		srv, id, hits := docServer(t, body)
		c := &clock{t: time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)}
		d := testDocuments(srv, c.now)
		if _, err := d.get(context.Background(), id); !errors.Is(err, ErrClientNotFound) {
			t.Errorf("%s: %v", name, err)
		}
		// A failure is kept a minute, then tried again.
		if _, err := d.get(context.Background(), id); !errors.Is(err, ErrClientNotFound) || hits.Load() != 1 {
			t.Errorf("%s: second get %v after %d fetches", name, err, hits.Load())
		}
		c.advance(documentFailedTTL)
		if _, err := d.get(context.Background(), id); !errors.Is(err, ErrClientNotFound) || hits.Load() != 2 {
			t.Errorf("%s: after a minute %v after %d fetches", name, err, hits.Load())
		}
	}
}

func TestDocumentRedirectNotFollowed(t *testing.T) {
	hits := &atomic.Int32{}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		http.Redirect(w, r, "/elsewhere.json", http.StatusFound)
	}))
	t.Cleanup(srv.Close)
	d := testDocuments(srv, time.Now)
	if _, err := d.get(context.Background(), srv.URL+"/client.json"); !errors.Is(err, ErrClientNotFound) || hits.Load() != 1 {
		t.Fatalf("%v after %d requests", err, hits.Load())
	}
}

func TestDocumentURLRules(t *testing.T) {
	for id, ok := range map[string]bool{
		"https://assistant.example.org/client.json":       true,
		"https://assistant.example.org":                   false,
		"https://alice@assistant.example.org/client.json": false,
		"https://assistant.example.org/client.json#x":     false,
		"http://assistant.example.org/client.json":        false,
	} {
		if err := checkDocumentURL(id); (err == nil) != ok {
			t.Errorf("checkDocumentURL(%q) = %v, want ok %v", id, err, ok)
		}
	}
}

// stubResolver answers every name with fixed addresses.
type stubResolver []netip.Addr

func (s stubResolver) LookupNetIP(context.Context, string, string) ([]netip.Addr, error) {
	return s, nil
}

func TestDocumentFetchRefusesPrivateAddresses(t *testing.T) {
	for _, addr := range []string{"127.0.0.1", "10.0.0.5", "192.168.1.10", "169.254.169.254", "::1", "fd00::1"} {
		d := newDocuments(discovery.NewSafeDialer(stubResolver{netip.MustParseAddr(addr)}).DialContext, time.Now)
		_, err := d.get(context.Background(), "https://assistant.example.org/client.json")
		if !errors.Is(err, ErrClientNotFound) || !errors.Is(err, discovery.ErrBlockedAddress) {
			t.Errorf("%s: %v, want a blocked address", addr, err)
		}
	}
}

func TestDefaultDialRefusesLoopback(t *testing.T) {
	_, id, hits := docServer(t, goodDocument)
	h := newHarness(t, "")
	_, err := h.s.docs.get(context.Background(), id)
	if !errors.Is(err, discovery.ErrBlockedAddress) || hits.Load() != 0 {
		t.Fatalf("%v after %d fetches", err, hits.Load())
	}
}

func TestAuthorizeWithDocumentClient(t *testing.T) {
	srv, id, _ := docServer(t, goodDocument)
	h := newHarness(t, "")
	h.s.docs = testDocuments(srv, h.clock.now)
	rid := h.requestID(authorizeQuery(id, clientRedir))
	w := h.do(h.consent, h.asAlice(httptest.NewRequest(http.MethodGet, "/api/v1/oauth/requests/"+rid, nil)))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"uri":"`+id+`"`) {
		t.Fatalf("consent request: %d %s", w.Code, w.Body)
	}
	if w := h.authorize(authorizeQuery(id, "https://elsewhere.example.net/callback")); w.Code != http.StatusBadRequest {
		t.Errorf("unlisted redirect: %d", w.Code)
	}
}
