package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/imapio/imapio/backend/internal/imap"
	"github.com/imapio/imapio/backend/internal/imap/imaptest"
	"github.com/imapio/imapio/backend/internal/imap/pool"
)

// sendWithOrigin is a send body whose origin has the given action.
func sendWithOrigin(action string) string {
	return `{"from":"alice@example.com","to":["bob@example.org"],"subject":"Re: Lunch","textBody":"Yes",` +
		`"origin":{"folder":"INBOX","uid":42,"uidValidity":7,"action":"` + action + `"}}`
}

// markingEngine is a serverFilingEngine whose SetFlags records its calls
// and answers setErr, whose folders keep permanent, and whose INBOX (UIDVALIDITY 7) holds
// uid 42 with the flags SetFlags added.
func markingEngine(permanent []string, setErr error) (*fakeEngine, *int) {
	calls := 0
	var flags []string
	engine := serverFilingEngine()
	engine.UIDValidity = 7
	engine.PermanentFlagsFunc = func(string) ([]string, error) { return permanent, nil }
	engine.SetFlagsFunc = func(_ string, _ uint32, add, _ []string) error {
		calls++
		if setErr == nil {
			flags = append(flags, add...)
		}
		return setErr
	}
	engine.FetchMessagesByUIDFunc = func(string, []uint32, bool) ([]imap.MessageSummary, error) {
		return []imap.MessageSummary{{UID: 42, Flags: flags}}, nil
	}
	return engine, &calls
}

