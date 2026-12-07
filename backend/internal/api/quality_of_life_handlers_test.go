package api

import (
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/imap"
)

// TestMarkAllReadRoute: the folder's uidValidity and uidNext go to the engine, and
// the UIDs it marked come back for Undo.
func TestMarkAllReadRoute(t *testing.T) {
	t.Parallel()
	const path = "/api/v1/accounts/acct1/folders/Work/mark-all-read"

	for name, body := range map[string]string{
		"no uidValidity":   `{"uidNext":5}`,
		"no uidNext":       `{"uidValidity":5}`,
		"zero uidValidity": `{"uidValidity":0,"uidNext":5}`,
		"not JSON":         `{`,
	} {
		t.Run("400/"+name, func(t *testing.T) {
			// MarkAllReadFunc unset: a call panics.
			status, got := doImap(t, &fakeEngine{}, http.MethodPost, path, body)
			if status != http.StatusBadRequest || !strings.Contains(got, `"bad_request"`) {
				t.Fatalf("status %d body %s, want 400 bad_request", status, got)
			}
		})
	}

	for _, tt := range []struct {
		name   string
		result imap.MarkAllReadResult
		want   string
	}{
		{"marked, with ranges", imap.MarkAllReadResult{Count: 3, UIDs: []imap.UIDRange{{First: 2, Last: 3}, {First: 5, Last: 5}}}, `{"count":3,"uids":[[2,3],[5,5]]}`},
		{"too many ranges: no uids", imap.MarkAllReadResult{Count: 5000}, `{"count":5000}`},
		{"nothing unread", imap.MarkAllReadResult{}, `{"count":0}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var gotFolder string
			var gotValidity, gotNext uint32
			engine := &fakeEngine{MarkAllReadFunc: func(folder string, uidValidity, uidNext uint32) (imap.MarkAllReadResult, error) {
				gotFolder, gotValidity, gotNext = folder, uidValidity, uidNext
				return tt.result, nil
			}}
			status, got := doImap(t, engine, http.MethodPost, path, `{"uidValidity":6,"uidNext":42}`)
			if status != http.StatusOK || canonicalJSON(t, got) != canonicalJSON(t, tt.want) {
				t.Fatalf("status %d body %s, want 200 %s", status, got, tt.want)
			}
			if gotFolder != "Work" || gotValidity != 6 || gotNext != 42 {
				t.Fatalf("MarkAllRead(%q, %d, %d), want (Work, 6, 42)", gotFolder, gotValidity, gotNext)
			}
		})
	}

	t.Run("409 uid_validity_changed", func(t *testing.T) {
		engine := &fakeEngine{MarkAllReadFunc: func(string, uint32, uint32) (imap.MarkAllReadResult, error) {
			return imap.MarkAllReadResult{}, fmt.Errorf("x: %w", &imap.ErrUIDValidityChanged{})
		}}
		status, got := doImap(t, engine, http.MethodPost, path, `{"uidValidity":6,"uidNext":42}`)
		if status != http.StatusConflict || !strings.Contains(got, `"uid_validity_changed"`) {
			t.Fatalf("status %d body %s", status, got)
		}
	})
}

// TestFlagsUIDsRoute: Undo of Mark all as read.
func TestFlagsUIDsRoute(t *testing.T) {
	t.Parallel()
	const path = "/api/v1/accounts/acct1/folders/Work/flags-uids"

	for name, body := range map[string]string{
		"uidValidity 0":   `{"uidValidity":0,"uids":[[1,2]],"remove":["\\Seen"]}`,
		"uids empty":      `{"uidValidity":7,"uids":[],"remove":["\\Seen"]}`,
		"a range with 0":  `{"uidValidity":7,"uids":[[0,5]],"remove":["\\Seen"]}`,
		"first over last": `{"uidValidity":7,"uids":[[6,5]],"remove":["\\Seen"]}`,
		"no flag":         `{"uidValidity":7,"uids":[[1,2]]}`,
		"an empty flag":   `{"uidValidity":7,"uids":[[1,2]],"remove":[""]}`,
	} {
		t.Run("400/"+name, func(t *testing.T) {
			status, got := doImap(t, &fakeEngine{}, http.MethodPost, path, body)
			if status != http.StatusBadRequest || !strings.Contains(got, `"bad_request"`) {
				t.Fatalf("status %d body %s, want 400 bad_request", status, got)
			}
		})
	}

	t.Run("204, as asked", func(t *testing.T) {
		var gotUIDs []imap.UIDRange
		var gotRemove []string
		engine := &fakeEngine{SetFlagsUIDsFunc: func(folder string, uidValidity uint32, uids []imap.UIDRange, add, remove []string) error {
			gotUIDs, gotRemove = uids, remove
			return nil
		}}
		status, got := doImap(t, engine, http.MethodPost, path, `{"uidValidity":7,"uids":[[2,3],[5,5]],"add":[],"remove":["\\Seen"]}`)
		if status != http.StatusNoContent || got != "" {
			t.Fatalf("status %d body %s, want 204", status, got)
		}
		if !reflect.DeepEqual(gotUIDs, []imap.UIDRange{{First: 2, Last: 3}, {First: 5, Last: 5}}) || !reflect.DeepEqual(gotRemove, []string{`\Seen`}) {
			t.Fatalf("SetFlagsUIDs(%v, remove %v)", gotUIDs, gotRemove)
		}
	})
}

// TestEnsureSpecialFolderRoute: Archive, Delete and Report spam ask for their folder,
// made when the account has none.
func TestEnsureSpecialFolderRoute(t *testing.T) {
	t.Parallel()
	for role, kind := range map[string]imap.SpecialFolder{
		"archive": imap.SpecialFolderArchive,
		"trash":   imap.SpecialFolderTrash,
		"junk":    imap.SpecialFolderJunk,
	} {
		t.Run(role, func(t *testing.T) {
			var got imap.SpecialFolder
			engine := &fakeEngine{EnsureSpecialFolderFunc: func(k imap.SpecialFolder) (string, error) {
				got = k
				return "Made", nil
			}}
			status, body := doImap(t, engine, http.MethodPost, "/api/v1/accounts/acct1/special-folders/"+role, "")
			if status != http.StatusOK || canonicalJSON(t, body) != `{"name":"Made"}` || got != kind {
				t.Fatalf("status %d body %s kind %q", status, body, got)
			}
		})
	}

	for _, role := range []string{"drafts", "sent", "inbox", "x"} {
		t.Run("400/"+role, func(t *testing.T) {
			status, body := doImap(t, &fakeEngine{}, http.MethodPost, "/api/v1/accounts/acct1/special-folders/"+role, "")
			if status != http.StatusBadRequest || !strings.Contains(body, `"bad_request"`) {
				t.Fatalf("status %d body %s, want 400", status, body)
			}
		})
	}
}

// TestBulkPermanentDeleteAction: a target outside Trash is not_in_trash, and no result
// carries a newUid.
func TestBulkPermanentDeleteAction(t *testing.T) {
	t.Parallel()
	engine := &fakeEngine{BulkPermanentDeleteFunc: func(targets []imap.BulkTarget) []imap.BulkResult {
		return []imap.BulkResult{
			{Folder: "Trash", UID: 1},
			{Folder: "INBOX", UID: 9, Err: &imap.ErrNotInTrash{Folder: "INBOX"}},
		}
	}}
	body := `{"action":"permanent_delete","targets":[{"folder":"Trash","uid":1},{"folder":"INBOX","uid":9}]}`
	status, got := doImap(t, engine, http.MethodPost, bulkPath, body)
	want := `{"results":[{"folder":"Trash","uid":1,"error":null},{"folder":"INBOX","uid":9,"error":"not_in_trash"}]}`
	if status != http.StatusOK || canonicalJSON(t, got) != canonicalJSON(t, want) {
		t.Fatalf("status %d body %s, want 200 %s", status, got, want)
	}
}
