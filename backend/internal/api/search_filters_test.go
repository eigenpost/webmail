package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/imap"
)

// searchWithFilters sends GET .../search?folder=INBOX&<query> to a fake
// engine and returns the response and the engine.
func searchWithFilters(t *testing.T, query string, skipped []imap.SearchFilter) (*httptest.ResponseRecorder, *fakeEngine) {
	t.Helper()
	engine := &fakeEngine{
		SearchFunc: func(string, imap.SearchQuery) ([]imap.SearchResult, error) {
			return []imap.SearchResult{}, nil
		},
		SearchSkipped: skipped,
	}
	handler := NewImapHandlers(fixedImapResolver(engine))
	req := httptest.NewRequest(http.MethodGet, "/api/v1/accounts/acct1/search?folder=INBOX&"+query, nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec, engine
}

func utcDay(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 0, 0, 0, 0, time.UTC) }

func TestSearch_FilterParams(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("é", 200) // characters, not bytes, are counted
	tests := []struct {
		name        string
		query       string
		wantKeyword string
		want        imap.SearchFilters
	}{
		{name: "unread alone", query: "unread=1", want: imap.SearchFilters{Unread: true}},
		{name: "flagged and attachments", query: "flagged=1&attachments=1", want: imap.SearchFilters{Flagged: true, Attachments: true}},
		{name: "from and a range", query: "from=alice&since=2026-11-20&until=2026-11-27", want: imap.SearchFilters{From: "alice", Since: utcDay(2026, 11, 20), Until: utcDay(2026, 11, 27)}},
		{name: "one day", query: "since=2026-11-27&until=2026-11-27", want: imap.SearchFilters{Since: utcDay(2026, 11, 27), Until: utcDay(2026, 11, 27)}},
		{name: "to", query: "to=bob%40example.com", want: imap.SearchFilters{To: "bob@example.com"}},
		{name: "longest text", query: "from=" + long, want: imap.SearchFilters{From: long}},
		{name: "larger with words", query: "larger=5&q=invoice", wantKeyword: "invoice", want: imap.SearchFilters{LargerBytes: 5 << 20}},
		{name: "larger bounds", query: "larger=1000&unread=1", want: imap.SearchFilters{LargerBytes: 1000 << 20, Unread: true}},
		{name: "only 1 turns a toggle on", query: "q=x&unread=0&flagged=true&attachments=yes", wantKeyword: "x"},
		{name: "empty values are absent", query: "q=x&from=&to=&since=&until=&larger=", wantKeyword: "x"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec, engine := searchWithFilters(t, tt.query, nil)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200; body = %s", rec.Code, rec.Body.String())
			}
			if got := engine.gotSearchQuery; got.Filters != tt.want || got.Keyword != tt.wantKeyword {
				t.Errorf("query = %+v, want keyword %q filters %+v", got, tt.wantKeyword, tt.want)
			}
			if strings.Contains(rec.Body.String(), "skipped") {
				t.Errorf("body = %s, want no skipped", rec.Body.String())
			}
		})
	}
}

func TestSearch_FilterParamErrors(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		query     string
		wantField string
	}{
		{name: "neither words nor filter", query: "unread=0"},
		{name: "malformed since", query: "since=2026-13-01", wantField: "since"},
		{name: "impossible until", query: "until=2026-02-30", wantField: "until"},
		{name: "date in another format", query: "since=27-Nov-2026", wantField: "since"},
		{name: "since after until", query: "since=2026-11-28&until=2026-11-27", wantField: "until"},
		{name: "larger zero", query: "larger=0", wantField: "larger"},
		{name: "larger too big", query: "larger=1001", wantField: "larger"},
		{name: "larger not whole", query: "larger=1.5", wantField: "larger"},
		{name: "larger signed", query: "larger=-5", wantField: "larger"},
		{name: "from too long", query: "from=" + strings.Repeat("a", 201), wantField: "from"},
		{name: "to with a control character", query: "to=bob%0D%0AX", wantField: "to"},
		{name: "from with a tab", query: "from=a%09b", wantField: "from"},
		{name: "from not UTF-8", query: "from=%FF", wantField: "from"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec, engine := searchWithFilters(t, tt.query, nil)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400; body = %s", rec.Code, rec.Body.String())
			}
			var body struct {
				Error string `json:"error"`
				Field string `json:"field"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
			}
			if body.Error != "bad_request" || body.Field != tt.wantField {
				t.Errorf("body = %+v, want bad_request with field %q", body, tt.wantField)
			}
			if engine.gotFolder != "" {
				t.Errorf("Engine.Search was called; want the request refused first")
			}
		})
	}
}

func TestSearch_SkippedFilters(t *testing.T) {
	t.Parallel()
	rec, _ := searchWithFilters(t, "unread=1&from=Alice+Example", []imap.SearchFilter{imap.SearchFilterFrom})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body = %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Results []any    `json:"results"`
		Skipped []string `json:"skipped"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if len(body.Skipped) != 1 || body.Skipped[0] != "from" {
		t.Errorf("skipped = %v, want [from]", body.Skipped)
	}
	if body.Results == nil {
		t.Errorf("results = nil, want an empty array")
	}
}