// TestSendMessage_Origin covers specs/018 tasks.md T003: the original of a
// reply or forward is marked after delivery, best effort.
func TestSendMessage_Origin(t *testing.T) {
	const send = "/api/v1/accounts/acct1/messages"
	withWildcard := []string{`\Seen`, `\Answered`, `\*`}

	t.Run("reply marks \\Answered with the origin's identity", func(t *testing.T) {
		engine, calls := markingEngine(nil, nil)
		engine.PermanentFlagsFunc = nil // a call panics: system flags need no check
		rec := doDraftRequest(t, sendHandler(acceptingSender(), fixedImapResolver(engine)), http.MethodPost, send, sendWithOrigin("reply"))

		got := decodeBody(t, rec)
		if rec.Code != http.StatusOK || got["originMarked"] != true {
			t.Fatalf("status %d body %v, want 200 originMarked=true", rec.Code, got)
		}
		if *calls != 1 || engine.gotFolder != "INBOX" || engine.gotUID != 42 || engine.gotUIDValidity != 7 {
			t.Fatalf("SetFlags calls=%d folder=%q uid=%d uidValidity=%d, want 1 INBOX 42 7", *calls, engine.gotFolder, engine.gotUID, engine.gotUIDValidity)
		}
		if !slices.Equal(engine.gotAdd, []string{`\Answered`}) || len(engine.gotRemove) != 0 {
			t.Fatalf("SetFlags add=%v remove=%v, want [\\Answered] []", engine.gotAdd, engine.gotRemove)
		}
	})

	t.Run("forward marks $Forwarded where keywords are kept", func(t *testing.T) {
		for _, permanent := range [][]string{withWildcard, {`\Seen`, `$Forwarded`}} {
			engine, calls := markingEngine(permanent, nil)
			rec := doDraftRequest(t, sendHandler(acceptingSender(), fixedImapResolver(engine)), http.MethodPost, send, sendWithOrigin("forward"))
			if got := decodeBody(t, rec); rec.Code != http.StatusOK || got["originMarked"] != true {
				t.Fatalf("permanent %v: status %d body %v, want 200 originMarked=true", permanent, rec.Code, got)
			}
			if *calls != 1 || !slices.Equal(engine.gotAdd, []string{"$Forwarded"}) {
				t.Fatalf("permanent %v: SetFlags calls=%d add=%v, want 1 [$Forwarded]", permanent, *calls, engine.gotAdd)
			}
		}
	})

	t.Run("keyword not kept: not marked, send 200", func(t *testing.T) {
		engine, calls := markingEngine([]string{`\Seen`, `\Answered`}, nil)
		rec := doDraftRequest(t, sendHandler(acceptingSender(), fixedImapResolver(engine)), http.MethodPost, send, sendWithOrigin("forward"))
		if got := decodeBody(t, rec); rec.Code != http.StatusOK || got["originMarked"] != false {
			t.Fatalf("status %d body %v, want 200 originMarked=false", rec.Code, got)
		}
		if *calls != 0 {
			t.Fatalf("SetFlags called %d times, want 0", *calls)
		}
	})

	t.Run("empty PERMANENTFLAGS, keyword kept: marked", func(t *testing.T) {
		engine, calls := markingEngine(nil, nil)
		rec := doDraftRequest(t, sendHandler(acceptingSender(), fixedImapResolver(engine)), http.MethodPost, send, sendWithOrigin("forward"))
		if got := decodeBody(t, rec); rec.Code != http.StatusOK || got["originMarked"] != true || *calls != 1 {
			t.Fatalf("status %d body %v SetFlags calls %d, want 200 originMarked=true after one SetFlags", rec.Code, got, *calls)
		}
	})

	t.Run("empty PERMANENTFLAGS, keyword not kept: read-back false", func(t *testing.T) {
		engine, calls := markingEngine(nil, nil)
		engine.FetchMessagesByUIDFunc = func(string, []uint32, bool) ([]imap.MessageSummary, error) {
			return []imap.MessageSummary{{UID: 42, Flags: []string{`\Seen`}}}, nil
		}
		rec := doDraftRequest(t, sendHandler(acceptingSender(), fixedImapResolver(engine)), http.MethodPost, send, sendWithOrigin("forward"))
		if got := decodeBody(t, rec); rec.Code != http.StatusOK || got["originMarked"] != false || *calls != 1 {
			t.Fatalf("status %d body %v SetFlags calls %d, want 200 originMarked=false after one SetFlags", rec.Code, got, *calls)
		}
	})

	failures := []struct {
		name string
		err  error
	}{
		{"uidValidity mismatch", &imap.ErrUIDValidityChanged{Folder: "INBOX", Want: 7, Got: 8}},
		{"message gone", &imap.ErrNotFound{Folder: "INBOX"}},
		{"server error", errors.New("imap: set flags: NO STORE refused")},
	}
	for _, f := range failures {
		t.Run(f.name+": not marked, send 200", func(t *testing.T) {
			engine, _ := markingEngine(withWildcard, f.err)
			rec := doDraftRequest(t, sendHandler(acceptingSender(), fixedImapResolver(engine)), http.MethodPost, send, sendWithOrigin("reply"))
			got := decodeBody(t, rec)
			if rec.Code != http.StatusOK || got["originMarked"] != false || got["messageId"] == "" {
				t.Fatalf("status %d body %v, want 200 with messageId and originMarked=false", rec.Code, got)
			}
		})
	}

	t.Run("message gone (STORE succeeds, nothing to read back): not marked", func(t *testing.T) {
		engine, calls := markingEngine(withWildcard, nil)
		engine.FetchMessagesByUIDFunc = func(string, []uint32, bool) ([]imap.MessageSummary, error) { return nil, nil }
		rec := doDraftRequest(t, sendHandler(acceptingSender(), fixedImapResolver(engine)), http.MethodPost, send, sendWithOrigin("reply"))
		if got := decodeBody(t, rec); rec.Code != http.StatusOK || got["originMarked"] != false || *calls != 1 {
			t.Fatalf("status %d body %v SetFlags calls %d, want 200 originMarked=false after one SetFlags", rec.Code, got, *calls)
		}
	})

	t.Run("permanent flags fail: not marked, send 200", func(t *testing.T) {
		engine, calls := markingEngine(nil, nil)
		engine.PermanentFlagsFunc = func(string) ([]string, error) { return nil, &imap.ErrNotFound{Folder: "INBOX"} }
		rec := doDraftRequest(t, sendHandler(acceptingSender(), fixedImapResolver(engine)), http.MethodPost, send, sendWithOrigin("forward"))
		if got := decodeBody(t, rec); rec.Code != http.StatusOK || got["originMarked"] != false || *calls != 0 {
			t.Fatalf("status %d body %v SetFlags calls %d, want 200 originMarked=false, no SetFlags", rec.Code, got, *calls)
		}
	})

	t.Run("IMAP unavailable after send: not marked, send 200", func(t *testing.T) {
		resolve := func(context.Context, string) (imap.Engine, error) {
			return nil, &imap.ErrUnavailable{Err: errors.New("dial tcp: connection refused")}
		}
		rec := doDraftRequest(t, sendHandler(acceptingSender(), resolve), http.MethodPost, send, sendWithOrigin("reply"))
		if got := decodeBody(t, rec); rec.Code != http.StatusOK || got["originMarked"] != false {
			t.Fatalf("status %d body %v, want 200 originMarked=false", rec.Code, got)
		}
	})

	t.Run("send fails: nothing marked", func(t *testing.T) {
		resolve := func(context.Context, string) (imap.Engine, error) {
			t.Fatal("IMAP resolved after a rejected send")
			return nil, nil
		}
		rec := doDraftRequest(t, sendHandler(rejectingSender(), resolve), http.MethodPost, send, sendWithOrigin("reply"))
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422", rec.Code)
		}
		if _, present := decodeBody(t, rec)["originMarked"]; present {
			t.Fatal("originMarked present on a failed send")
		}
	})

	t.Run("no origin: originMarked absent, no flag call", func(t *testing.T) {
		engine := serverFilingEngine() // SetFlagsFunc unset: a call panics
		rec := doDraftRequest(t, sendHandler(acceptingSender(), fixedImapResolver(engine)), http.MethodPost, send, sendWithBccJSON)
		got := decodeBody(t, rec)
		if _, present := got["originMarked"]; rec.Code != http.StatusOK || present {
			t.Fatalf("status %d body %v, want 200 without originMarked", rec.Code, got)
		}
	})

	invalid := []struct{ name, origin string }{
		{"unknown action", `{"folder":"INBOX","uid":42,"uidValidity":7,"action":"archive"}`},
		{"missing action", `{"folder":"INBOX","uid":42,"uidValidity":7}`},
		{"zero uid", `{"folder":"INBOX","uid":0,"uidValidity":7,"action":"reply"}`},
		{"negative uid", `{"folder":"INBOX","uid":-1,"uidValidity":7,"action":"reply"}`},
		{"zero uidValidity", `{"folder":"INBOX","uid":42,"uidValidity":0,"action":"reply"}`},
		{"missing folder", `{"uid":42,"uidValidity":7,"action":"reply"}`},
	}
	for _, tt := range invalid {
		t.Run("invalid origin: "+tt.name, func(t *testing.T) {
			sender := &fakeSender{} // SendFunc unset: a send panics
			body := `{"from":"alice@example.com","to":["bob@example.org"],"textBody":"Yes","origin":` + tt.origin + `}`
			rec := doDraftRequest(t, sendHandler(sender, fixedImapResolver(&fakeEngine{})), http.MethodPost, send, body)
			if got := decodeBody(t, rec); rec.Code != http.StatusBadRequest || got["error"] != "invalid_request" {
				t.Fatalf("status %d body %v, want 400 invalid_request", rec.Code, got)
			}
		})
	}
}

