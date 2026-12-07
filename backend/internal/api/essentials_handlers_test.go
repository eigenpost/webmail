package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/imap"
)

const bulkPath = "/api/v1/accounts/acct1/messages/bulk"

func doImap(t *testing.T, engine *fakeEngine, method, path, body string) (int, string) {
	t.Helper()
	rec := doDraftRequest(t, NewImapHandlers(fixedImapResolver(engine)), method, path, body)
	return rec.Code, strings.TrimSpace(rec.Body.String())
}

// TestBulkSpamAction is docs/api/messages.md#bulk-actions' spam action at the route: the
// destination it resolves, and the result items' shape.
func TestBulkSpamAction(t *testing.T) {
	t.Parallel()
	const oneTarget = `"targets":[{"folder":"INBOX","uid":1,"uidValidity":1}]`
	junk := func(imap.SpecialFolder) (string, error) { return "Spam", nil }
	tests := []struct {
		name     string
		action   string
		resolve  func(imap.SpecialFolder) (string, error)
		result   imap.BulkResult
		wantDest string
		wantSpam bool
		want     string
	}{
		{
			name:     "spam, moved, new UID known",
			action:   "spam",
			resolve:  junk,
			result:   imap.BulkResult{Folder: "INBOX", UID: 1, NewUID: 5, NewUIDKnown: true, NewUIDValidity: 7},
			wantDest: "Spam",
			wantSpam: true,
			want:     `{"results":[{"folder":"INBOX","uid":1,"ok":true,"error":null,"newUid":5,"uidValidity":7,"destFolder":"Spam"}]}`,
		},
		{
			name:     "not spam goes to INBOX with no folder lookup",
			action:   "not_spam",
			result:   imap.BulkResult{Folder: "INBOX", UID: 1, NewUID: 9, NewUIDKnown: true, NewUIDValidity: 1},
			wantDest: "INBOX",
			want:     `{"results":[{"folder":"INBOX","uid":1,"ok":true,"error":null,"newUid":9,"uidValidity":1,"destFolder":"INBOX"}]}`,
		},
		{
			name:     "moved, no COPYUID",
			action:   "spam",
			resolve:  junk,
			result:   imap.BulkResult{Folder: "INBOX", UID: 1},
			wantDest: "Spam",
			wantSpam: true,
			want:     `{"results":[{"folder":"INBOX","uid":1,"ok":true,"error":null,"newUid":null,"destFolder":"Spam"}]}`,
		},
		{
			name:     "stale uidValidity fails the target, not the request",
			action:   "spam",
			resolve:  junk,
			result:   imap.BulkResult{Folder: "INBOX", UID: 1, Err: fmt.Errorf("x: %w", &imap.ErrUIDValidityChanged{})},
			wantDest: "Spam",
			wantSpam: true,
			want:     `{"results":[{"folder":"INBOX","uid":1,"ok":false,"error":"uid_validity_changed: folder changed; reload","newUid":null,"destFolder":"Spam"}]}`,
		},
		{
			name:     "already there: the bare code",
			action:   "not_spam",
			result:   imap.BulkResult{Folder: "INBOX", UID: 1, Err: fmt.Errorf("x: %w", &imap.ErrAlreadyThere{Folder: "INBOX"})},
			wantDest: "INBOX",
			want:     `{"results":[{"folder":"INBOX","uid":1,"ok":false,"error":"already_there","newUid":null,"destFolder":"INBOX"}]}`,
		},
		{
			name:     "any other failure: a fixed message",
			action:   "spam",
			resolve:  junk,
			result:   imap.BulkResult{Folder: "INBOX", UID: 1, Err: &imap.ErrUnavailable{Err: errDialHost}},
			wantDest: "Spam",
			wantSpam: true,
			want:     `{"results":[{"folder":"INBOX","uid":1,"ok":false,"error":"Mail server did not respond","newUid":null,"destFolder":"Spam"}]}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var gotDest string
			var gotSpam bool
			engine := &fakeEngine{
				ResolveSpecialFolderFunc: tt.resolve,
				BulkSpamFunc: func(_ []imap.BulkTarget, spam bool, dest string) []imap.BulkResult {
					gotSpam, gotDest = spam, dest
					return []imap.BulkResult{tt.result}
				},
			}
			status, body := doImap(t, engine, http.MethodPost, bulkPath, `{"action":"`+tt.action+`",`+oneTarget+`}`)
			if status != http.StatusOK {
				t.Fatalf("status = %d; body = %s", status, body)
			}
			if gotDest != tt.wantDest || gotSpam != tt.wantSpam {
				t.Fatalf("BulkSpam(spam %v, dest %q), want (%v, %q)", gotSpam, gotDest, tt.wantSpam, tt.wantDest)
			}
			if tt.resolve != nil && engine.gotSpecialKind != imap.SpecialFolderJunk {
				t.Fatalf("resolved %v, want the junk folder", engine.gotSpecialKind)
			}
			if got, want := canonicalJSON(t, body), canonicalJSON(t, tt.want); got != want {
				t.Fatalf("body =\n%s\nwant\n%s", got, want)
			}
		})
	}
}

func TestBulkSpamAction_JunkFolder(t *testing.T) {
	t.Parallel()
	const body = `{"action":"spam","targets":[{"folder":"INBOX","uid":1,"uidValidity":1}]}`

	t.Run("no junk folder is 422 and nothing moves", func(t *testing.T) {
		engine := &fakeEngine{ResolveSpecialFolderFunc: func(imap.SpecialFolder) (string, error) {
			return "", &imap.ErrUnsupported{Capability: "special-folder:junk"}
		}}
		status, got := doImap(t, engine, http.MethodPost, bulkPath, body)
		if status != http.StatusUnprocessableEntity || !strings.Contains(got, `"no_junk_folder"`) {
			t.Fatalf("status %d body %s, want 422 no_junk_folder", status, got)
		}
	})

	t.Run("a failed lookup isn't no junk folder", func(t *testing.T) {
		engine := &fakeEngine{ResolveSpecialFolderFunc: func(imap.SpecialFolder) (string, error) {
			return "", &imap.ErrUnavailable{Err: errDialHost}
		}}
		status, got := doImap(t, engine, http.MethodPost, bulkPath, body)
		if status != http.StatusBadGateway || !strings.Contains(got, `"imap_unavailable"`) {
			t.Fatalf("status %d body %s, want 502 imap_unavailable", status, got)
		}
		assertNoServerName(t, got)
	})
}

// TestDeleteAllRoute is §3's delete-all at the route.
func TestDeleteAllRoute(t *testing.T) {
	t.Parallel()
	const path = "/api/v1/accounts/acct1/folders/Work/delete-all"

	bad := map[string]string{
		"no uidValidity":   `{"uidNext":5}`,
		"no uidNext":       `{"uidValidity":5}`,
		"zero uidValidity": `{"uidValidity":0,"uidNext":5}`,
		"zero uidNext":     `{"uidValidity":5,"uidNext":0}`,
		"empty":            `{}`,
		"not JSON":         `{`,
	}
	for name, body := range bad {
		t.Run("400/"+name, func(t *testing.T) {
			// DeleteAllFunc unset: a call panics.
			status, got := doImap(t, &fakeEngine{}, http.MethodPost, path, body)
			if status != http.StatusBadRequest || !strings.Contains(got, `"bad_request"`) {
				t.Fatalf("status %d body %s, want 400 bad_request", status, got)
			}
		})
	}

	ok := []struct {
		name   string
		result imap.DeleteAllResult
		want   string
	}{
		{
			name:   "moved, from COPYUID",
			result: imap.DeleteAllResult{Count: 4987, Result: imap.DeleteAllMoved, Moved: &imap.MovedUIDs{Folder: "Trash", UIDValidity: 7, UIDs: []imap.UIDRange{{First: 101, Last: 5087}}}},
			want:   `{"count":4987,"result":"moved","moved":{"folder":"Trash","uidValidity":7,"uids":[[101,5087]]}}`,
		},
		{
			name:   "moved, no COPYUID: no moved",
			result: imap.DeleteAllResult{Count: 2, Result: imap.DeleteAllMoved},
			want:   `{"count":2,"result":"moved"}`,
		},
		{
			name:   "deleted",
			result: imap.DeleteAllResult{Count: 3, Result: imap.DeleteAllDeleted},
			want:   `{"count":3,"result":"deleted"}`,
		},
		{
			name:   "nothing to do",
			result: imap.DeleteAllResult{Result: imap.DeleteAllMoved},
			want:   `{"count":0,"result":"moved"}`,
		},
	}
	for _, tt := range ok {
		t.Run(tt.name, func(t *testing.T) {
			var gotFolder string
			var gotValidity, gotNext uint32
			engine := &fakeEngine{DeleteAllFunc: func(folder string, uidValidity, uidNext uint32) (imap.DeleteAllResult, error) {
				gotFolder, gotValidity, gotNext = folder, uidValidity, uidNext
				return tt.result, nil
			}}
			status, got := doImap(t, engine, http.MethodPost, path, `{"uidValidity":6,"uidNext":42}`)
			if status != http.StatusOK || canonicalJSON(t, got) != canonicalJSON(t, tt.want) {
				t.Fatalf("status %d body %s, want 200 %s", status, got, tt.want)
			}
			if gotFolder != "Work" || gotValidity != 6 || gotNext != 42 {
				t.Fatalf("DeleteAll(%q, %d, %d), want (Work, 6, 42)", gotFolder, gotValidity, gotNext)
			}
		})
	}

	t.Run("409 uid_validity_changed", func(t *testing.T) {
		engine := &fakeEngine{DeleteAllFunc: func(string, uint32, uint32) (imap.DeleteAllResult, error) {
			return imap.DeleteAllResult{}, fmt.Errorf("x: %w", &imap.ErrUIDValidityChanged{})
		}}
		status, got := doImap(t, engine, http.MethodPost, path, `{"uidValidity":6,"uidNext":42}`)
		if status != http.StatusConflict || !strings.Contains(got, `"uid_validity_changed"`) {
			t.Fatalf("status %d body %s", status, got)
		}
	})
}

// TestMoveUIDsRoute is §3's move-uids, Undo of Delete all.
func TestMoveUIDsRoute(t *testing.T) {
	t.Parallel()
	const path = "/api/v1/accounts/acct1/folders/Trash/move-uids"

	ranges := func(n int) string {
		parts := make([]string, n)
		for i := range parts {
			parts[i] = fmt.Sprintf("[%d,%d]", i*2+1, i*2+1)
		}
		return "[" + strings.Join(parts, ",") + "]"
	}
	bad := map[string]string{
		"uidValidity 0":    `{"uidValidity":0,"uids":[[1,2]],"destFolder":"Work"}`,
		"no uidValidity":   `{"uids":[[1,2]],"destFolder":"Work"}`,
		"uids empty":       `{"uidValidity":7,"uids":[],"destFolder":"Work"}`,
		"no uids":          `{"uidValidity":7,"destFolder":"Work"}`,
		"over 1,000":       `{"uidValidity":7,"uids":` + ranges(1001) + `,"destFolder":"Work"}`,
		"a range with 0":   `{"uidValidity":7,"uids":[[0,5]],"destFolder":"Work"}`,
		"first over last":  `{"uidValidity":7,"uids":[[6,5]],"destFolder":"Work"}`,
		"a later bad one":  `{"uidValidity":7,"uids":[[1,2],[6,5]],"destFolder":"Work"}`,
		"destFolder empty": `{"uidValidity":7,"uids":[[1,2]],"destFolder":""}`,
		"no destFolder":    `{"uidValidity":7,"uids":[[1,2]]}`,
		"not JSON":         `{`,
	}
	for name, body := range bad {
		t.Run("400/"+name, func(t *testing.T) {
			status, got := doImap(t, &fakeEngine{}, http.MethodPost, path, body)
			if status != http.StatusBadRequest || !strings.Contains(got, `"bad_request"`) {
				t.Fatalf("status %d body %s, want 400 bad_request", status, got)
			}
		})
	}

	t.Run("204, as asked", func(t *testing.T) {
		var gotFolder, gotDest string
		var gotValidity uint32
		var gotUIDs []imap.UIDRange
		engine := &fakeEngine{MoveUIDsFunc: func(folder string, uidValidity uint32, uids []imap.UIDRange, dest string) error {
			gotFolder, gotValidity, gotUIDs, gotDest = folder, uidValidity, uids, dest
			return nil
		}}
		status, got := doImap(t, engine, http.MethodPost, path, `{"uidValidity":7,"uids":[[101,5087],[6000,6000]],"destFolder":"Work"}`)
		if status != http.StatusNoContent || got != "" {
			t.Fatalf("status %d body %s, want 204", status, got)
		}
		want := []imap.UIDRange{{First: 101, Last: 5087}, {First: 6000, Last: 6000}}
		if gotFolder != "Trash" || gotValidity != 7 || gotDest != "Work" || !reflect.DeepEqual(gotUIDs, want) {
			t.Fatalf("MoveUIDs(%q, %d, %v, %q)", gotFolder, gotValidity, gotUIDs, gotDest)
		}
	})

	t.Run("exactly 1,000 ranges", func(t *testing.T) {
		engine := &fakeEngine{MoveUIDsFunc: func(string, uint32, []imap.UIDRange, string) error { return nil }}
		status, got := doImap(t, engine, http.MethodPost, path, `{"uidValidity":7,"uids":`+ranges(1000)+`,"destFolder":"Work"}`)
		if status != http.StatusNoContent {
			t.Fatalf("status %d body %s", status, got)
		}
	})

	failures := []struct {
		name       string
		err        error
		wantStatus int
		wantCode   string
	}{
		{"stale", fmt.Errorf("x: %w", &imap.ErrUIDValidityChanged{}), 409, "uid_validity_changed"},
		{"destination gone", &imap.ErrNotFound{Folder: "Work", Err: errors.New("NO [TRYCREATE]")}, 404, "not_found"},
	}
	for _, tt := range failures {
		t.Run(tt.name, func(t *testing.T) {
			engine := &fakeEngine{MoveUIDsFunc: func(string, uint32, []imap.UIDRange, string) error { return tt.err }}
			status, got := doImap(t, engine, http.MethodPost, path, `{"uidValidity":7,"uids":[[1,2]],"destFolder":"Work"}`)
			if status != tt.wantStatus || !strings.Contains(got, `"`+tt.wantCode+`"`) {
				t.Fatalf("status %d body %s, want %d %s", status, got, tt.wantStatus, tt.wantCode)
			}
		})
	}
}

// `POST .../trash/empty` is removed (§3).
func TestTrashEmptyRouteIsGone(t *testing.T) {
	t.Parallel()
	status, body := doImap(t, &fakeEngine{}, http.MethodPost, "/api/v1/accounts/acct1/trash/empty", `{}`)
	if status != http.StatusNotFound && status != http.StatusMethodNotAllowed {
		t.Fatalf("status %d body %s, want no such route", status, body)
	}
}

// Each folder gains uidNext, 0 when the server didn't answer it (§4).
func TestListFolders_UIDNext(t *testing.T) {
	t.Parallel()
	engine := &fakeEngine{ListFoldersFunc: func() ([]imap.Folder, error) {
		return []imap.Folder{
			{Name: "INBOX", Delimiter: "/", UIDValidity: 1, UIDNext: 42},
			{Name: "Work", Delimiter: "/", UIDValidity: 2},
		}, nil
	}}
	status, body := doImap(t, engine, http.MethodGet, "/api/v1/accounts/acct1/folders", "")
	if status != http.StatusOK {
		t.Fatalf("status %d body %s", status, body)
	}
	var got struct {
		Folders []map[string]any `json:"folders"`
	}
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatalf("decode %s: %v", body, err)
	}
	if len(got.Folders) != 2 || got.Folders[0]["uidNext"] != float64(42) {
		t.Fatalf("folders = %v, want INBOX with uidNext 42", got.Folders)
	}
	// Present as a number, not left out.
	if v, ok := got.Folders[1]["uidNext"]; !ok || v != float64(0) {
		t.Fatalf("Work's uidNext = %v (present %v), want 0", v, ok)
	}
}