// TestDrafts_RejectOrigin: origin is send only (specs/018
// contracts/reply-forward.md); a draft carrying it is refused before any
// IMAP work.
func TestDrafts_RejectOrigin(t *testing.T) {
	body := sendWithOrigin("reply")
	for _, tc := range []struct{ method, path string }{
		{http.MethodPost, "/api/v1/accounts/acct1/drafts"},
		{http.MethodPut, "/api/v1/accounts/acct1/drafts/812"},
	} {
		t.Run(tc.method, func(t *testing.T) {
			h := NewDraftHandlers(fixedImapResolver(&fakeEngine{}), NewAccountLocks()) // any engine call panics
			rec := doDraftRequest(t, h, tc.method, tc.path, body)
			if got := decodeBody(t, rec); rec.Code != http.StatusBadRequest || got["error"] != "invalid_request" {
				t.Fatalf("status %d body %v, want 400 invalid_request", rec.Code, got)
			}
		})
	}
}

// TestSendMessage_OriginOnServer runs the marking through a pooled session
// against imaptest: the flag lands on the original, a stale uidValidity
// leaves it alone, a listed PERMANENTFLAGS without `\*` gets no
// $Forwarded, and an empty list doesn't block it.
func TestSendMessage_OriginOnServer(t *testing.T) {
	srv := imaptest.NewServer(t, imaptest.WithFolders([]imaptest.Folder{{
		Name: "INBOX", Delimiter: "/", UIDValidity: 7,
		Messages: []imaptest.Message{{UID: 42, Subject: "Lunch", Body: "Lunch?"}},
	}}))
	defer srv.Close()
	resolve, _ := poolResolver(t, srv, pool.Config{})
	h := NewSmtpHandlers(acceptingSender(), fixedConfigResolver(testAccountSMTPConfig), resolve, NewAccountLocks())
	const send = "/api/v1/accounts/acct1/messages"

	flags := func() []string { return srv.MessagesIn("INBOX")[0].Flags }

	stale := strings.Replace(sendWithOrigin("reply"), `"uidValidity":7`, `"uidValidity":8`, 1)
	rec := doDraftRequest(t, h, http.MethodPost, send, stale)
	if got := decodeBody(t, rec); rec.Code != http.StatusOK || got["originMarked"] != false {
		t.Fatalf("stale uidValidity: status %d body %v, want 200 originMarked=false", rec.Code, got)
	}
	if len(flags()) != 0 {
		t.Fatalf("stale uidValidity: flags = %v, want none", flags())
	}

	srv.SetPermanentFlags([]string{`\Seen`, `\Answered`})
	rec = doDraftRequest(t, h, http.MethodPost, send, sendWithOrigin("forward"))
	if got := decodeBody(t, rec); rec.Code != http.StatusOK || got["originMarked"] != false {
		t.Fatalf("forward without \\*: status %d body %v, want 200 originMarked=false", rec.Code, got)
	}
	if len(flags()) != 0 {
		t.Fatalf("forward without \\*: flags = %v, want none", flags())
	}

	rec = doDraftRequest(t, h, http.MethodPost, send, sendWithOrigin("reply"))
	if got := decodeBody(t, rec); rec.Code != http.StatusOK || got["originMarked"] != true {
		t.Fatalf("reply: status %d body %v, want 200 originMarked=true", rec.Code, got)
	}
	if !slices.Contains(flags(), `\Answered`) {
		t.Fatalf("reply: flags = %v, want \\Answered", flags())
	}

	srv.SetPermanentFlags([]string{})
	rec = doDraftRequest(t, h, http.MethodPost, send, sendWithOrigin("forward"))
	if got := decodeBody(t, rec); rec.Code != http.StatusOK || got["originMarked"] != true {
		t.Fatalf("forward, empty PERMANENTFLAGS: status %d body %v, want 200 originMarked=true", rec.Code, got)
	}
	if !slices.Contains(flags(), "$Forwarded") {
		t.Fatalf("forward, empty PERMANENTFLAGS: flags = %v, want $Forwarded", flags())
	}
}
