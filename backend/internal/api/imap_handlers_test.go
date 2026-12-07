package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/conversation"
	"github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/eigenpost/webmail/backend/internal/imap/imaptest"
	"github.com/eigenpost/webmail/backend/internal/imap/pool"
	"github.com/eigenpost/webmail/backend/internal/sieve"
	"github.com/eigenpost/webmail/backend/internal/smtp"
)

// addressJSON mirrors addressResponse's JSON shape for decoding REST
// responses in these tests.
type addressJSON struct {
	Name    string `json:"name"`
	Mailbox string `json:"mailbox"`
	Host    string `json:"host"`
	Email   string `json:"email"`
}

// The REST handlers under test are built with:
//
//	func NewImapHandlers(resolve ImapResolver) http.Handler
//
// returning a single http.Handler (expected to be built on an http.ServeMux
// using Go 1.22+ method+wildcard patterns) that serves all three routes:
//
//	GET /api/v1/accounts/{accountID}/folders
//	GET /api/v1/accounts/{accountID}/folders/{folder}/messages
//	GET /api/v1/accounts/{accountID}/folders/{folder}/messages/{uid}/parts/{partPath...}
//
// Per-account Engine resolution (accountID -> live Session/Engine) is a
// real, per-request concern wired in cmd/server/main.go; at
// this handler-test layer, fixedImapResolver wraps a single fakeEngine so
// existing tests can ignore accountID entirely, while
// TestImapResolverError_MapsThroughWriteImapError exercises the resolver's
// own error path.

// fixedImapResolver returns an ImapResolver that always resolves to engine,
// regardless of accountID -- the account-ownership/ID-to-Engine mapping
// itself is cmd/server/main.go's concern, not this handler layer's.
func fixedImapResolver(engine imap.Engine) ImapResolver {
	return func(ctx context.Context, accountID string) (imap.Engine, error) {
		return engine, nil
	}
}

// fakeEngine is a test double implementing imap.Engine. Each *Func field,
// when non-nil, backs the corresponding method; calling a method whose Func
// is unset panics, surfacing accidental/unexpected invocations.
type fakeEngine struct {
	ConnectFunc              func(cfg imap.SessionConfig) error
	CloseFunc                func() error
	ListFoldersFunc          func() ([]imap.Folder, error)
	ListMessagesFunc         func(folder string, window imap.FetchWindow) ([]imap.MessageSummary, error)
	FetchBodyPartFunc        func(folder string, uid uint32, partPath string) (io.ReadCloser, imap.BodyPartMeta, error)
	CapabilitiesFunc         func() (map[string]bool, error)
	SetFlagsFunc             func(folder string, uid uint32, add, remove []string) error
	ResolveSpecialFolderFunc func(kind imap.SpecialFolder) (string, error)
	MoveFunc                 func(folder string, uid uint32, destFolder string) (imap.DestUID, error)

	// Search and folder management.
	// Tests set the *Func field they need; an unset field panics on call,
	// same convention as above.
	SearchFunc func(folder string, q imap.SearchQuery) ([]imap.SearchResult, error)
	// SearchSkipped is what Search reports as refused filters.
	SearchSkipped           []imap.SearchFilter
	CreateFolderFunc        func(parent, name string) error
	RenameFolderFunc        func(folder, newName string) error
	DeleteFolderFunc        func(folder string) error
	SubscribeFolderFunc     func(folder string) error
	UnsubscribeFolderFunc   func(folder string) error
	CopyFunc                func(folder string, uid uint32, destFolder string) (imap.DestUID, error)
	PermanentDeleteFunc     func(uid uint32) error
	DeleteAllFunc           func(folder string, uidValidity, uidNext uint32) (imap.DeleteAllResult, error)
	MoveUIDsFunc            func(folder string, uidValidity uint32, uids []imap.UIDRange, destFolder string) error
	MarkAllReadFunc         func(folder string, uidValidity, uidNext uint32) (imap.MarkAllReadResult, error)
	SetFlagsUIDsFunc        func(folder string, uidValidity uint32, uids []imap.UIDRange, add, remove []string) error
	BulkPermanentDeleteFunc func(targets []imap.BulkTarget) []imap.BulkResult
	BulkSetFlagsFunc        func(targets []imap.BulkTarget, add, remove []string) []imap.BulkResult
	BulkMoveFunc            func(targets []imap.BulkTarget, destFolder string) []imap.BulkResult
	BulkDeleteFunc          func(targets []imap.BulkTarget) []imap.BulkResult
	BulkSpamFunc            func(targets []imap.BulkTarget, spam bool, destFolder string) []imap.BulkResult

	// Drafts and the Sent copy.
	EnsureSpecialFolderFunc func(kind imap.SpecialFolder) (string, error)
	SaveDraftFunc           func(raw []byte, messageID string) (string, uint32, error)
	ReplaceDraftFunc        func(oldUID uint32, raw []byte, messageID string) (string, uint32, bool, error)
	DeleteDraftFunc         func(uid uint32) error
	SaveSentCopyFunc        func(raw []byte) error
	ServerFilesSentMailFunc func() (bool, error)
	FetchPreviewsFunc       func(folder string, uids []uint32) (map[uint32]string, error)

	// Message identity. UIDValidity is what
	// ListMessages and FetchMessagesByUID report alongside their rows.
	FetchMessagesByUIDFunc func(folder string, uids []uint32, deferPreviews bool) ([]imap.MessageSummary, error)
	UIDValidity            uint32

	// Folder subscriptions. SubscriptionKnown is what
	// ListFolders reports alongside its folders.
	SubscriptionKnown bool

	// Known senders, for remote images.
	RecentEnvelopesFunc func(folder string, limit int) ([]imap.EnvelopeAddresses, error)
	FetchStructureFunc  func(folder string, uid, uidValidity uint32) (imap.MessageStructure, error)

	// Marking the original of a reply or forward.
	PermanentFlagsFunc func(folder string) ([]string, error)

	// Scheduled send.
	FetchRawFunc     func(folder string, uid, uidValidity uint32) ([]byte, error)
	FindFolderFunc   func(name string) (string, error)
	EnsureFolderFunc func(name string) (string, error)
	AppendToFunc     func(folder string, flags []string, raw []byte) (uint32, uint32, error)
	MoveToDraftsFunc func(folder string, uid, uidValidity uint32) (uint32, error)
	DeleteUIDFunc    func(folder string, uid, uidValidity uint32) error

	// gotWindow/gotFolder/gotUID/gotPartPath record the arguments passed on
	// the most recent corresponding call, so tests can assert
	// request -> Engine-call argument mapping.
	gotWindow      imap.FetchWindow
	gotFolder      string
	gotUID         uint32
	gotPartPath    string
	gotAdd         []string
	gotRemove      []string
	gotDestFolder  string
	gotSpecialKind imap.SpecialFolder
	// gotUIDValidity is the uidValidity of the last single-message action
	// (SetFlags, Move, Copy, PermanentDelete).
	gotUIDValidity uint32

	// Search and folder management.
	gotSearchQuery imap.SearchQuery
	gotParent      string
	gotName        string
	gotNewName     string
	gotTargets     []imap.BulkTarget

	// Drafts: the raw message bytes passed to
	// the most recent SaveDraft/ReplaceDraft/SaveSentCopy call.
	gotRaw []byte
}

func (f *fakeEngine) Connect(ctx context.Context, cfg imap.SessionConfig) error {
	if f.ConnectFunc != nil {
		return f.ConnectFunc(cfg)
	}
	return nil
}

func (f *fakeEngine) Close(ctx context.Context) error {
	if f.CloseFunc != nil {
		return f.CloseFunc()
	}
	return nil
}

func (f *fakeEngine) ListFolders(ctx context.Context) ([]imap.Folder, bool, error) {
	if f.ListFoldersFunc != nil {
		folders, err := f.ListFoldersFunc()
		return folders, f.SubscriptionKnown, err
	}
	panic("fakeEngine: ListFoldersFunc not set")
}

func (f *fakeEngine) ListMessages(ctx context.Context, folder string, window imap.FetchWindow) ([]imap.MessageSummary, uint32, error) {
	f.gotFolder = folder
	f.gotWindow = window
	if f.ListMessagesFunc != nil {
		msgs, err := f.ListMessagesFunc(folder, window)
		return msgs, f.UIDValidity, err
	}
	panic("fakeEngine: ListMessagesFunc not set")
}

func (f *fakeEngine) FetchMessagesByUID(ctx context.Context, folder string, uids []uint32, deferPreviews bool) ([]imap.MessageSummary, uint32, error) {
	f.gotFolder = folder
	if f.FetchMessagesByUIDFunc != nil {
		msgs, err := f.FetchMessagesByUIDFunc(folder, uids, deferPreviews)
		return msgs, f.UIDValidity, err
	}
	panic("fakeEngine: FetchMessagesByUIDFunc not set")
}

func (f *fakeEngine) FetchBodyPart(ctx context.Context, folder string, uid, uidValidity uint32, partPath string) (io.ReadCloser, imap.BodyPartMeta, error) {
	f.gotFolder = folder
	f.gotUID = uid
	f.gotUIDValidity = uidValidity
	f.gotPartPath = partPath
	if f.FetchBodyPartFunc != nil {
		return f.FetchBodyPartFunc(folder, uid, partPath)
	}
	panic("fakeEngine: FetchBodyPartFunc not set")
}

func (f *fakeEngine) FetchStructure(ctx context.Context, folder string, uid, uidValidity uint32) (imap.MessageStructure, error) {
	if f.FetchStructureFunc == nil {
		// Draft saves read the new draft's attachments back;
		// a fake that sets nothing has a message with none, and the read
		// isn't recorded over the call a test checks.
		return imap.MessageStructure{}, nil
	}
	f.gotFolder = folder
	f.gotUID = uid
	f.gotUIDValidity = uidValidity
	return f.FetchStructureFunc(folder, uid, uidValidity)
}

func (f *fakeEngine) Capabilities(ctx context.Context) (map[string]bool, error) {
	if f.CapabilitiesFunc != nil {
		return f.CapabilitiesFunc()
	}
	panic("fakeEngine: CapabilitiesFunc not set")
}

func (f *fakeEngine) SetFlags(ctx context.Context, folder string, uid, uidValidity uint32, add, remove []string) error {
	f.gotFolder = folder
	f.gotUID = uid
	f.gotUIDValidity = uidValidity
	f.gotAdd = add
	f.gotRemove = remove
	if f.SetFlagsFunc != nil {
		return f.SetFlagsFunc(folder, uid, add, remove)
	}
	panic("fakeEngine: SetFlagsFunc not set")
}

func (f *fakeEngine) RecentEnvelopes(ctx context.Context, folder string, limit int) ([]imap.EnvelopeAddresses, error) {
	if f.RecentEnvelopesFunc != nil {
		return f.RecentEnvelopesFunc(folder, limit)
	}
	panic("fakeEngine: RecentEnvelopesFunc not set")
}

func (f *fakeEngine) PermanentFlags(ctx context.Context, folder string) ([]string, error) {
	f.gotFolder = folder
	if f.PermanentFlagsFunc != nil {
		return f.PermanentFlagsFunc(folder)
	}
	panic("fakeEngine: PermanentFlagsFunc not set")
}

func (f *fakeEngine) ResolveSpecialFolder(ctx context.Context, kind imap.SpecialFolder) (string, error) {
	f.gotSpecialKind = kind
	if f.ResolveSpecialFolderFunc != nil {
		return f.ResolveSpecialFolderFunc(kind)
	}
	panic("fakeEngine: ResolveSpecialFolderFunc not set")
}

func (f *fakeEngine) Move(ctx context.Context, folder string, uid, uidValidity uint32, destFolder string) (imap.DestUID, error) {
	f.gotFolder = folder
	f.gotUID = uid
	f.gotUIDValidity = uidValidity
	f.gotDestFolder = destFolder
	if f.MoveFunc != nil {
		return f.MoveFunc(folder, uid, destFolder)
	}
	panic("fakeEngine: MoveFunc not set")
}

// Search and folder management.

func (f *fakeEngine) Search(ctx context.Context, folder string, q imap.SearchQuery) ([]imap.SearchResult, []imap.SearchFilter, error) {
	f.gotFolder = folder
	f.gotSearchQuery = q
	if f.SearchFunc != nil {
		results, err := f.SearchFunc(folder, q)
		return results, f.SearchSkipped, err
	}
	panic("fakeEngine: SearchFunc not set")
}

func (f *fakeEngine) CreateFolder(ctx context.Context, parent, name string) error {
	f.gotParent = parent
	f.gotName = name
	if f.CreateFolderFunc != nil {
		return f.CreateFolderFunc(parent, name)
	}
	panic("fakeEngine: CreateFolderFunc not set")
}

func (f *fakeEngine) RenameFolder(ctx context.Context, folder, newName string) error {
	f.gotFolder = folder
	f.gotNewName = newName
	if f.RenameFolderFunc != nil {
		return f.RenameFolderFunc(folder, newName)
	}
	panic("fakeEngine: RenameFolderFunc not set")
}

func (f *fakeEngine) DeleteFolder(ctx context.Context, folder string) error {
	f.gotFolder = folder
	if f.DeleteFolderFunc != nil {
		return f.DeleteFolderFunc(folder)
	}
	panic("fakeEngine: DeleteFolderFunc not set")
}

func (f *fakeEngine) SubscribeFolder(ctx context.Context, folder string) error {
	f.gotFolder = folder
	if f.SubscribeFolderFunc != nil {
		return f.SubscribeFolderFunc(folder)
	}
	panic("fakeEngine: SubscribeFolderFunc not set")
}

func (f *fakeEngine) UnsubscribeFolder(ctx context.Context, folder string) error {
	f.gotFolder = folder
	if f.UnsubscribeFolderFunc != nil {
		return f.UnsubscribeFolderFunc(folder)
	}
	panic("fakeEngine: UnsubscribeFolderFunc not set")
}

func (f *fakeEngine) Copy(ctx context.Context, folder string, uid, uidValidity uint32, destFolder string) (imap.DestUID, error) {
	f.gotFolder = folder
	f.gotUID = uid
	f.gotUIDValidity = uidValidity
	f.gotDestFolder = destFolder
	if f.CopyFunc != nil {
		return f.CopyFunc(folder, uid, destFolder)
	}
	panic("fakeEngine: CopyFunc not set")
}

func (f *fakeEngine) PermanentDelete(ctx context.Context, uid, uidValidity uint32) error {
	f.gotUID = uid
	f.gotUIDValidity = uidValidity
	if f.PermanentDeleteFunc != nil {
		return f.PermanentDeleteFunc(uid)
	}
	panic("fakeEngine: PermanentDeleteFunc not set")
}

func (f *fakeEngine) DeleteAll(ctx context.Context, folder string, uidValidity, uidNext uint32) (imap.DeleteAllResult, error) {
	f.gotFolder = folder
	f.gotUIDValidity = uidValidity
	if f.DeleteAllFunc != nil {
		return f.DeleteAllFunc(folder, uidValidity, uidNext)
	}
	panic("fakeEngine: DeleteAllFunc not set")
}

func (f *fakeEngine) MoveUIDs(ctx context.Context, folder string, uidValidity uint32, uids []imap.UIDRange, destFolder string) error {
	f.gotFolder = folder
	f.gotUIDValidity = uidValidity
	if f.MoveUIDsFunc != nil {
		return f.MoveUIDsFunc(folder, uidValidity, uids, destFolder)
	}
	panic("fakeEngine: MoveUIDsFunc not set")
}

func (f *fakeEngine) MarkAllRead(ctx context.Context, folder string, uidValidity, uidNext uint32) (imap.MarkAllReadResult, error) {
	f.gotFolder = folder
	f.gotUIDValidity = uidValidity
	if f.MarkAllReadFunc != nil {
		return f.MarkAllReadFunc(folder, uidValidity, uidNext)
	}
	panic("fakeEngine: MarkAllReadFunc not set")
}

func (f *fakeEngine) SetFlagsUIDs(ctx context.Context, folder string, uidValidity uint32, uids []imap.UIDRange, add, remove []string) error {
	f.gotFolder = folder
	f.gotUIDValidity = uidValidity
	if f.SetFlagsUIDsFunc != nil {
		return f.SetFlagsUIDsFunc(folder, uidValidity, uids, add, remove)
	}
	panic("fakeEngine: SetFlagsUIDsFunc not set")
}

func (f *fakeEngine) BulkPermanentDelete(ctx context.Context, targets []imap.BulkTarget) []imap.BulkResult {
	f.gotTargets = targets
	if f.BulkPermanentDeleteFunc != nil {
		return f.BulkPermanentDeleteFunc(targets)
	}
	panic("fakeEngine: BulkPermanentDeleteFunc not set")
}

func (f *fakeEngine) BulkSetFlags(ctx context.Context, targets []imap.BulkTarget, add, remove []string) []imap.BulkResult {
	f.gotTargets = targets
	f.gotAdd = add
	f.gotRemove = remove
	if f.BulkSetFlagsFunc != nil {
		return f.BulkSetFlagsFunc(targets, add, remove)
	}
	panic("fakeEngine: BulkSetFlagsFunc not set")
}

func (f *fakeEngine) BulkMove(ctx context.Context, targets []imap.BulkTarget, destFolder string) []imap.BulkResult {
	f.gotTargets = targets
	f.gotDestFolder = destFolder
	if f.BulkMoveFunc != nil {
		return f.BulkMoveFunc(targets, destFolder)
	}
	panic("fakeEngine: BulkMoveFunc not set")
}

func (f *fakeEngine) BulkDelete(ctx context.Context, targets []imap.BulkTarget) []imap.BulkResult {
	f.gotTargets = targets
	if f.BulkDeleteFunc != nil {
		return f.BulkDeleteFunc(targets)
	}
	panic("fakeEngine: BulkDeleteFunc not set")
}

func (f *fakeEngine) BulkSpam(ctx context.Context, targets []imap.BulkTarget, spam bool, destFolder string) []imap.BulkResult {
	f.gotTargets = targets
	f.gotDestFolder = destFolder
	if f.BulkSpamFunc != nil {
		return f.BulkSpamFunc(targets, spam, destFolder)
	}
	panic("fakeEngine: BulkSpamFunc not set")
}

// errMailboxNotFound is the Engine's not-found sentinel for a nonexistent
// mailbox, as selectFolder/Move/Copy/DeleteFolder return it for a server
// NO [NONEXISTENT] (404 not_found).
var errMailboxNotFound = &imap.ErrNotFound{Folder: "NoSuchFolder", Err: errors.New("NO [NONEXISTENT] mailbox does not exist")}

// apiErrorBody mirrors the shared error body shape (docs/api/errors.md).
type apiErrorBody struct {
	Error   string `json:"error"`
	Message string `json:"message"`
}

func TestListFolders_OK(t *testing.T) {
	t.Parallel()
	engine := &fakeEngine{
		ListFoldersFunc: func() ([]imap.Folder, error) {
			return []imap.Folder{
				{
					Name:        "INBOX",
					Delimiter:   "/",
					Attributes:  []string{`\HasNoChildren`},
					UIDValidity: 12345,
					Exists:      42,
					Unseen:      3,
				},
				{Name: "Trash", Delimiter: "/"},
			}, nil
		},
		// No ResolveSpecialFolderFunc: specialFolders come from the
		// ListFolders result, and a call would panic.
	}
	handler := NewImapHandlers(fixedImapResolver(engine))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/accounts/acct1/folders", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusOK, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("Content-Type = %q, want application/json prefix", ct)
	}

	var got struct {
		Folders []struct {
			Name        string   `json:"name"`
			Delimiter   string   `json:"delimiter"`
			Attributes  []string `json:"attributes"`
			UIDValidity uint32   `json:"uidValidity"`
			Exists      uint32   `json:"exists"`
			Unseen      uint32   `json:"unseen"`
		} `json:"folders"`
		SpecialFolders struct {
			Trash   *string `json:"trash"`
			Archive *string `json:"archive"`
		} `json:"specialFolders"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if len(got.Folders) != 2 {
		t.Fatalf("len(folders) = %d, want 2", len(got.Folders))
	}
	f := got.Folders[0]
	if f.Name != "INBOX" || f.Delimiter != "/" || f.UIDValidity != 12345 || f.Exists != 42 || f.Unseen != 3 {
		t.Errorf("folder = %+v, want name=INBOX delimiter=/ uidValidity=12345 exists=42 unseen=3", f)
	}
	if len(f.Attributes) != 1 || f.Attributes[0] != `\HasNoChildren` {
		t.Errorf("attributes = %v, want [\\HasNoChildren]", f.Attributes)
	}
	if got.SpecialFolders.Trash == nil || *got.SpecialFolders.Trash != "Trash" {
		t.Errorf("specialFolders.trash = %v, want \"Trash\"", got.SpecialFolders.Trash)
	}
	if got.SpecialFolders.Archive != nil {
		t.Errorf("specialFolders.archive = %v, want null", *got.SpecialFolders.Archive)
	}
}

// TestListFolders_SubscriptionKnown pins the folders reply: the engine's
// subscriptionKnown is always present in the
// JSON, false included.
func TestListFolders_SubscriptionKnown(t *testing.T) {
	t.Parallel()
	for _, known := range []bool{true, false} {
		t.Run(fmt.Sprintf("known=%v", known), func(t *testing.T) {
			engine := &fakeEngine{
				ListFoldersFunc: func() ([]imap.Folder, error) {
					return []imap.Folder{{Name: "INBOX", Delimiter: "/"}}, nil
				},
				SubscriptionKnown: known,
			}
			handler := NewImapHandlers(fixedImapResolver(engine))

			req := httptest.NewRequest(http.MethodGet, "/api/v1/accounts/acct1/folders", nil)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusOK, rec.Body.String())
			}
			var got map[string]json.RawMessage
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
			}
			raw, ok := got["subscriptionKnown"]
			if !ok {
				t.Fatalf("subscriptionKnown missing; body = %s", rec.Body.String())
			}
			if want := fmt.Sprintf("%v", known); string(raw) != want {
				t.Errorf("subscriptionKnown = %s, want %s", raw, want)
			}
		})
	}
}

func TestListMessages_OK_WindowMapping(t *testing.T) {
	t.Parallel()
	sampleDate := time.Date(2026, 7, 24, 10, 0, 0, 0, time.UTC)
	engine := &fakeEngine{
		ListMessagesFunc: func(folder string, window imap.FetchWindow) ([]imap.MessageSummary, error) {
			return []imap.MessageSummary{
				{
					UID: 991,
					Envelope: imap.Envelope{
						From:    []imap.Address{{Name: "A Sender", Mailbox: "a", Host: "example.com"}},
						To:      []imap.Address{{Mailbox: "b", Host: "example.com"}},
						Subject: "Hi",
						Date:    sampleDate,
					},
					Flags:   []string{`\Seen`},
					Size:    4096,
					Snippet: "This is a short preview of the message body.",
				},
			}, nil
		},
	}
	handler := NewImapHandlers(fixedImapResolver(engine))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/accounts/acct1/folders/INBOX/messages?limit=20&before=100&beforeDate=2026-07-24T10%3A00%3A00Z", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusOK, rec.Body.String())
	}

	if engine.gotFolder != "INBOX" {
		t.Errorf("Engine.ListMessages folder = %q, want %q", engine.gotFolder, "INBOX")
	}
	if engine.gotWindow.Limit != 20 {
		t.Errorf("FetchWindow.Limit = %d, want 20", engine.gotWindow.Limit)
	}
	if engine.gotWindow.Before != 100 {
		t.Errorf("FetchWindow.Before = %d, want 100", engine.gotWindow.Before)
	}
	if engine.gotWindow.BeforeDate == nil || !engine.gotWindow.BeforeDate.Equal(sampleDate) {
		t.Errorf("FetchWindow.BeforeDate = %v, want %v", engine.gotWindow.BeforeDate, sampleDate)
	}

	var got struct {
		Messages []struct {
			UID      uint32 `json:"uid"`
			Envelope struct {
				From    []addressJSON `json:"from"`
				To      []addressJSON `json:"to"`
				Subject string        `json:"subject"`
				Date    string        `json:"date"`
			} `json:"envelope"`
			Flags   []string `json:"flags"`
			Size    uint32   `json:"size"`
			Snippet string   `json:"snippet"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if len(got.Messages) != 1 {
		t.Fatalf("len(messages) = %d, want 1", len(got.Messages))
	}
	m := got.Messages[0]
	if m.UID != 991 || m.Size != 4096 {
		t.Errorf("message = %+v, want uid=991 size=4096", m)
	}
	if m.Snippet != "This is a short preview of the message body." {
		t.Errorf("message.Snippet = %q, want %q", m.Snippet, "This is a short preview of the message body.")
	}
	if m.Envelope.Subject != "Hi" || len(m.Envelope.From) != 1 ||
		m.Envelope.From[0] != (addressJSON{Name: "A Sender", Mailbox: "a", Host: "example.com", Email: "a@example.com"}) {
		t.Errorf("envelope = %+v", m.Envelope)
	}
	if len(m.Flags) != 1 || m.Flags[0] != `\Seen` {
		t.Errorf("flags = %v, want [\\Seen]", m.Flags)
	}
}

func TestListMessages_OK_HasAttachmentsField(t *testing.T) {
	t.Parallel()
	engine := &fakeEngine{
		ListMessagesFunc: func(folder string, window imap.FetchWindow) ([]imap.MessageSummary, error) {
			return []imap.MessageSummary{
				{UID: 1, HasAttachments: true},
				{UID: 2, HasAttachments: false},
			}, nil
		},
	}
	handler := NewImapHandlers(fixedImapResolver(engine))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/accounts/acct1/folders/INBOX/messages", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusOK, rec.Body.String())
	}

	var got struct {
		Messages []struct {
			UID            uint32 `json:"uid"`
			HasAttachments bool   `json:"hasAttachments"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if len(got.Messages) != 2 {
		t.Fatalf("len(messages) = %d, want 2", len(got.Messages))
	}
	if !got.Messages[0].HasAttachments {
		t.Errorf("messages[0] (uid=1).hasAttachments = false, want true")
	}
	if got.Messages[1].HasAttachments {
		t.Errorf("messages[1] (uid=2).hasAttachments = true, want false")
	}
}

func TestListMessages_InvalidBeforeDate_BadRequest(t *testing.T) {
	t.Parallel()
	engine := &fakeEngine{}
	handler := NewImapHandlers(fixedImapResolver(engine))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/accounts/acct1/folders/INBOX/messages?before=100&beforeDate=not-a-date", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusBadRequest, rec.Body.String())
	}

	var body struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if body.Error != "bad_request" {
		t.Errorf("error code = %q, want %q", body.Error, "bad_request")
	}
}

// TestListMessages_LimitBounds: `limit` defaults to 50 and may be at most
// 200; zero, negative, non-numeric or over 200 is 400 bad_request and never
// reaches the engine.
func TestListMessages_LimitBounds(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		query     string
		wantCode  int
		wantLimit int // checked only on 200
	}{
		{name: "absent defaults to 50", query: "", wantCode: http.StatusOK, wantLimit: 50},
		{name: "empty defaults to 50", query: "?limit=", wantCode: http.StatusOK, wantLimit: 50},
		{name: "frontend page size", query: "?limit=50", wantCode: http.StatusOK, wantLimit: 50},
		{name: "one", query: "?limit=1", wantCode: http.StatusOK, wantLimit: 1},
		{name: "maximum", query: "?limit=200", wantCode: http.StatusOK, wantLimit: 200},
		{name: "over maximum", query: "?limit=201", wantCode: http.StatusBadRequest},
		{name: "huge", query: "?limit=99999999999999999999", wantCode: http.StatusBadRequest},
		{name: "zero", query: "?limit=0", wantCode: http.StatusBadRequest},
		{name: "negative (was unlimited)", query: "?limit=-1", wantCode: http.StatusBadRequest},
		{name: "non-numeric", query: "?limit=abc", wantCode: http.StatusBadRequest},
		{name: "fractional", query: "?limit=1.5", wantCode: http.StatusBadRequest},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			called := false
			engine := &fakeEngine{
				ListMessagesFunc: func(folder string, window imap.FetchWindow) ([]imap.MessageSummary, error) {
					called = true
					return []imap.MessageSummary{}, nil
				},
			}
			handler := NewImapHandlers(fixedImapResolver(engine))

			req := httptest.NewRequest(http.MethodGet, "/api/v1/accounts/acct1/folders/INBOX/messages"+tt.query, nil)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if rec.Code != tt.wantCode {
				t.Fatalf("status = %d, want %d; body = %s", rec.Code, tt.wantCode, rec.Body.String())
			}
			if tt.wantCode != http.StatusOK {
				if called {
					t.Errorf("engine.ListMessages called for a rejected limit")
				}
				var body apiErrorBody
				if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
					t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
				}
				if body.Error != "bad_request" {
					t.Errorf("error code = %q, want %q", body.Error, "bad_request")
				}
				return
			}
			if engine.gotWindow.Limit != tt.wantLimit {
				t.Errorf("FetchWindow.Limit = %d, want %d", engine.gotWindow.Limit, tt.wantLimit)
			}
		})
	}
}

func TestFetchBodyPart_OK_Streaming(t *testing.T) {
	t.Parallel()
	const partBody = "hello part bytes"

	engine := &fakeEngine{
		FetchBodyPartFunc: func(folder string, uid uint32, partPath string) (io.ReadCloser, imap.BodyPartMeta, error) {
			return io.NopCloser(strings.NewReader(partBody)), imap.BodyPartMeta{
				MIMEType: "text/plain",
				Encoding: "7bit",
				Size:     int64(len(partBody)),
			}, nil
		},
	}
	handler := NewImapHandlers(fixedImapResolver(engine))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/accounts/acct1/folders/INBOX/messages/991/parts/1", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusOK, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "text/plain" {
		t.Errorf("Content-Type = %q, want %q", ct, "text/plain")
	}
	if cl := rec.Header().Get("Content-Length"); cl != strconv.Itoa(len(partBody)) {
		t.Errorf("Content-Length = %q, want %q", cl, strconv.Itoa(len(partBody)))
	}
	if got := rec.Body.String(); got != partBody {
		t.Errorf("body = %q, want %q", got, partBody)
	}

	if engine.gotFolder != "INBOX" {
		t.Errorf("Engine.FetchBodyPart folder = %q, want %q", engine.gotFolder, "INBOX")
	}
	if engine.gotUID != 991 {
		t.Errorf("Engine.FetchBodyPart uid = %d, want 991", engine.gotUID)
	}
	if engine.gotPartPath != "1" {
		t.Errorf("Engine.FetchBodyPart partPath = %q, want %q", engine.gotPartPath, "1")
	}
}

func TestFetchBodyPart_OK_UnknownSizeOmitsContentLength(t *testing.T) {
	t.Parallel()
	const partBody = "streamed without a known size"

	engine := &fakeEngine{
		FetchBodyPartFunc: func(folder string, uid uint32, partPath string) (io.ReadCloser, imap.BodyPartMeta, error) {
			return io.NopCloser(strings.NewReader(partBody)), imap.BodyPartMeta{
				MIMEType: "application/octet-stream",
				Size:     -1,
			}, nil
		},
	}
	handler := NewImapHandlers(fixedImapResolver(engine))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/accounts/acct1/folders/INBOX/messages/991/parts/2", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusOK, rec.Body.String())
	}
	if cl := rec.Header().Get("Content-Length"); cl != "" {
		t.Errorf("Content-Length = %q, want empty (unknown size, chunked)", cl)
	}
	if got := rec.Body.String(); got != partBody {
		t.Errorf("body = %q, want %q", got, partBody)
	}
}

// TestFetchBodyPart_OK_WholeMessage is the raw download's regression test:
// it proves, at the HTTP handler layer, the whole-message guarantees
// (Content-Type, full byte-identical content, and no flag mutation) --
// previously only exercised at the internal/imap engine layer by
// body_test.go's TestFetchBodyPart_Streaming, never through this handler's
// own "-" -> "" partPath mapping.
func TestFetchBodyPart_OK_WholeMessage(t *testing.T) {
	t.Parallel()
	const rawMessage = "Subject: fake\r\nFrom: a@example.com\r\n\r\nThis is the whole raw message, headers and body.\r\n"

	engine := &fakeEngine{
		FetchBodyPartFunc: func(folder string, uid uint32, partPath string) (io.ReadCloser, imap.BodyPartMeta, error) {
			return io.NopCloser(strings.NewReader(rawMessage)), imap.BodyPartMeta{
				MIMEType: "message/rfc822",
				Encoding: "7bit",
				Size:     int64(len(rawMessage)),
			}, nil
		},
		// SetFlagsFunc is deliberately left unset: fakeEngine methods panic
		// on an unset *Func (see its doc comment above), so if
		// handleFetchBodyPart ever called Engine.SetFlags as a side effect
		// of serving this request, this test would fail via panic rather
		// than silently passing.
	}
	handler := NewImapHandlers(fixedImapResolver(engine))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/accounts/acct1/folders/INBOX/messages/991/parts/-", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusOK, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "message/rfc822" {
		t.Errorf("Content-Type = %q, want %q", ct, "message/rfc822")
	}
	if cl := rec.Header().Get("Content-Length"); cl != strconv.Itoa(len(rawMessage)) {
		t.Errorf("Content-Length = %q, want %q", cl, strconv.Itoa(len(rawMessage)))
	}
	if cd := rec.Header().Get("Content-Disposition"); cd != "" {
		t.Errorf("Content-Disposition = %q, want empty (deliberately unset, docs/api/messages.md#whole-message)", cd)
	}
	if got := rec.Body.String(); got != rawMessage {
		t.Errorf("body = %q, want %q", got, rawMessage)
	}

	// "-" must be mapped to the Engine's whole-message convention (empty
	// partPath), not passed through literally.
	if engine.gotPartPath != "" {
		t.Errorf("Engine.FetchBodyPart partPath = %q, want empty string (whole message)", engine.gotPartPath)
	}
	if engine.gotFolder != "INBOX" {
		t.Errorf("Engine.FetchBodyPart folder = %q, want %q", engine.gotFolder, "INBOX")
	}
	if engine.gotUID != 991 {
		t.Errorf("Engine.FetchBodyPart uid = %d, want 991", engine.gotUID)
	}
}

func TestErrorMapping(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		err        error
		wantStatus int
		wantCode   string
	}{
		{
			name:       "ErrUnavailable maps to 502 imap_unavailable",
			err:        &imap.ErrUnavailable{Err: errors.New("dial tcp: connection refused")},
			wantStatus: http.StatusBadGateway,
			wantCode:   "imap_unavailable",
		},
		{
			name:       "ErrReauthRequired maps to 409 reauth_required",
			err:        &imap.ErrReauthRequired{Err: errors.New("NO [AUTHENTICATIONFAILED] invalid credentials")},
			wantStatus: http.StatusConflict,
			wantCode:   "reauth_required",
		},
		{
			name:       "ErrUnsupported maps to 404 unsupported_extension",
			err:        &imap.ErrUnsupported{Capability: "CONDSTORE"},
			wantStatus: http.StatusNotFound,
			wantCode:   "unsupported_extension",
		},
		{
			name:       "ErrNotFound (nonexistent mailbox) maps to 404 not_found",
			err:        errMailboxNotFound,
			wantStatus: http.StatusNotFound,
			wantCode:   "not_found",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			engine := &fakeEngine{
				ListFoldersFunc: func() ([]imap.Folder, error) {
					return nil, tt.err
				},
			}
			handler := NewImapHandlers(fixedImapResolver(engine))

			req := httptest.NewRequest(http.MethodGet, "/api/v1/accounts/acct1/folders", nil)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d; body = %s", rec.Code, tt.wantStatus, rec.Body.String())
			}

			var body apiErrorBody
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
			}
			if body.Error != tt.wantCode {
				t.Errorf("error code = %q, want %q", body.Error, tt.wantCode)
			}
			if body.Message == "" {
				t.Errorf("message = %q, want non-empty human-readable detail", body.Message)
			}
		})
	}
}

func TestErrorMapping_NotFoundOnMessagesEndpoint(t *testing.T) {
	t.Parallel()
	// 404 Not Found if the folder doesn't exist, on the ListMessages
	// endpoint specifically.
	engine := &fakeEngine{
		ListMessagesFunc: func(folder string, window imap.FetchWindow) ([]imap.MessageSummary, error) {
			return nil, errMailboxNotFound
		},
	}
	handler := NewImapHandlers(fixedImapResolver(engine))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/accounts/acct1/folders/NoSuchFolder/messages", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusNotFound, rec.Body.String())
	}

	var body apiErrorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if body.Error != "not_found" {
		t.Errorf("error code = %q, want %q", body.Error, "not_found")
	}
}

func TestImapResolverError_MapsThroughWriteImapError(t *testing.T) {
	t.Parallel()
	// A resolver failure (e.g. account ownership/decryption/connect
	// failure in cmd/server/main.go's real resolver) must be
	// mapped through the same writeImapError taxonomy as an Engine-level
	// failure, since ImapResolver's error is surfaced before any Engine
	// method is even called.
	resolve := func(ctx context.Context, accountID string) (imap.Engine, error) {
		return nil, &imap.ErrUnavailable{Err: errors.New("dial tcp: connection refused")}
	}
	handler := NewImapHandlers(resolve)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/accounts/acct1/folders", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusBadGateway, rec.Body.String())
	}

	var body apiErrorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if body.Error != "imap_unavailable" {
		t.Errorf("error code = %q, want %q", body.Error, "imap_unavailable")
	}
}

func TestListFolders_SpecialFoldersBothNull(t *testing.T) {
	t.Parallel()
	// null when neither SPECIAL-USE nor name-fallback resolves a
	// candidate -- both kinds unresolved.
	engine := &fakeEngine{
		ListFoldersFunc: func() ([]imap.Folder, error) {
			return []imap.Folder{{Name: "INBOX", Delimiter: "/", Attributes: []string{`\HasNoChildren`}}}, nil
		},
	}
	handler := NewImapHandlers(fixedImapResolver(engine))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/accounts/acct1/folders", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusOK, rec.Body.String())
	}

	var got struct {
		SpecialFolders struct {
			Trash   *string `json:"trash"`
			Archive *string `json:"archive"`
		} `json:"specialFolders"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if got.SpecialFolders.Trash != nil {
		t.Errorf("specialFolders.trash = %v, want null", *got.SpecialFolders.Trash)
	}
	if got.SpecialFolders.Archive != nil {
		t.Errorf("specialFolders.archive = %v, want null", *got.SpecialFolders.Archive)
	}
}

func TestSetFlags_OK_NoContent(t *testing.T) {
	t.Parallel()
	engine := &fakeEngine{
		SetFlagsFunc: func(folder string, uid uint32, add, remove []string) error {
			return nil
		},
	}
	handler := NewImapHandlers(fixedImapResolver(engine))

	body := strings.NewReader(`{"add": ["\\Seen"], "remove": []}`)
	req := httptest.NewRequest(http.MethodPatch, "/api/v1/accounts/acct1/folders/INBOX/messages/991/flags", body)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusNoContent, rec.Body.String())
	}
	if engine.gotFolder != "INBOX" {
		t.Errorf("Engine.SetFlags folder = %q, want %q", engine.gotFolder, "INBOX")
	}
	if engine.gotUID != 991 {
		t.Errorf("Engine.SetFlags uid = %d, want 991", engine.gotUID)
	}
	if len(engine.gotAdd) != 1 || engine.gotAdd[0] != `\Seen` {
		t.Errorf("Engine.SetFlags add = %v, want [\\Seen]", engine.gotAdd)
	}
	if len(engine.gotRemove) != 0 {
		t.Errorf("Engine.SetFlags remove = %v, want empty", engine.gotRemove)
	}
}

func TestSetFlags_MarkUnread_RemoveSeen(t *testing.T) {
	t.Parallel()
	engine := &fakeEngine{
		SetFlagsFunc: func(folder string, uid uint32, add, remove []string) error {
			return nil
		},
	}
	handler := NewImapHandlers(fixedImapResolver(engine))

	body := strings.NewReader(`{"add": [], "remove": ["\\Seen"]}`)
	req := httptest.NewRequest(http.MethodPatch, "/api/v1/accounts/acct1/folders/INBOX/messages/991/flags", body)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusNoContent, rec.Body.String())
	}
	if len(engine.gotAdd) != 0 {
		t.Errorf("Engine.SetFlags add = %v, want empty", engine.gotAdd)
	}
	if len(engine.gotRemove) != 1 || engine.gotRemove[0] != `\Seen` {
		t.Errorf("Engine.SetFlags remove = %v, want [\\Seen]", engine.gotRemove)
	}
}

func TestSetFlags_NotFound(t *testing.T) {
	t.Parallel()
	// 404 Not Found if folder/uid doesn't resolve.
	engine := &fakeEngine{
		SetFlagsFunc: func(folder string, uid uint32, add, remove []string) error {
			return errMailboxNotFound
		},
	}
	handler := NewImapHandlers(fixedImapResolver(engine))

	body := strings.NewReader(`{"add": ["\\Seen"], "remove": []}`)
	req := httptest.NewRequest(http.MethodPatch, "/api/v1/accounts/acct1/folders/NoSuchFolder/messages/991/flags", body)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusNotFound, rec.Body.String())
	}
	var respBody apiErrorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &respBody); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if respBody.Error != "not_found" {
		t.Errorf("error code = %q, want %q", respBody.Error, "not_found")
	}
}

func TestSetFlags_InvalidUID_BadRequest(t *testing.T) {
	t.Parallel()
	engine := &fakeEngine{}
	handler := NewImapHandlers(fixedImapResolver(engine))

	body := strings.NewReader(`{"add": ["\\Seen"], "remove": []}`)
	req := httptest.NewRequest(http.MethodPatch, "/api/v1/accounts/acct1/folders/INBOX/messages/not-a-number/flags", body)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusBadRequest, rec.Body.String())
	}
}

func TestMoveMessage_OK_ReturnsNewUID(t *testing.T) {
	t.Parallel()
	engine := &fakeEngine{
		MoveFunc: func(folder string, uid uint32, destFolder string) (imap.DestUID, error) {
			return imap.DestUID{UID: 1042, UIDValidity: 9, Known: true}, nil
		},
	}
	handler := NewImapHandlers(fixedImapResolver(engine))

	body := strings.NewReader(`{"destFolder": "Trash"}`)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/accounts/acct1/folders/INBOX/messages/991/move", body)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusOK, rec.Body.String())
	}
	var respBody struct {
		NewUID *uint32 `json:"newUid"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &respBody); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if respBody.NewUID == nil || *respBody.NewUID != 1042 {
		t.Errorf("newUid = %v, want 1042", respBody.NewUID)
	}
	if engine.gotFolder != "INBOX" {
		t.Errorf("Engine.Move folder = %q, want %q", engine.gotFolder, "INBOX")
	}
	if engine.gotUID != 991 {
		t.Errorf("Engine.Move uid = %d, want 991", engine.gotUID)
	}
	if engine.gotDestFolder != "Trash" {
		t.Errorf("Engine.Move destFolder = %q, want %q", engine.gotDestFolder, "Trash")
	}
}

func TestMoveMessage_OK_NoUIDPlusReturnsNullNewUID(t *testing.T) {
	t.Parallel()
	// newUid is null (not a guessed/stale value) when
	// the server doesn't support UIDPLUS, i.e. Engine.Move's ok == false.
	engine := &fakeEngine{
		MoveFunc: func(folder string, uid uint32, destFolder string) (imap.DestUID, error) {
			return imap.DestUID{}, nil
		},
	}
	handler := NewImapHandlers(fixedImapResolver(engine))

	body := strings.NewReader(`{"destFolder": "Trash"}`)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/accounts/acct1/folders/INBOX/messages/991/move", body)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusOK, rec.Body.String())
	}
	var respBody struct {
		NewUID *uint32 `json:"newUid"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &respBody); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if respBody.NewUID != nil {
		t.Errorf("newUid = %v, want null", *respBody.NewUID)
	}
}

func TestMoveMessage_DestFolderNotFound(t *testing.T) {
	t.Parallel()
	// 404 Not Found if folder/uid/destFolder doesn't resolve; a
	// nonexistent destFolder comes back from Engine.Move as a plain wrapped
	// (non-sentinel) error.
	engine := &fakeEngine{
		MoveFunc: func(folder string, uid uint32, destFolder string) (imap.DestUID, error) {
			return imap.DestUID{}, errMailboxNotFound
		},
	}
	handler := NewImapHandlers(fixedImapResolver(engine))

	body := strings.NewReader(`{"destFolder": "NoSuchFolder"}`)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/accounts/acct1/folders/INBOX/messages/991/move", body)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusNotFound, rec.Body.String())
	}
	var respBody apiErrorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &respBody); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if respBody.Error != "not_found" {
		t.Errorf("error code = %q, want %q", respBody.Error, "not_found")
	}
}

func TestSearch_MissingQ_BadRequest(t *testing.T) {
	t.Parallel()
	engine := &fakeEngine{}
	handler := NewImapHandlers(fixedImapResolver(engine))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/accounts/acct1/search?folder=INBOX", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusBadRequest, rec.Body.String())
	}
	var body apiErrorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if body.Error != "bad_request" {
		t.Errorf("error code = %q, want %q", body.Error, "bad_request")
	}
}

func TestSearch_MissingFolder_FolderScope_BadRequest(t *testing.T) {
	t.Parallel()
	engine := &fakeEngine{}
	handler := NewImapHandlers(fixedImapResolver(engine))

	// scope omitted -- defaults to "folder",
	// so a missing folder must still be rejected.
	req := httptest.NewRequest(http.MethodGet, "/api/v1/accounts/acct1/search?q=invoice", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusBadRequest, rec.Body.String())
	}
	var body apiErrorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if body.Error != "bad_request" {
		t.Errorf("error code = %q, want %q", body.Error, "bad_request")
	}
}

func TestSearch_MissingFolder_ExplicitFolderScope_BadRequest(t *testing.T) {
	t.Parallel()
	engine := &fakeEngine{}
	handler := NewImapHandlers(fixedImapResolver(engine))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/accounts/acct1/search?q=invoice&scope=folder", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusBadRequest, rec.Body.String())
	}
}

func TestSearch_FolderScope_OK(t *testing.T) {
	t.Parallel()
	sampleDate := time.Date(2026, 7, 1, 10, 0, 0, 0, time.UTC)
	engine := &fakeEngine{
		SearchFunc: func(folder string, q imap.SearchQuery) ([]imap.SearchResult, error) {
			return []imap.SearchResult{
				{
					Folder: "INBOX",
					Message: imap.MessageSummary{
						UID: 42,
						Envelope: imap.Envelope{
							From:    []imap.Address{{Mailbox: "a", Host: "example.com"}},
							To:      []imap.Address{{Mailbox: "b", Host: "example.com"}},
							Subject: "Invoice",
							Date:    sampleDate,
						},
						Flags:          []string{`\Seen`},
						Size:           4096,
						Snippet:        "Please find the attached invoice for last month.",
						HasAttachments: true,
					},
				},
			}, nil
		},
	}
	handler := NewImapHandlers(fixedImapResolver(engine))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/accounts/acct1/search?q=invoice&folder=INBOX", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusOK, rec.Body.String())
	}

	if engine.gotFolder != "INBOX" {
		t.Errorf("Engine.Search folder = %q, want %q", engine.gotFolder, "INBOX")
	}
	if engine.gotSearchQuery.Keyword != "invoice" {
		t.Errorf("Engine.Search query.Keyword = %q, want %q", engine.gotSearchQuery.Keyword, "invoice")
	}
	if engine.gotSearchQuery.Scope != imap.SearchScopeFolder {
		t.Errorf("Engine.Search query.Scope = %q, want %q", engine.gotSearchQuery.Scope, imap.SearchScopeFolder)
	}

	var got struct {
		Results []struct {
			Folder  string `json:"folder"`
			Message struct {
				UID      uint32 `json:"uid"`
				Envelope struct {
					From    []addressJSON `json:"from"`
					Subject string        `json:"subject"`
				} `json:"envelope"`
				Flags          []string `json:"flags"`
				Size           uint32   `json:"size"`
				Snippet        string   `json:"snippet"`
				HasAttachments bool     `json:"hasAttachments"`
			} `json:"message"`
		} `json:"results"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if len(got.Results) != 1 {
		t.Fatalf("len(results) = %d, want 1", len(got.Results))
	}
	res := got.Results[0]
	if res.Folder != "INBOX" {
		t.Errorf("results[0].folder = %q, want %q", res.Folder, "INBOX")
	}
	if res.Message.UID != 42 || res.Message.Size != 4096 {
		t.Errorf("results[0].message = %+v, want uid=42 size=4096", res.Message)
	}
	if res.Message.Envelope.Subject != "Invoice" {
		t.Errorf("results[0].message.envelope.subject = %q, want %q", res.Message.Envelope.Subject, "Invoice")
	}
	if res.Message.Snippet != "Please find the attached invoice for last month." {
		t.Errorf("results[0].message.snippet = %q, want %q", res.Message.Snippet, "Please find the attached invoice for last month.")
	}
	if !res.Message.HasAttachments {
		t.Errorf("results[0].message.hasAttachments = false, want true")
	}
}

func TestSearch_AllFoldersScope_OK(t *testing.T) {
	t.Parallel()
	engine := &fakeEngine{
		SearchFunc: func(folder string, q imap.SearchQuery) ([]imap.SearchResult, error) {
			return []imap.SearchResult{
				{Folder: "INBOX", Message: imap.MessageSummary{UID: 1, Envelope: imap.Envelope{Subject: "project"}}},
				{Folder: "Archive", Message: imap.MessageSummary{UID: 5, Envelope: imap.Envelope{Subject: "project notes"}}},
			}, nil
		},
	}
	handler := NewImapHandlers(fixedImapResolver(engine))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/accounts/acct1/search?q=project&scope=all_folders", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusOK, rec.Body.String())
	}
	if engine.gotSearchQuery.Scope != imap.SearchScopeAllFolders {
		t.Errorf("Engine.Search query.Scope = %q, want %q", engine.gotSearchQuery.Scope, imap.SearchScopeAllFolders)
	}

	var got struct {
		Results []struct {
			Folder string `json:"folder"`
		} `json:"results"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if len(got.Results) != 2 {
		t.Fatalf("len(results) = %d, want 2", len(got.Results))
	}
}

func TestSearch_EmptyResults(t *testing.T) {
	t.Parallel()
	engine := &fakeEngine{
		SearchFunc: func(folder string, q imap.SearchQuery) ([]imap.SearchResult, error) {
			return []imap.SearchResult{}, nil
		},
	}
	handler := NewImapHandlers(fixedImapResolver(engine))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/accounts/acct1/search?q=nonexistent&folder=INBOX", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusOK, rec.Body.String())
	}

	var got struct {
		Results []any `json:"results"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if got.Results == nil {
		t.Errorf("results = nil, want empty array (not null)")
	}
	if len(got.Results) != 0 {
		t.Errorf("len(results) = %d, want 0", len(got.Results))
	}
}

func TestSearch_WindowMapping(t *testing.T) {
	t.Parallel()
	engine := &fakeEngine{
		SearchFunc: func(folder string, q imap.SearchQuery) ([]imap.SearchResult, error) {
			return []imap.SearchResult{}, nil
		},
	}
	handler := NewImapHandlers(fixedImapResolver(engine))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/accounts/acct1/search?q=invoice&folder=INBOX&limit=10&before=500", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusOK, rec.Body.String())
	}
	if engine.gotSearchQuery.Window.Limit != 10 {
		t.Errorf("Window.Limit = %d, want 10", engine.gotSearchQuery.Window.Limit)
	}
	if engine.gotSearchQuery.Window.Before != 500 {
		t.Errorf("Window.Before = %d, want 500", engine.gotSearchQuery.Window.Before)
	}
}

func TestSearch_EngineError_MapsThroughWriteImapError(t *testing.T) {
	t.Parallel()
	engine := &fakeEngine{
		SearchFunc: func(folder string, q imap.SearchQuery) ([]imap.SearchResult, error) {
			return nil, errMailboxNotFound
		},
	}
	handler := NewImapHandlers(fixedImapResolver(engine))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/accounts/acct1/search?q=invoice&folder=NoSuchFolder", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusNotFound, rec.Body.String())
	}
	var body apiErrorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if body.Error != "not_found" {
		t.Errorf("error code = %q, want %q", body.Error, "not_found")
	}
}

func TestCreateFolder_OK_Created(t *testing.T) {
	t.Parallel()
	engine := &fakeEngine{
		CreateFolderFunc: func(parent, name string) error {
			return nil
		},
	}
	handler := NewImapHandlers(fixedImapResolver(engine))

	body := strings.NewReader(`{"parent": "", "name": "Receipts"}`)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/accounts/acct1/folders", body)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusCreated, rec.Body.String())
	}
	if engine.gotParent != "" {
		t.Errorf("Engine.CreateFolder parent = %q, want empty", engine.gotParent)
	}
	if engine.gotName != "Receipts" {
		t.Errorf("Engine.CreateFolder name = %q, want %q", engine.gotName, "Receipts")
	}

	var respBody struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &respBody); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if respBody.Name != "Receipts" {
		t.Errorf("name = %q, want %q", respBody.Name, "Receipts")
	}
}

func TestCreateFolder_NestedUnderParent(t *testing.T) {
	t.Parallel()
	engine := &fakeEngine{
		CreateFolderFunc: func(parent, name string) error {
			return nil
		},
	}
	handler := NewImapHandlers(fixedImapResolver(engine))

	body := strings.NewReader(`{"parent": "Archive", "name": "2026"}`)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/accounts/acct1/folders", body)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusCreated, rec.Body.String())
	}
	if engine.gotParent != "Archive" {
		t.Errorf("Engine.CreateFolder parent = %q, want %q", engine.gotParent, "Archive")
	}
	if engine.gotName != "2026" {
		t.Errorf("Engine.CreateFolder name = %q, want %q", engine.gotName, "2026")
	}
}

func TestCreateFolder_EmptyName_BadRequest(t *testing.T) {
	t.Parallel()
	engine := &fakeEngine{}
	handler := NewImapHandlers(fixedImapResolver(engine))

	body := strings.NewReader(`{"parent": "", "name": ""}`)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/accounts/acct1/folders", body)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusBadRequest, rec.Body.String())
	}
	var respBody apiErrorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &respBody); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if respBody.Error != "bad_request" {
		t.Errorf("error code = %q, want %q", respBody.Error, "bad_request")
	}
}

func TestCreateFolder_OversizedName_BadRequest(t *testing.T) {
	t.Parallel()
	engine := &fakeEngine{}
	handler := NewImapHandlers(fixedImapResolver(engine))

	oversized := strings.Repeat("a", 256)
	body := strings.NewReader(`{"parent": "", "name": "` + oversized + `"}`)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/accounts/acct1/folders", body)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusBadRequest, rec.Body.String())
	}
}

func TestCreateFolder_ServerRejectsName_ConflictNotNotFound(t *testing.T) {
	t.Parallel()
	// A plain (non-sentinel) error from
	// Engine.CreateFolder -- e.g. "already exists" -- maps to 409 conflict,
	// not writeImapError's 500 internal_error default.
	engine := &fakeEngine{
		CreateFolderFunc: func(parent, name string) error {
			return errors.New("imap: NO [ALREADYEXISTS] mailbox already exists")
		},
	}
	handler := NewImapHandlers(fixedImapResolver(engine))

	body := strings.NewReader(`{"parent": "", "name": "INBOX"}`)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/accounts/acct1/folders", body)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusConflict, rec.Body.String())
	}
	var respBody apiErrorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &respBody); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if respBody.Error != "conflict" {
		t.Errorf("error code = %q, want %q", respBody.Error, "conflict")
	}
}

func TestRenameFolder_OK_NoContent(t *testing.T) {
	t.Parallel()
	engine := &fakeEngine{
		RenameFolderFunc: func(folder, newName string) error {
			return nil
		},
	}
	handler := NewImapHandlers(fixedImapResolver(engine))

	body := strings.NewReader(`{"newName": "Receipts 2026"}`)
	req := httptest.NewRequest(http.MethodPatch, "/api/v1/accounts/acct1/folders/Receipts", body)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusNoContent, rec.Body.String())
	}
	if engine.gotFolder != "Receipts" {
		t.Errorf("Engine.RenameFolder folder = %q, want %q", engine.gotFolder, "Receipts")
	}
	if engine.gotNewName != "Receipts 2026" {
		t.Errorf("Engine.RenameFolder newName = %q, want %q", engine.gotNewName, "Receipts 2026")
	}
}

func TestRenameFolder_NestedFolderPath_WildcardCapturesSlash(t *testing.T) {
	t.Parallel()
	// PATCH's {folder...} route must capture a folder name containing the
	// hierarchy delimiter (e.g. "Archive/2024") as a single path value, not
	// stop at the first "/".
	engine := &fakeEngine{
		RenameFolderFunc: func(folder, newName string) error {
			return nil
		},
	}
	handler := NewImapHandlers(fixedImapResolver(engine))

	body := strings.NewReader(`{"newName": "Archive/2025"}`)
	req := httptest.NewRequest(http.MethodPatch, "/api/v1/accounts/acct1/folders/Archive/2024", body)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusNoContent, rec.Body.String())
	}
	if engine.gotFolder != "Archive/2024" {
		t.Errorf("Engine.RenameFolder folder = %q, want %q", engine.gotFolder, "Archive/2024")
	}
}

func TestRenameFolder_ProtectedFolder_Conflict(t *testing.T) {
	t.Parallel()
	// 409 conflict with "error":
	// "protected_folder" when {folder} is a system/special-use folder.
	engine := &fakeEngine{
		RenameFolderFunc: func(folder, newName string) error {
			return &imap.ErrProtectedFolder{Folder: folder}
		},
	}
	handler := NewImapHandlers(fixedImapResolver(engine))

	body := strings.NewReader(`{"newName": "MyInbox"}`)
	req := httptest.NewRequest(http.MethodPatch, "/api/v1/accounts/acct1/folders/INBOX", body)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusConflict, rec.Body.String())
	}
	var respBody apiErrorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &respBody); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if respBody.Error != "protected_folder" {
		t.Errorf("error code = %q, want %q", respBody.Error, "protected_folder")
	}
}

func TestRenameFolder_ServerRejectsNewName_Conflict(t *testing.T) {
	t.Parallel()
	engine := &fakeEngine{
		RenameFolderFunc: func(folder, newName string) error {
			return errors.New("imap: NO [ALREADYEXISTS] mailbox already exists")
		},
	}
	handler := NewImapHandlers(fixedImapResolver(engine))

	body := strings.NewReader(`{"newName": "INBOX"}`)
	req := httptest.NewRequest(http.MethodPatch, "/api/v1/accounts/acct1/folders/Receipts", body)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusConflict, rec.Body.String())
	}
	var respBody apiErrorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &respBody); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if respBody.Error != "conflict" {
		t.Errorf("error code = %q, want %q", respBody.Error, "conflict")
	}
}

func TestDeleteFolder_OK_NoContent(t *testing.T) {
	t.Parallel()
	engine := &fakeEngine{
		DeleteFolderFunc: func(folder string) error {
			return nil
		},
	}
	handler := NewImapHandlers(fixedImapResolver(engine))

	req := httptest.NewRequest(http.MethodDelete, "/api/v1/accounts/acct1/folders/OldProject", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusNoContent, rec.Body.String())
	}
	if engine.gotFolder != "OldProject" {
		t.Errorf("Engine.DeleteFolder folder = %q, want %q", engine.gotFolder, "OldProject")
	}
}

func TestDeleteFolder_NestedFolderPath_WildcardCapturesSlash(t *testing.T) {
	t.Parallel()
	engine := &fakeEngine{
		DeleteFolderFunc: func(folder string) error {
			return nil
		},
	}
	handler := NewImapHandlers(fixedImapResolver(engine))

	req := httptest.NewRequest(http.MethodDelete, "/api/v1/accounts/acct1/folders/Archive/2024", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusNoContent, rec.Body.String())
	}
	if engine.gotFolder != "Archive/2024" {
		t.Errorf("Engine.DeleteFolder folder = %q, want %q", engine.gotFolder, "Archive/2024")
	}
}

func TestDeleteFolder_ProtectedFolder_Conflict(t *testing.T) {
	t.Parallel()
	// 409 conflict with "error":
	// "protected_folder" when {folder} is a system/special-use folder.
	engine := &fakeEngine{
		DeleteFolderFunc: func(folder string) error {
			return &imap.ErrProtectedFolder{Folder: folder}
		},
	}
	handler := NewImapHandlers(fixedImapResolver(engine))

	req := httptest.NewRequest(http.MethodDelete, "/api/v1/accounts/acct1/folders/INBOX", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusConflict, rec.Body.String())
	}
	var respBody apiErrorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &respBody); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if respBody.Error != "protected_folder" {
		t.Errorf("error code = %q, want %q", respBody.Error, "protected_folder")
	}
}

func TestDeleteFolder_NotFound(t *testing.T) {
	t.Parallel()
	engine := &fakeEngine{
		DeleteFolderFunc: func(folder string) error {
			return errMailboxNotFound
		},
	}
	handler := NewImapHandlers(fixedImapResolver(engine))

	req := httptest.NewRequest(http.MethodDelete, "/api/v1/accounts/acct1/folders/NoSuchFolder", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusNotFound, rec.Body.String())
	}
	var respBody apiErrorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &respBody); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if respBody.Error != "not_found" {
		t.Errorf("error code = %q, want %q", respBody.Error, "not_found")
	}
}

func TestSubscribeFolder_OK_NoContent(t *testing.T) {
	t.Parallel()
	engine := &fakeEngine{
		SubscribeFolderFunc: func(folder string) error {
			return nil
		},
	}
	handler := NewImapHandlers(fixedImapResolver(engine))

	req := httptest.NewRequest(http.MethodPost, "/api/v1/accounts/acct1/folders/Newsletters/subscribe", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusNoContent, rec.Body.String())
	}
	if engine.gotFolder != "Newsletters" {
		t.Errorf("Engine.SubscribeFolder folder = %q, want %q", engine.gotFolder, "Newsletters")
	}
}

func TestUnsubscribeFolder_OK_NoContent(t *testing.T) {
	t.Parallel()
	engine := &fakeEngine{
		UnsubscribeFolderFunc: func(folder string) error {
			return nil
		},
	}
	handler := NewImapHandlers(fixedImapResolver(engine))

	req := httptest.NewRequest(http.MethodPost, "/api/v1/accounts/acct1/folders/Newsletters/unsubscribe", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusNoContent, rec.Body.String())
	}
	if engine.gotFolder != "Newsletters" {
		t.Errorf("Engine.UnsubscribeFolder folder = %q, want %q", engine.gotFolder, "Newsletters")
	}
}

func TestSubscribeFolder_EngineError_MapsThroughWriteImapError(t *testing.T) {
	t.Parallel()
	engine := &fakeEngine{
		SubscribeFolderFunc: func(folder string) error {
			return &imap.ErrUnavailable{Err: errors.New("dial tcp: connection refused")}
		},
	}
	handler := NewImapHandlers(fixedImapResolver(engine))

	req := httptest.NewRequest(http.MethodPost, "/api/v1/accounts/acct1/folders/Newsletters/subscribe", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusBadGateway, rec.Body.String())
	}
}

func TestMoveMessage_InvalidUID_BadRequest(t *testing.T) {
	t.Parallel()
	engine := &fakeEngine{}
	handler := NewImapHandlers(fixedImapResolver(engine))

	body := strings.NewReader(`{"destFolder": "Trash"}`)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/accounts/acct1/folders/INBOX/messages/not-a-number/move", body)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusBadRequest, rec.Body.String())
	}
}

// Copy, permanent delete and empty trash.

func TestCopyMessage_OK_ReturnsNewUID(t *testing.T) {
	t.Parallel()
	engine := &fakeEngine{
		CopyFunc: func(folder string, uid uint32, destFolder string) (imap.DestUID, error) {
			return imap.DestUID{UID: 1042, UIDValidity: 9, Known: true}, nil
		},
	}
	handler := NewImapHandlers(fixedImapResolver(engine))

	body := strings.NewReader(`{"destFolder": "Receipts"}`)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/accounts/acct1/folders/INBOX/messages/991/copy", body)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusOK, rec.Body.String())
	}
	var respBody struct {
		NewUID *uint32 `json:"newUid"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &respBody); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if respBody.NewUID == nil || *respBody.NewUID != 1042 {
		t.Errorf("newUid = %v, want 1042", respBody.NewUID)
	}
	if engine.gotFolder != "INBOX" {
		t.Errorf("Engine.Copy folder = %q, want %q", engine.gotFolder, "INBOX")
	}
	if engine.gotUID != 991 {
		t.Errorf("Engine.Copy uid = %d, want 991", engine.gotUID)
	}
	if engine.gotDestFolder != "Receipts" {
		t.Errorf("Engine.Copy destFolder = %q, want %q", engine.gotDestFolder, "Receipts")
	}
}

func TestCopyMessage_OK_NoUIDPlusReturnsNullNewUID(t *testing.T) {
	t.Parallel()
	// newUid is null (not a guessed/stale
	// value) when the server doesn't support UIDPLUS, i.e. Engine.Copy's
	// ok == false -- same contract as the existing move endpoint.
	engine := &fakeEngine{
		CopyFunc: func(folder string, uid uint32, destFolder string) (imap.DestUID, error) {
			return imap.DestUID{}, nil
		},
	}
	handler := NewImapHandlers(fixedImapResolver(engine))

	body := strings.NewReader(`{"destFolder": "Receipts"}`)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/accounts/acct1/folders/INBOX/messages/991/copy", body)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusOK, rec.Body.String())
	}
	var respBody struct {
		NewUID *uint32 `json:"newUid"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &respBody); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if respBody.NewUID != nil {
		t.Errorf("newUid = %v, want null", *respBody.NewUID)
	}
}

func TestCopyMessage_DestFolderNotFound(t *testing.T) {
	t.Parallel()
	engine := &fakeEngine{
		CopyFunc: func(folder string, uid uint32, destFolder string) (imap.DestUID, error) {
			return imap.DestUID{}, errMailboxNotFound
		},
	}
	handler := NewImapHandlers(fixedImapResolver(engine))

	body := strings.NewReader(`{"destFolder": "NoSuchFolder"}`)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/accounts/acct1/folders/INBOX/messages/991/copy", body)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusNotFound, rec.Body.String())
	}
	var respBody apiErrorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &respBody); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if respBody.Error != "not_found" {
		t.Errorf("error code = %q, want %q", respBody.Error, "not_found")
	}
}

func TestCopyMessage_InvalidUID_BadRequest(t *testing.T) {
	t.Parallel()
	engine := &fakeEngine{}
	handler := NewImapHandlers(fixedImapResolver(engine))

	body := strings.NewReader(`{"destFolder": "Receipts"}`)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/accounts/acct1/folders/INBOX/messages/not-a-number/copy", body)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusBadRequest, rec.Body.String())
	}
}

func TestPermanentDelete_OK_NoContent(t *testing.T) {
	t.Parallel()
	engine := &fakeEngine{
		PermanentDeleteFunc: func(uid uint32) error {
			return nil
		},
	}
	handler := NewImapHandlers(fixedImapResolver(engine))

	req := httptest.NewRequest(http.MethodPost, "/api/v1/accounts/acct1/trash/messages/17/permanent-delete", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusNoContent, rec.Body.String())
	}
	if engine.gotUID != 17 {
		t.Errorf("Engine.PermanentDelete uid = %d, want 17", engine.gotUID)
	}
}

func TestPermanentDelete_InvalidUID_BadRequest(t *testing.T) {
	t.Parallel()
	engine := &fakeEngine{}
	handler := NewImapHandlers(fixedImapResolver(engine))

	req := httptest.NewRequest(http.MethodPost, "/api/v1/accounts/acct1/trash/messages/not-a-number/permanent-delete", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusBadRequest, rec.Body.String())
	}
}

func TestPermanentDelete_TrashUnresolved_MapsThroughWriteImapError(t *testing.T) {
	t.Parallel()
	// 404 unsupported_extension if Trash cannot be resolved for this
	// account (mirrors ResolveSpecialFolder's
	// existing contract).
	engine := &fakeEngine{
		PermanentDeleteFunc: func(uid uint32) error {
			return &imap.ErrUnsupported{Capability: "special-use:\\Trash"}
		},
	}
	handler := NewImapHandlers(fixedImapResolver(engine))

	req := httptest.NewRequest(http.MethodPost, "/api/v1/accounts/acct1/trash/messages/17/permanent-delete", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusNotFound, rec.Body.String())
	}
	var respBody apiErrorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &respBody); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if respBody.Error != "unsupported_extension" {
		t.Errorf("error code = %q, want %q", respBody.Error, "unsupported_extension")
	}
}

// bulkResultBody mirrors one entry of the
// POST .../messages/bulk "results" array shape.
type bulkResultBody struct {
	Folder string  `json:"folder"`
	UID    uint32  `json:"uid"`
	Error  *string `json:"error"`
	NewUID *uint32 `json:"newUid"`
}

func TestBulkAction_SetFlags_OK(t *testing.T) {
	t.Parallel()
	engine := &fakeEngine{
		BulkSetFlagsFunc: func(targets []imap.BulkTarget, add, remove []string) []imap.BulkResult {
			results := make([]imap.BulkResult, len(targets))
			for i, tgt := range targets {
				results[i] = imap.BulkResult{Folder: tgt.Folder, UID: tgt.UID}
			}
			return results
		},
	}
	handler := NewImapHandlers(fixedImapResolver(engine))

	body := strings.NewReader(`{
		"action": "set_flags",
		"targets": [{"folder": "INBOX", "uid": 101}, {"folder": "Receipts", "uid": 55}],
		"add": ["\\Seen"],
		"remove": []
	}`)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/accounts/acct1/messages/bulk", body)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusOK, rec.Body.String())
	}

	if len(engine.gotTargets) != 2 {
		t.Fatalf("Engine.BulkSetFlags targets len = %d, want 2", len(engine.gotTargets))
	}
	if engine.gotTargets[0] != (imap.BulkTarget{Folder: "INBOX", UID: 101}) {
		t.Errorf("Engine.BulkSetFlags targets[0] = %+v, want {INBOX 101}", engine.gotTargets[0])
	}
	if engine.gotTargets[1] != (imap.BulkTarget{Folder: "Receipts", UID: 55}) {
		t.Errorf("Engine.BulkSetFlags targets[1] = %+v, want {Receipts 55}", engine.gotTargets[1])
	}
	if len(engine.gotAdd) != 1 || engine.gotAdd[0] != `\Seen` {
		t.Errorf("Engine.BulkSetFlags add = %v, want [\\Seen]", engine.gotAdd)
	}

	var got struct {
		Results []bulkResultBody `json:"results"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if len(got.Results) != 2 {
		t.Fatalf("len(results) = %d, want 2", len(got.Results))
	}
	for i, r := range got.Results {
		if r.Error != nil {
			t.Errorf("results[%d].error = %q, want null", i, *r.Error)
		}
		if r.NewUID != nil {
			t.Errorf("results[%d].newUid = %v, want absent/null for set_flags", i, *r.NewUID)
		}
	}
	if got.Results[0].Folder != "INBOX" || got.Results[0].UID != 101 {
		t.Errorf("results[0] = %+v, want folder=INBOX uid=101", got.Results[0])
	}
	if got.Results[1].Folder != "Receipts" || got.Results[1].UID != 55 {
		t.Errorf("results[1] = %+v, want folder=Receipts uid=55", got.Results[1])
	}
}

func TestBulkAction_Move_OK_ReturnsNewUidPerTarget(t *testing.T) {
	t.Parallel()
	engine := &fakeEngine{
		BulkMoveFunc: func(targets []imap.BulkTarget, destFolder string) []imap.BulkResult {
			return []imap.BulkResult{
				{Folder: targets[0].Folder, UID: targets[0].UID, NewUID: 900, NewUIDKnown: true},
				{Folder: targets[1].Folder, UID: targets[1].UID, NewUIDKnown: false},
			}
		},
	}
	handler := NewImapHandlers(fixedImapResolver(engine))

	body := strings.NewReader(`{
		"action": "move",
		"targets": [{"folder": "INBOX", "uid": 101}, {"folder": "INBOX", "uid": 102}],
		"destFolder": "Archive"
	}`)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/accounts/acct1/messages/bulk", body)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusOK, rec.Body.String())
	}
	if engine.gotDestFolder != "Archive" {
		t.Errorf("Engine.BulkMove destFolder = %q, want %q", engine.gotDestFolder, "Archive")
	}

	var got struct {
		Results []bulkResultBody `json:"results"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if len(got.Results) != 2 {
		t.Fatalf("len(results) = %d, want 2", len(got.Results))
	}
	if got.Results[0].NewUID == nil || *got.Results[0].NewUID != 900 {
		t.Errorf("results[0].newUid = %v, want 900", got.Results[0].NewUID)
	}
	if got.Results[1].NewUID != nil {
		t.Errorf("results[1].newUid = %v, want null (NewUIDKnown=false, no UIDPLUS)", *got.Results[1].NewUID)
	}
}

func TestBulkAction_Delete_OK_MovesToTrash(t *testing.T) {
	t.Parallel()
	engine := &fakeEngine{
		BulkDeleteFunc: func(targets []imap.BulkTarget) []imap.BulkResult {
			return []imap.BulkResult{
				{Folder: targets[0].Folder, UID: targets[0].UID, NewUID: 900, NewUIDKnown: true},
				{Folder: targets[1].Folder, UID: targets[1].UID, NewUIDKnown: false},
			}
		},
	}
	handler := NewImapHandlers(fixedImapResolver(engine))

	body := strings.NewReader(`{
		"action": "delete",
		"targets": [{"folder": "INBOX", "uid": 101}, {"folder": "INBOX", "uid": 102}]
	}`)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/accounts/acct1/messages/bulk", body)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusOK, rec.Body.String())
	}
	if len(engine.gotTargets) != 2 {
		t.Fatalf("Engine.BulkDelete targets len = %d, want 2", len(engine.gotTargets))
	}

	var got struct {
		Results []bulkResultBody `json:"results"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if len(got.Results) != 2 {
		t.Fatalf("len(results) = %d, want 2", len(got.Results))
	}
	// BulkDelete is implemented as a move to Trash (Engine.BulkDelete), so
	// delete results carry "newUid" the same way move results do -- the
	// frontend's bulk-undo path needs the deleted message's new UID in Trash
	// to move it back.
	if got.Results[0].NewUID == nil || *got.Results[0].NewUID != 900 {
		t.Errorf("results[0].newUid = %v, want 900", got.Results[0].NewUID)
	}
	if got.Results[1].NewUID != nil {
		t.Errorf("results[1].newUid = %v, want null (NewUIDKnown=false, no UIDPLUS)", *got.Results[1].NewUID)
	}
}

func TestBulkAction_PerTargetError_StillReturns200(t *testing.T) {
	t.Parallel()
	// A 200 OK is returned even when every individual target failed --
	// the per-item error field is how failure is represented, not the HTTP
	// status.
	engine := &fakeEngine{
		BulkSetFlagsFunc: func(targets []imap.BulkTarget, add, remove []string) []imap.BulkResult {
			return []imap.BulkResult{
				{Folder: "INBOX", UID: 101, Err: nil},
				{Folder: "Receipts", UID: 55, Err: errMailboxNotFound},
			}
		},
	}
	handler := NewImapHandlers(fixedImapResolver(engine))

	body := strings.NewReader(`{
		"action": "set_flags",
		"targets": [{"folder": "INBOX", "uid": 101}, {"folder": "Receipts", "uid": 55}],
		"add": ["\\Seen"]
	}`)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/accounts/acct1/messages/bulk", body)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusOK, rec.Body.String())
	}

	var got struct {
		Results []bulkResultBody `json:"results"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if len(got.Results) != 2 {
		t.Fatalf("len(results) = %d, want 2", len(got.Results))
	}
	if got.Results[0].Error != nil {
		t.Errorf("results[0].error = %q, want null", *got.Results[0].Error)
	}
	if got.Results[1].Error == nil || *got.Results[1].Error == "" {
		t.Errorf("results[1].error = %v, want non-empty failure message", got.Results[1].Error)
	}
}

func TestBulkAction_UIDValidityChanged_ErrorCodePrefix(t *testing.T) {
	t.Parallel()
	// A stale target's error starts
	// with "uid_validity_changed"; the other targets are unaffected.
	engine := &fakeEngine{
		BulkSetFlagsFunc: func(targets []imap.BulkTarget, add, remove []string) []imap.BulkResult {
			return []imap.BulkResult{
				{Folder: "INBOX", UID: 101},
				{Folder: "Receipts", UID: 55, Err: fmt.Errorf("imap: bulk set flags: %w", &imap.ErrUIDValidityChanged{Folder: "Receipts", Want: 7, Got: 8})},
			}
		},
	}
	handler := NewImapHandlers(fixedImapResolver(engine))

	body := strings.NewReader(`{
		"action": "set_flags",
		"targets": [{"folder": "INBOX", "uid": 101}, {"folder": "Receipts", "uid": 55}],
		"add": ["\\Seen"]
	}`)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/accounts/acct1/messages/bulk", body)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusOK, rec.Body.String())
	}
	var got struct {
		Results []bulkResultBody `json:"results"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if len(got.Results) != 2 {
		t.Fatalf("len(results) = %d, want 2", len(got.Results))
	}
	if got.Results[0].Error != nil {
		t.Errorf("results[0].error = %q, want null", *got.Results[0].Error)
	}
	if got.Results[1].Error == nil || !strings.HasPrefix(*got.Results[1].Error, "uid_validity_changed: ") {
		t.Errorf("results[1].error = %v, want a string starting %q", got.Results[1].Error, "uid_validity_changed: ")
	}
}

func TestBulkAction_EmptyTargets_BadRequest(t *testing.T) {
	t.Parallel()
	engine := &fakeEngine{}
	handler := NewImapHandlers(fixedImapResolver(engine))

	body := strings.NewReader(`{"action": "set_flags", "targets": [], "add": ["\\Seen"]}`)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/accounts/acct1/messages/bulk", body)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusBadRequest, rec.Body.String())
	}
	var respBody apiErrorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &respBody); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if respBody.Error != "bad_request" {
		t.Errorf("error code = %q, want %q", respBody.Error, "bad_request")
	}
}

func TestBulkAction_TooManyTargets_BatchTooLarge(t *testing.T) {
	t.Parallel()
	// engine has no *Func fields set at all -- if the handler mistakenly
	// called any Bulk* method despite the 501-target cap, the fakeEngine
	// would panic, failing this test.
	engine := &fakeEngine{}
	handler := NewImapHandlers(fixedImapResolver(engine))

	targets := make([]map[string]any, 501)
	for i := range targets {
		targets[i] = map[string]any{"folder": "INBOX", "uid": i + 1}
	}
	reqBody, err := json.Marshal(map[string]any{
		"action":  "set_flags",
		"targets": targets,
		"add":     []string{`\Seen`},
	})
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/v1/accounts/acct1/messages/bulk", strings.NewReader(string(reqBody)))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusRequestEntityTooLarge, rec.Body.String())
	}
	var respBody apiErrorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &respBody); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if respBody.Error != "batch_too_large" {
		t.Errorf("error code = %q, want %q", respBody.Error, "batch_too_large")
	}
	if respBody.Message == "" {
		t.Errorf("message = %q, want a non-empty explanation stating the 500 cap", respBody.Message)
	}
}

func TestBulkAction_ExactlyAtCap_500Targets_OK(t *testing.T) {
	t.Parallel()
	// The cap is ">500", so exactly 500 must still be accepted.
	engine := &fakeEngine{
		BulkSetFlagsFunc: func(targets []imap.BulkTarget, add, remove []string) []imap.BulkResult {
			results := make([]imap.BulkResult, len(targets))
			for i, tgt := range targets {
				results[i] = imap.BulkResult{Folder: tgt.Folder, UID: tgt.UID}
			}
			return results
		},
	}
	handler := NewImapHandlers(fixedImapResolver(engine))

	targets := make([]map[string]any, 500)
	for i := range targets {
		targets[i] = map[string]any{"folder": "INBOX", "uid": i + 1}
	}
	reqBody, err := json.Marshal(map[string]any{
		"action":  "set_flags",
		"targets": targets,
		"add":     []string{`\Seen`},
	})
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/v1/accounts/acct1/messages/bulk", strings.NewReader(string(reqBody)))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusOK, rec.Body.String())
	}
	if len(engine.gotTargets) != 500 {
		t.Errorf("Engine.BulkSetFlags targets len = %d, want 500", len(engine.gotTargets))
	}
}

func TestBulkAction_UnknownAction_BadRequest(t *testing.T) {
	t.Parallel()
	// engine has no *Func fields set -- an unrecognized action must never
	// reach the Engine layer.
	engine := &fakeEngine{}
	handler := NewImapHandlers(fixedImapResolver(engine))

	body := strings.NewReader(`{"action": "archive", "targets": [{"folder": "INBOX", "uid": 1}]}`)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/accounts/acct1/messages/bulk", body)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusBadRequest, rec.Body.String())
	}
	var respBody apiErrorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &respBody); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if respBody.Error != "bad_request" {
		t.Errorf("error code = %q, want %q", respBody.Error, "bad_request")
	}
}

func (f *fakeEngine) EnsureSpecialFolder(ctx context.Context, kind imap.SpecialFolder) (string, error) {
	f.gotSpecialKind = kind
	if f.EnsureSpecialFolderFunc != nil {
		return f.EnsureSpecialFolderFunc(kind)
	}
	panic("fakeEngine: EnsureSpecialFolderFunc not set")
}

func (f *fakeEngine) SaveDraft(ctx context.Context, raw []byte, messageID string) (string, uint32, error) {
	f.gotRaw = raw
	if f.SaveDraftFunc != nil {
		return f.SaveDraftFunc(raw, messageID)
	}
	panic("fakeEngine: SaveDraftFunc not set")
}

func (f *fakeEngine) ReplaceDraft(ctx context.Context, oldUID uint32, raw []byte, messageID string) (string, uint32, bool, error) {
	f.gotUID = oldUID
	f.gotRaw = raw
	if f.ReplaceDraftFunc != nil {
		return f.ReplaceDraftFunc(oldUID, raw, messageID)
	}
	panic("fakeEngine: ReplaceDraftFunc not set")
}

func (f *fakeEngine) DeleteDraft(ctx context.Context, uid uint32) error {
	f.gotUID = uid
	if f.DeleteDraftFunc != nil {
		return f.DeleteDraftFunc(uid)
	}
	panic("fakeEngine: DeleteDraftFunc not set")
}

func (f *fakeEngine) SaveSentCopy(ctx context.Context, raw []byte) error {
	f.gotRaw = raw
	if f.SaveSentCopyFunc != nil {
		return f.SaveSentCopyFunc(raw)
	}
	panic("fakeEngine: SaveSentCopyFunc not set")
}

func (f *fakeEngine) ServerFilesSentMail(ctx context.Context) (bool, error) {
	if f.ServerFilesSentMailFunc != nil {
		return f.ServerFilesSentMailFunc()
	}
	panic("fakeEngine: ServerFilesSentMailFunc not set")
}

func (f *fakeEngine) FetchRaw(ctx context.Context, folder string, uid, uidValidity uint32) ([]byte, error) {
	f.gotFolder, f.gotUID, f.gotUIDValidity = folder, uid, uidValidity
	if f.FetchRawFunc != nil {
		return f.FetchRawFunc(folder, uid, uidValidity)
	}
	panic("fakeEngine: FetchRawFunc not set")
}

func (f *fakeEngine) FindFolder(ctx context.Context, name string) (string, error) {
	f.gotName = name
	if f.FindFolderFunc != nil {
		return f.FindFolderFunc(name)
	}
	panic("fakeEngine: FindFolderFunc not set")
}

func (f *fakeEngine) EnsureFolder(ctx context.Context, name string) (string, error) {
	f.gotName = name
	if f.EnsureFolderFunc != nil {
		return f.EnsureFolderFunc(name)
	}
	panic("fakeEngine: EnsureFolderFunc not set")
}

func (f *fakeEngine) AppendTo(ctx context.Context, folder string, flags []string, raw []byte) (uint32, uint32, error) {
	f.gotFolder, f.gotAdd, f.gotRaw = folder, flags, raw
	if f.AppendToFunc != nil {
		return f.AppendToFunc(folder, flags, raw)
	}
	panic("fakeEngine: AppendToFunc not set")
}

func (f *fakeEngine) MoveToDrafts(ctx context.Context, folder string, uid, uidValidity uint32) (uint32, error) {
	f.gotFolder, f.gotUID, f.gotUIDValidity = folder, uid, uidValidity
	if f.MoveToDraftsFunc != nil {
		return f.MoveToDraftsFunc(folder, uid, uidValidity)
	}
	panic("fakeEngine: MoveToDraftsFunc not set")
}

func (f *fakeEngine) DeleteUID(ctx context.Context, folder string, uid, uidValidity uint32) error {
	f.gotFolder, f.gotUID, f.gotUIDValidity = folder, uid, uidValidity
	if f.DeleteUIDFunc != nil {
		return f.DeleteUIDFunc(folder, uid, uidValidity)
	}
	panic("fakeEngine: DeleteUIDFunc not set")
}

func (f *fakeEngine) FetchPreviews(ctx context.Context, folder string, uids []uint32) (map[uint32]string, error) {
	if f.FetchPreviewsFunc != nil {
		return f.FetchPreviewsFunc(folder, uids)
	}
	panic("fakeEngine: FetchPreviewsFunc not set")
}

// The conversation index's reads are not exercised through
// this fake.

func (f *fakeEngine) MailboxState(ctx context.Context, folder string) (imap.MailboxState, error) {
	panic("fakeEngine: MailboxState not supported")
}

func (f *fakeEngine) FolderUIDs(ctx context.Context, folder string, uidValidity uint32) ([]uint32, error) {
	panic("fakeEngine: FolderUIDs not supported")
}

func (f *fakeEngine) ConversationEntries(ctx context.Context, folder string, uidValidity uint32, uids []uint32) ([]conversation.Entry, error) {
	panic("fakeEngine: ConversationEntries not supported")
}

func (f *fakeEngine) MessageFlags(ctx context.Context, folder string, uidValidity uint32, uids []uint32) (map[uint32][]string, error) {
	panic("fakeEngine: MessageFlags not supported")
}

func (f *fakeEngine) SpecialFolders(ctx context.Context) (map[imap.SpecialFolder]string, error) {
	panic("fakeEngine: SpecialFolders not supported")
}

// errorCodeCase is one row of TestErrorCodes_Writers: an error handed to
// one of the error writers, and the status and code
// the error-code contract gives it.
type errorCodeCase struct {
	name       string
	write      func(w http.ResponseWriter, r *http.Request, err error)
	err        error
	wantStatus int
	wantCode   string
}

func writeSieveErrorPlain(w http.ResponseWriter, r *http.Request, err error) {
	writeSieveError(w, r, err, false)
}

// syncBuffer is a bytes.Buffer safe for a log handler and a test to share.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// captureLog routes slog's default logger into a buffer for the rest of
// the test.
func captureLog(t *testing.T) *syncBuffer {
	t.Helper()
	buf := &syncBuffer{}
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return buf
}

// TestErrorCodes_Writers pins every error-writer row of the error-code
// contract's mail table. The 400 bad_request and
// 413 batch_too_large / sieve_not_configured rows are produced by handlers
// before any writer runs; TestErrorCodes_Handlers covers those.
func TestErrorCodes_Writers(t *testing.T) {
	notFoundFolder := &imap.ErrNotFound{Folder: "Nope", Err: errors.New("NO [NONEXISTENT] Unknown Mailbox")}
	notFoundUID := &imap.ErrNotFound{Folder: "INBOX", UID: 42}
	reauth := &imap.ErrReauthRequired{Err: errors.New("NO [AUTHENTICATIONFAILED] invalid credentials")}
	unavailable := &imap.ErrUnavailable{Err: errors.New("dial tcp 192.0.2.1:993: connection refused")}

	tests := []errorCodeCase{
		// invalid_request 400
		{"send body invalid", writeSmtpError, &smtp.ErrInvalidMessage{Reason: "from is required"}, http.StatusBadRequest, "invalid_request"},
		// not_found 404
		{"missing folder", writeImapError, fmt.Errorf("imap: list messages: select %q: %w", "Nope", notFoundFolder), http.StatusNotFound, "not_found"},
		{"missing uid", writeImapError, fmt.Errorf("imap: fetch body part: %w", notFoundUID), http.StatusNotFound, "not_found"},
		{"folder gone (events)", writeImapError, fmt.Errorf("imap: folder delta: %w", imap.ErrFolderGone), http.StatusNotFound, "not_found"},
		{"missing draft uid on discard", writeDraftError, notFoundUID, http.StatusNotFound, "not_found"},
		{"rename of a missing folder", writeFolderMutationError, notFoundFolder, http.StatusNotFound, "not_found"},
		{"missing sieve script", writeSieveErrorPlain, &sieve.ScriptRejected{Name: "x", Reason: "no such script", Code: "NONEXISTENT"}, http.StatusNotFound, "not_found"},
		// draft_gone 409 (009 contract; the 011 table is being corrected)
		{"draft replaced elsewhere", writeDraftError, &imap.ErrDraftGone{UID: 812}, http.StatusConflict, "draft_gone"},
		// unsupported_extension 404
		{"imap capability missing", writeImapError, &imap.ErrUnsupported{Capability: "UIDPLUS"}, http.StatusNotFound, "unsupported_extension"},
		{"smtp capability missing", writeSmtpError, &smtp.ErrUnsupported{Capability: "STARTTLS"}, http.StatusNotFound, "unsupported_extension"},
		{"no managesieve", writeSieveErrorPlain, &sieve.ErrUnsupported{Capability: "ManageSieve"}, http.StatusNotFound, "unsupported_extension"},
		// conflict 409
		{"folder name exists", writeFolderMutationError, errors.New("imap: create folder \"Work\": imap: NO [ALREADYEXISTS] mailbox already exists"), http.StatusConflict, "conflict"},
		// protected_folder 409
		{"protected folder (delete)", writeImapError, &imap.ErrProtectedFolder{Folder: "INBOX"}, http.StatusConflict, "protected_folder"},
		{"protected folder (rename)", writeFolderMutationError, &imap.ErrProtectedFolder{Folder: "Sent"}, http.StatusConflict, "protected_folder"},
		// uid_validity_changed 409 (012)
		{"stale uidValidity", writeImapError, &imap.ErrUIDValidityChanged{Folder: "INBOX", Want: 7, Got: 8}, http.StatusConflict, "uid_validity_changed"},
		{"stale uidValidity (wrapped)", writeImapError, fmt.Errorf("imap: set flags: %w", &imap.ErrUIDValidityChanged{Folder: "INBOX", Want: 7, Got: 8}), http.StatusConflict, "uid_validity_changed"},
		{"stale uidValidity (folder mutation)", writeFolderMutationError, &imap.ErrUIDValidityChanged{Folder: "INBOX", Want: 7, Got: 8}, http.StatusConflict, "uid_validity_changed"},
		// reauth_required 409 (was 401)
		{"imap reauth", writeImapError, reauth, http.StatusConflict, "reauth_required"},
		{"imap reauth (folder mutation)", writeFolderMutationError, reauth, http.StatusConflict, "reauth_required"},
		{"imap reauth (draft)", writeDraftError, reauth, http.StatusConflict, "reauth_required"},
		{"smtp reauth", writeSmtpError, &smtp.ErrReauthRequired{Err: errors.New("535 authentication failed")}, http.StatusConflict, "reauth_required"},
		{"sieve reauth", writeSieveErrorPlain, &sieve.ErrReauthRequired{Err: errors.New("NO authentication failed")}, http.StatusConflict, "reauth_required"},
		// payload_too_large 413
		{"composed message over 35 MiB", writeSmtpError, &smtp.ErrInvalidMessage{Reason: "compose: too large", Err: smtp.ErrMessageTooLarge}, http.StatusRequestEntityTooLarge, "payload_too_large"},
		// send_rejected 422
		{"smtp refused", writeSmtpError, &smtp.SendRejected{Rejected: map[string]string{"bob@example.com": "550 no such user"}}, http.StatusUnprocessableEntity, "send_rejected"},
		// script_rejected 422
		{"sieve refused", writeSieveErrorPlain, &sieve.ScriptRejected{Name: "x", Reason: "syntax error"}, http.StatusUnprocessableEntity, "script_rejected"},
		// imap_unavailable 502
		{"imap unreachable", writeImapError, unavailable, http.StatusBadGateway, "imap_unavailable"},
		{"connection dropped mid-command", writeImapError, fmt.Errorf("imap: set flags: %w", io.ErrUnexpectedEOF), http.StatusBadGateway, "imap_unavailable"},
		{"timeout", writeImapError, fmt.Errorf("imap: list folders: %w", context.DeadlineExceeded), http.StatusBadGateway, "imap_unavailable"},
		{"draft saved, uid unknown", writeDraftError, &imap.ErrUIDUnknown{Folder: "Drafts"}, http.StatusBadGateway, "imap_unavailable"},
		{"imap unreachable (folder mutation)", writeFolderMutationError, unavailable, http.StatusBadGateway, "imap_unavailable"},
		{"smtp unreachable", writeSmtpError, &smtp.ErrUnavailable{Err: errors.New("dial tcp: connection refused")}, http.StatusBadGateway, "imap_unavailable"},
		{"sieve unreachable", writeSieveErrorPlain, &sieve.ErrUnavailable{Err: errors.New("dial tcp: connection refused")}, http.StatusBadGateway, "imap_unavailable"},
		// internal_error 500 (was 404 not_found)
		{"decryption failure", writeImapError, errors.New("auth: decrypt imap secret: cipher: message authentication failed"), http.StatusInternalServerError, "internal_error"},
		{"database failure", writeImapError, errors.New("auth: get account: pq: connection to db.internal refused"), http.StatusInternalServerError, "internal_error"},
		{"pool closed", writeImapError, fmt.Errorf("lease: %w", pool.ErrClosed), http.StatusInternalServerError, "internal_error"},
		{"unexpected server reply", writeImapError, errors.New("imap: set flags: NO [SERVERBUG] secret-internal-detail"), http.StatusInternalServerError, "internal_error"},
		{"draft: unexpected", writeDraftError, errors.New("imap: save draft: NO [SERVERBUG] secret-internal-detail"), http.StatusInternalServerError, "internal_error"},
		{"smtp: unexpected", writeSmtpError, errors.New("smtp: secret-internal-detail"), http.StatusInternalServerError, "internal_error"},
		{"sieve: unexpected", writeSieveErrorPlain, errors.New("sieve: connect: unknown TLS mode secret-internal-detail"), http.StatusInternalServerError, "internal_error"},
	}

	logs := captureLog(t)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api/v1/accounts/acct1/x", nil)
			req.SetPathValue("accountID", "acct1")
			rec := httptest.NewRecorder()
			tt.write(rec, req, tt.err)

			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d; body = %s", rec.Code, tt.wantStatus, rec.Body.String())
			}
			var body apiErrorBody
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
			}
			if body.Error != tt.wantCode {
				t.Errorf("error = %q, want %q", body.Error, tt.wantCode)
			}
			if tt.wantStatus != http.StatusInternalServerError {
				if body.Message == "" {
					t.Error("message is empty")
				}
				return
			}
			// 500: a generic message, the detail only in the log.
			if body.Message != internalErrorMessage {
				t.Errorf("message = %q, want the generic %q", body.Message, internalErrorMessage)
			}
			if strings.Contains(rec.Body.String(), tt.err.Error()) || strings.Contains(rec.Body.String(), "secret-internal-detail") {
				t.Errorf("body leaks the internal error: %s", rec.Body.String())
			}
			if got := logs.String(); !strings.Contains(got, "accountID=acct1") || !strings.Contains(got, tt.err.Error()) {
				t.Errorf("log does not carry the account and the error; log = %s", got)
			}
		})
	}
}

// TestErrorCodes_Handlers covers the rows real handlers produce, end to
// end: request validation before any writer runs, the resolver's own
// failures, and an unknown folder answered NO by the fake IMAP server.
func TestErrorCodes_Handlers(t *testing.T) {
	t.Parallel()
	srv := imaptest.NewServer(t, imaptest.WithFolders([]imaptest.Folder{{
		Name: "INBOX", Delimiter: "/", UIDValidity: 1, RealFetch: true,
		Messages: []imaptest.Message{{UID: 1, Subject: "hello", Body: "Subject: hello\r\n\r\nhi\r\n"}},
	}}))
	defer srv.Close()
	poolResolve, _ := poolResolver(t, srv, pool.Config{})
	real := NewImapHandlers(poolResolve)

	decryptFails := NewImapHandlers(func(ctx context.Context, accountID string) (imap.Engine, error) {
		return nil, errors.New("auth: decrypt imap secret: cipher: message authentication failed")
	})
	reauthFails := NewImapHandlers(func(ctx context.Context, accountID string) (imap.Engine, error) {
		return nil, fmt.Errorf("imap: connect: login: %w", &imap.ErrReauthRequired{Err: errors.New("NO [AUTHENTICATIONFAILED]")})
	})
	sieveUnconfigured := NewSieveHandlers(&fakeManager{}, func(ctx context.Context, accountID string) (sieve.SieveConfig, error) {
		return sieve.SieveConfig{}, config.ErrSieveNotConfigured
	})
	sieveDecryptFails := NewSieveHandlers(&fakeManager{}, func(ctx context.Context, accountID string) (sieve.SieveConfig, error) {
		return sieve.SieveConfig{}, errors.New("auth: decrypt sieve secret: cipher: message authentication failed")
	})
	smtpDecryptFails := NewSmtpHandlers(&fakeSender{}, func(ctx context.Context, accountID string) (smtp.SMTPConfig, error) {
		return smtp.SMTPConfig{}, errors.New("auth: decrypt smtp secret: cipher: message authentication failed")
	}, fixedImapResolver(&fakeEngine{}), NewAccountLocks())

	bulk := func(n int) string {
		targets := make([]string, n)
		for i := range targets {
			targets[i] = fmt.Sprintf(`{"folder":"INBOX","uid":%d}`, i+1)
		}
		return `{"action":"set_flags","add":["\\Seen"],"targets":[` + strings.Join(targets, ",") + `]}`
	}

	tests := []struct {
		name       string
		handler    http.Handler
		method     string
		path       string
		body       string
		wantStatus int
		wantCode   string
	}{
		{"bad uid", real, http.MethodGet, "/api/v1/accounts/acct1/folders/INBOX/messages/abc/parts/-", "", http.StatusBadRequest, "bad_request"},
		{"bad limit", real, http.MethodGet, "/api/v1/accounts/acct1/folders/INBOX/messages?limit=0", "", http.StatusBadRequest, "bad_request"},
		{"unknown folder (SELECT NO)", real, http.MethodGet, "/api/v1/accounts/acct1/folders/Nope/messages", "", http.StatusNotFound, "not_found"},
		{"unknown folder on a body fetch", real, http.MethodGet, "/api/v1/accounts/acct1/folders/Nope/messages/1/parts/-", "", http.StatusNotFound, "not_found"},
		{"unknown uid", real, http.MethodGet, "/api/v1/accounts/acct1/folders/INBOX/messages/99/parts/-", "", http.StatusNotFound, "not_found"},
		{"move to an unknown folder", real, http.MethodPost, "/api/v1/accounts/acct1/folders/INBOX/messages/1/copy", `{"destFolder":"Nope"}`, http.StatusNotFound, "not_found"},
		{"bulk over 500", real, http.MethodPost, "/api/v1/accounts/acct1/messages/bulk", bulk(501), http.StatusRequestEntityTooLarge, "batch_too_large"},
		{"previews over 100", real, http.MethodPost, "/api/v1/accounts/acct1/folders/INBOX/previews", uidsJSON(imap.MaxPreviewUIDs + 1), http.StatusRequestEntityTooLarge, "batch_too_large"},
		{"json body over 64 KiB", real, http.MethodPatch, "/api/v1/accounts/acct1/folders/INBOX/messages/1/flags", `{"add":["` + strings.Repeat("a", maxJSONBodyBytes) + `"]}`, http.StatusRequestEntityTooLarge, "payload_too_large"},
		{"resolver: decryption failure", decryptFails, http.MethodGet, "/api/v1/accounts/acct1/folders", "", http.StatusInternalServerError, "internal_error"},
		{"resolver: reauth", reauthFails, http.MethodGet, "/api/v1/accounts/acct1/folders", "", http.StatusConflict, "reauth_required"},
		{"sieve not configured", sieveUnconfigured, http.MethodGet, "/api/v1/accounts/acct1/sieve/scripts", "", http.StatusNotFound, "sieve_not_configured"},
		{"sieve resolver: decryption failure", sieveDecryptFails, http.MethodGet, "/api/v1/accounts/acct1/sieve/scripts", "", http.StatusInternalServerError, "internal_error"},
		{"smtp resolver: decryption failure", smtpDecryptFails, http.MethodPost, "/api/v1/accounts/acct1/messages", `{"from":"alice@example.com","to":["bob@example.org"],"textBody":"hi"}`, http.StatusInternalServerError, "internal_error"},
		{"send body malformed", smtpDecryptFails, http.MethodPost, "/api/v1/accounts/acct1/messages", `{`, http.StatusBadRequest, "invalid_request"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(tt.method, tt.path, strings.NewReader(tt.body))
			rec := httptest.NewRecorder()
			tt.handler.ServeHTTP(rec, req)

			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d; body = %s", rec.Code, tt.wantStatus, rec.Body.String())
			}
			var body apiErrorBody
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
			}
			if body.Error != tt.wantCode {
				t.Errorf("error = %q, want %q", body.Error, tt.wantCode)
			}
			if tt.wantStatus == http.StatusInternalServerError && (body.Message != internalErrorMessage || strings.Contains(rec.Body.String(), "cipher")) {
				t.Errorf("500 body = %s, want only the generic message", rec.Body.String())
			}
		})
	}
}

// noFlushWriter is a ResponseWriter that cannot stream.
type noFlushWriter struct{ rec *httptest.ResponseRecorder }

func (n noFlushWriter) Header() http.Header         { return n.rec.Header() }
func (n noFlushWriter) Write(b []byte) (int, error) { return n.rec.Write(b) }
func (n noFlushWriter) WriteHeader(status int)      { n.rec.WriteHeader(status) }

// TestEvents_InternalErrorCode: the events route's 500 uses the shared
// internal_error code, not "internal" (C4).
func TestEvents_InternalErrorCode(t *testing.T) {
	t.Parallel()
	mux := http.NewServeMux()
	mux.Handle("GET /api/v1/accounts/{accountID}/events", NewEventsHandler(newFakeLiveEvents(), staticLiveResolver))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(noFlushWriter{rec}, httptest.NewRequest(http.MethodGet, "/api/v1/accounts/acct1/events?folder=INBOX", nil))

	var body apiErrorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if rec.Code != http.StatusInternalServerError || body.Error != "internal_error" || body.Message != internalErrorMessage {
		t.Fatalf("got %d %s, want 500 internal_error with the generic message", rec.Code, rec.Body.String())
	}
}

// TestListFolders_OneList: GET folders resolves specialFolders from the
// LIST it already fetched, so the server sees exactly one LIST.
// Trash resolves by SPECIAL-USE, Archive by name.
func TestListFolders_OneList(t *testing.T) {
	t.Parallel()
	srv := imaptest.NewServer(t, imaptest.WithFolders([]imaptest.Folder{
		{Name: "INBOX", Delimiter: "/", UIDValidity: 1},
		{Name: "Bin", Delimiter: "/", Attributes: []string{`\Trash`}, UIDValidity: 2},
		{Name: "Archive", Delimiter: "/", UIDValidity: 3},
	}))
	defer srv.Close()
	poolResolve, _ := poolResolver(t, srv, pool.Config{})
	handler := NewImapHandlers(poolResolve)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/accounts/acct1/folders", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body = %s", rec.Code, rec.Body.String())
	}
	var got struct {
		Folders        []struct{ Name string } `json:"folders"`
		SpecialFolders struct {
			Trash   *string `json:"trash"`
			Archive *string `json:"archive"`
		} `json:"specialFolders"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if len(got.Folders) != 3 {
		t.Errorf("len(folders) = %d, want 3", len(got.Folders))
	}
	if got.SpecialFolders.Trash == nil || *got.SpecialFolders.Trash != "Bin" {
		t.Errorf("specialFolders.trash = %v, want \"Bin\"", got.SpecialFolders.Trash)
	}
	if got.SpecialFolders.Archive == nil || *got.SpecialFolders.Archive != "Archive" {
		t.Errorf("specialFolders.archive = %v, want \"Archive\"", got.SpecialFolders.Archive)
	}
	if n := srv.CountCommand("LIST"); n != 1 {
		t.Errorf("LIST sent %d times, want 1 (commands: %v)", n, srv.Commands())
	}
}

// TestSearch_AllFoldersCursor: with scope=all_folders, before is
// "folder:uid" (split at the last colon); anything else is 400
// bad_request. scope=folder keeps its numeric UID cursor.
func TestSearch_AllFoldersCursor(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		query      string
		wantStatus int
		wantAfter  *imap.SearchCursor
		wantBefore uint32
	}{
		{"folder:uid", "scope=all_folders&limit=5&before=Archive%3A42", http.StatusOK, &imap.SearchCursor{Folder: "Archive", UID: 42}, 0},
		{"folder name with a colon", "scope=all_folders&before=Lists%3A2026%3A7", http.StatusOK, &imap.SearchCursor{Folder: "Lists:2026", UID: 7}, 0},
		{"no cursor", "scope=all_folders&limit=5", http.StatusOK, nil, 0},
		{"bare uid", "scope=all_folders&before=42", http.StatusBadRequest, nil, 0},
		{"empty folder", "scope=all_folders&before=%3A42", http.StatusBadRequest, nil, 0},
		{"empty uid", "scope=all_folders&before=INBOX%3A", http.StatusBadRequest, nil, 0},
		{"zero uid", "scope=all_folders&before=INBOX%3A0", http.StatusBadRequest, nil, 0},
		{"non-numeric uid", "scope=all_folders&before=INBOX%3Aabc", http.StatusBadRequest, nil, 0},
		{"folder scope keeps uid cursor", "folder=INBOX&before=500", http.StatusOK, nil, 500},
		{"folder scope rejects folder:uid", "folder=INBOX&before=INBOX%3A5", http.StatusBadRequest, nil, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			engine := &fakeEngine{
				SearchFunc: func(folder string, q imap.SearchQuery) ([]imap.SearchResult, error) {
					return []imap.SearchResult{}, nil
				},
			}
			handler := NewImapHandlers(fixedImapResolver(engine))
			req := httptest.NewRequest(http.MethodGet, "/api/v1/accounts/acct1/search?q=x&"+tt.query, nil)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d; body = %s", rec.Code, tt.wantStatus, rec.Body.String())
			}
			if tt.wantStatus != http.StatusOK {
				var body struct {
					Error string `json:"error"`
				}
				if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body.Error != "bad_request" {
					t.Errorf("body = %s, want error bad_request", rec.Body.String())
				}
				return
			}
			got := engine.gotSearchQuery
			if (got.After == nil) != (tt.wantAfter == nil) || (got.After != nil && *got.After != *tt.wantAfter) {
				t.Errorf("After = %+v, want %+v", got.After, tt.wantAfter)
			}
			if got.Window.Before != tt.wantBefore {
				t.Errorf("Window.Before = %d, want %d", got.Window.Before, tt.wantBefore)
			}
		})
	}
}

// uidsTestServer is an INBOX with UIDVALIDITY 7 holding UIDs 3, 5 and 8,
// dated so that UID order and date order differ: by date 5 > 3 > 8, by
// arrival (UID) 8 > 5 > 3. withSort adds SORT to the capabilities.
func uidsTestServer(t *testing.T, withSort bool) *imaptest.Server {
	t.Helper()
	day := func(d int) time.Time { return time.Date(2026, 1, d, 9, 0, 0, 0, time.UTC) }
	msg := func(uid uint32, date time.Time) imaptest.Message {
		subject := fmt.Sprintf("message %d", uid)
		return imaptest.Message{
			UID: uid, Subject: subject, Date: date, From: []string{"alice@example.com"},
			Body: "Subject: " + subject + "\r\nContent-Type: text/plain\r\n\r\npreview text\r\n",
		}
	}
	opts := []imaptest.Option{imaptest.WithFolders([]imaptest.Folder{{
		Name: "INBOX", Delimiter: "/", UIDValidity: 7, RealFetch: true,
		Messages: []imaptest.Message{msg(3, day(2)), msg(5, day(3)), msg(8, day(1))},
	}})}
	if withSort {
		opts = append(opts, imaptest.WithCapabilities(append(append([]string{}, imaptest.DefaultCapabilities...), "SORT")))
	}
	srv := imaptest.NewServer(t, opts...)
	t.Cleanup(srv.Close)
	return srv
}

// listResponseJSON is the list response's shape, both forms.
type listResponseJSON struct {
	Messages []struct {
		UID            uint32 `json:"uid"`
		Snippet        string `json:"snippet"`
		PreviewPending bool   `json:"previewPending"`
	} `json:"messages"`
	UIDValidity *uint32 `json:"uidValidity"`
}

func getList(t *testing.T, handler http.Handler, query string) (*httptest.ResponseRecorder, listResponseJSON) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/accounts/acct1/folders/INBOX/messages"+query, nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	var got listResponseJSON
	if rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
		}
	}
	return rec, got
}

func listUIDs(got listResponseJSON) []uint32 {
	out := make([]uint32, 0, len(got.Messages))
	for _, m := range got.Messages {
		out = append(out, m.UID)
	}
	return out
}

func uidList(from, n int) string {
	parts := make([]string, n)
	for i := range parts {
		parts[i] = strconv.Itoa(from + i)
	}
	return strings.Join(parts, ",")
}

// TestListMessages_ByUIDs: the `uids` rows of
// docs/api/messages.md#test-vectors-message-identity
// plus the validation edges,
// through the handler against the fake IMAP server.
func TestListMessages_ByUIDs(t *testing.T) {
	t.Parallel()
	srv := uidsTestServer(t, true)
	poolResolve, _ := poolResolver(t, srv, pool.Config{})
	handler := NewImapHandlers(poolResolve)

	tests := []struct {
		name       string
		query      string
		wantStatus int
		wantUIDs   []uint32
	}{
		{"vector: existing in list order, missing omitted", "?uids=5,3,9", http.StatusOK, []uint32{5, 3}},
		{"date order, not request or UID order", "?uids=8,3,5", http.StatusOK, []uint32{5, 3, 8}},
		{"duplicates collapse", "?uids=3,5,3,5", http.StatusOK, []uint32{5, 3}},
		{"none exist", "?uids=1,2", http.StatusOK, []uint32{}},
		{"exactly 100", "?uids=" + uidList(1, 100), http.StatusOK, []uint32{5, 3, 8}},
		{"vector: empty", "?uids=", http.StatusBadRequest, nil},
		{"vector: with limit", "?uids=1&limit=10", http.StatusBadRequest, nil},
		{"with before", "?uids=1&before=10", http.StatusBadRequest, nil},
		{"with beforeDate", "?uids=1&beforeDate=2026-01-02T09%3A00%3A00Z", http.StatusBadRequest, nil},
		{"vector: 101 uids", "?uids=" + uidList(1, 101), http.StatusBadRequest, nil},
		{"non-numeric", "?uids=5,abc", http.StatusBadRequest, nil},
		{"empty element", "?uids=5,,3", http.StatusBadRequest, nil},
		{"trailing comma", "?uids=5,", http.StatusBadRequest, nil},
		{"zero", "?uids=0", http.StatusBadRequest, nil},
		{"negative", "?uids=-5", http.StatusBadRequest, nil},
		{"over 32 bits", "?uids=4294967296", http.StatusBadRequest, nil},
		{"repeated parameter", "?uids=5&uids=3", http.StatusBadRequest, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec, got := getList(t, handler, tt.query)
			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d; body = %s", rec.Code, tt.wantStatus, rec.Body.String())
			}
			if tt.wantStatus != http.StatusOK {
				var body apiErrorBody
				if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
					t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
				}
				if body.Error != "bad_request" {
					t.Errorf("error = %q, want bad_request", body.Error)
				}
				return
			}
			if uids := listUIDs(got); fmt.Sprint(uids) != fmt.Sprint(tt.wantUIDs) {
				t.Errorf("messages = %v, want %v", uids, tt.wantUIDs)
			}
			if got.UIDValidity == nil || *got.UIDValidity != 7 {
				t.Errorf("uidValidity = %v, want 7", got.UIDValidity)
			}
		})
	}
}

// TestListMessages_ByUIDs_ArrivalOrderWithoutSort: a server without SORT
// lists newest arrival first, so uids= returns UID descending too.
func TestListMessages_ByUIDs_ArrivalOrderWithoutSort(t *testing.T) {
	t.Parallel()
	srv := uidsTestServer(t, false)
	poolResolve, _ := poolResolver(t, srv, pool.Config{})
	handler := NewImapHandlers(poolResolve)

	rec, got := getList(t, handler, "?uids=3,8,5,9")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body = %s", rec.Code, rec.Body.String())
	}
	if uids := listUIDs(got); fmt.Sprint(uids) != fmt.Sprint([]uint32{8, 5, 3}) {
		t.Errorf("messages = %v, want [8 5 3]", uids)
	}
	if n := srv.CountCommand("UID SORT"); n != 0 {
		t.Errorf("UID SORT sent %d times to a server without SORT", n)
	}
}

// TestListMessages_ByUIDs_DeferredPreviews: previews=deferred applies to
// uids= as to the plain list.
func TestListMessages_ByUIDs_DeferredPreviews(t *testing.T) {
	t.Parallel()
	srv := uidsTestServer(t, true)
	poolResolve, _ := poolResolver(t, srv, pool.Config{})
	handler := NewImapHandlers(poolResolve)

	rec, got := getList(t, handler, "?uids=5,3&previews=deferred")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body = %s", rec.Code, rec.Body.String())
	}
	if len(got.Messages) != 2 {
		t.Fatalf("len(messages) = %d, want 2; body = %s", len(got.Messages), rec.Body.String())
	}
	for _, m := range got.Messages {
		if !m.PreviewPending || m.Snippet != "" {
			t.Errorf("message %d: previewPending %v, snippet %q; want true, empty", m.UID, m.PreviewPending, m.Snippet)
		}
	}

	rec, got = getList(t, handler, "?uids=5")
	if rec.Code != http.StatusOK || len(got.Messages) != 1 {
		t.Fatalf("inline: status %d, body %s", rec.Code, rec.Body.String())
	}
	if m := got.Messages[0]; m.PreviewPending || m.Snippet == "" {
		t.Errorf("inline: previewPending %v, snippet %q; want false, non-empty", m.PreviewPending, m.Snippet)
	}
}

// TestListMessages_UIDValidity: the plain list carries the folder's
// uidValidity on every request, and an empty folder reports it too. (A
// lease resets the selection, so the already-selected path is covered in
// internal/imap's TestFetchMessagesByUID_UIDValidityWhenAlreadySelected.)
func TestListMessages_UIDValidity(t *testing.T) {
	t.Parallel()
	srv := uidsTestServer(t, true)
	poolResolve, _ := poolResolver(t, srv, pool.Config{})
	handler := NewImapHandlers(poolResolve)

	for i := range 2 {
		rec, got := getList(t, handler, "?limit=10")
		if rec.Code != http.StatusOK {
			t.Fatalf("request %d: status = %d, want 200; body = %s", i, rec.Code, rec.Body.String())
		}
		if got.UIDValidity == nil || *got.UIDValidity != 7 {
			t.Errorf("request %d: uidValidity = %v, want 7", i, got.UIDValidity)
		}
		if uids := listUIDs(got); fmt.Sprint(uids) != fmt.Sprint([]uint32{5, 3, 8}) {
			t.Errorf("request %d: messages = %v, want [5 3 8]", i, uids)
		}
	}

	// An empty folder still reports its UIDVALIDITY.
	empty := imaptest.NewServer(t, imaptest.WithFolders([]imaptest.Folder{{
		Name: "INBOX", Delimiter: "/", UIDValidity: 11, RealFetch: true,
	}}))
	t.Cleanup(empty.Close)
	emptyResolve, _ := poolResolver(t, empty, pool.Config{})
	rec, got := getList(t, NewImapHandlers(emptyResolve), "")
	if rec.Code != http.StatusOK {
		t.Fatalf("empty folder: status = %d; body = %s", rec.Code, rec.Body.String())
	}
	if got.UIDValidity == nil || *got.UIDValidity != 11 || len(got.Messages) != 0 {
		t.Errorf("empty folder: uidValidity = %v, messages = %v; want 11, []", got.UIDValidity, listUIDs(got))
	}
}

// identityServer is an IMAP server for the message-identity action vectors: INBOX
// (UIDVALIDITY inbox) with UIDs 1 and 2, Archive (9) with UID 4, Trash (5)
// with UID 6. Requests go through a real pooled Session.
func identityServer(t *testing.T, inbox uint32) (*imaptest.Server, http.Handler) {
	t.Helper()
	msg := func(uid uint32, subject string) imaptest.Message {
		return imaptest.Message{
			UID: uid, Subject: subject, From: []string{"alice@example.com"},
			Body: "Subject: " + subject + "\r\nContent-Type: text/plain\r\n\r\nhello\r\n",
		}
	}
	srv := imaptest.NewServer(t, imaptest.WithFolders([]imaptest.Folder{
		{Name: "INBOX", Delimiter: "/", UIDValidity: inbox, RealFetch: true, Messages: []imaptest.Message{msg(1, "one"), msg(2, "two")}},
		{Name: "Archive", Delimiter: "/", UIDValidity: 9, RealFetch: true, Messages: []imaptest.Message{msg(4, "four")}},
		{Name: "Trash", Delimiter: "/", UIDValidity: 5, RealFetch: true, Messages: []imaptest.Message{msg(6, "six")}},
	}))
	t.Cleanup(srv.Close)
	resolve, _ := poolResolver(t, srv, pool.Config{})
	return srv, NewImapHandlers(resolve)
}

func serve(handler http.Handler, method, path, body string) *httptest.ResponseRecorder {
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, r)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

// mutatingIMAPVerbs are the commands that change a mailbox's messages.
var mutatingIMAPVerbs = []string{"STORE", "UID STORE", "MOVE", "UID MOVE", "COPY", "UID COPY", "EXPUNGE", "UID EXPUNGE"}

func assertNothingSent(t *testing.T, srv *imaptest.Server) {
	t.Helper()
	for _, verb := range mutatingIMAPVerbs {
		if n := srv.CountCommand(verb); n != 0 {
			t.Errorf("%s sent %d time(s), want 0", verb, n)
		}
	}
}

func assertUIDValidityChangedBody(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409; body = %s", rec.Code, rec.Body.String())
	}
	var body apiErrorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if body.Error != "uid_validity_changed" {
		t.Errorf("error = %q, want uid_validity_changed", body.Error)
	}
}

// TestMessageIdentityVectors_Flags: the flags rows of the message-identity
// contract's test vector table.
func TestMessageIdentityVectors_Flags(t *testing.T) {
	t.Parallel()
	const path = "/api/v1/accounts/acct1/folders/INBOX/messages/1/flags"
	tests := []struct {
		name       string
		inbox      uint32
		body       string
		wantStatus int
		wantStores int
	}{
		{"matching uidValidity", 7, `{"add":["\\Flagged"],"remove":[],"uidValidity":7}`, http.StatusNoContent, 1},
		{"stale uidValidity", 8, `{"add":["\\Flagged"],"remove":[],"uidValidity":7}`, http.StatusConflict, 0},
		{"no uidValidity", 8, `{"add":["\\Flagged"],"remove":[]}`, http.StatusNoContent, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv, handler := identityServer(t, tt.inbox)
			rec := serve(handler, http.MethodPatch, path, tt.body)
			if tt.wantStatus == http.StatusConflict {
				assertUIDValidityChangedBody(t, rec)
				assertNothingSent(t, srv)
				return
			}
			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d; body = %s", rec.Code, tt.wantStatus, rec.Body.String())
			}
			if n := srv.CountCommand("UID STORE"); n != tt.wantStores {
				t.Errorf("UID STORE sent %d time(s), want %d", n, tt.wantStores)
			}
		})
	}
}

// destUIDJSON is the move/copy response.
type destUIDJSON struct {
	NewUID      *uint32 `json:"newUid"`
	UIDValidity *uint32 `json:"uidValidity"`
}

// TestMessageIdentityVectors_MoveCopy: move (the row in
// docs/api/messages.md#test-vectors-message-identity) and copy
// return the destination's uidValidity next to newUid; a stale source
// value is 409 with nothing sent.
func TestMessageIdentityVectors_MoveCopy(t *testing.T) {
	t.Parallel()
	for _, action := range []string{"move", "copy"} {
		t.Run(action, func(t *testing.T) {
			path := "/api/v1/accounts/acct1/folders/INBOX/messages/1/" + action

			srv, handler := identityServer(t, 7)
			rec := serve(handler, http.MethodPost, path, `{"destFolder":"Archive","uidValidity":7}`)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200; body = %s", rec.Code, rec.Body.String())
			}
			var got destUIDJSON
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
			}
			if got.NewUID == nil || got.UIDValidity == nil || *got.UIDValidity != 9 {
				t.Errorf("response = %s, want newUid set and uidValidity 9", rec.Body.String())
			}
			if len(srv.MessagesIn("Archive")) != 2 {
				t.Errorf("Archive holds %d messages, want 2", len(srv.MessagesIn("Archive")))
			}

			srv, handler = identityServer(t, 8)
			assertUIDValidityChangedBody(t, serve(handler, http.MethodPost, path, `{"destFolder":"Archive","uidValidity":7}`))
			assertNothingSent(t, srv)
		})
	}
}

// TestMessageIdentityVectors_MoveWithoutUIDPlus: no COPYUID, so newUid is
// null and uidValidity is absent.
func TestMessageIdentityVectors_MoveWithoutUIDPlus(t *testing.T) {
	t.Parallel()
	engine := &fakeEngine{
		MoveFunc: func(folder string, uid uint32, destFolder string) (imap.DestUID, error) {
			return imap.DestUID{}, nil
		},
	}
	handler := NewImapHandlers(fixedImapResolver(engine))
	rec := serve(handler, http.MethodPost, "/api/v1/accounts/acct1/folders/INBOX/messages/1/move", `{"destFolder":"Archive","uidValidity":7}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body = %s", rec.Code, rec.Body.String())
	}
	if got := strings.TrimSpace(rec.Body.String()); got != `{"newUid":null}` {
		t.Errorf("body = %s, want {\"newUid\":null}", got)
	}
	if engine.gotUIDValidity != 7 {
		t.Errorf("Engine.Move uidValidity = %d, want 7", engine.gotUIDValidity)
	}
}

// TestMessageIdentityVectors_PermanentDelete: the body is optional; when
// given, its uidValidity is Trash's.
func TestMessageIdentityVectors_PermanentDelete(t *testing.T) {
	t.Parallel()
	const path = "/api/v1/accounts/acct1/trash/messages/6/permanent-delete"
	tests := []struct {
		name       string
		body       string
		wantStatus int
	}{
		{"no body", "", http.StatusNoContent},
		{"empty object", `{}`, http.StatusNoContent},
		{"matching Trash uidValidity", `{"uidValidity":5}`, http.StatusNoContent},
		{"stale uidValidity", `{"uidValidity":7}`, http.StatusConflict},
		{"malformed body", `{"uidValidity":`, http.StatusBadRequest},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv, handler := identityServer(t, 7)
			rec := serve(handler, http.MethodPost, path, tt.body)
			switch tt.wantStatus {
			case http.StatusConflict:
				assertUIDValidityChangedBody(t, rec)
				assertNothingSent(t, srv)
			case http.StatusNoContent:
				if rec.Code != tt.wantStatus {
					t.Fatalf("status = %d, want %d; body = %s", rec.Code, tt.wantStatus, rec.Body.String())
				}
				if n := len(srv.MessagesIn("Trash")); n != 0 {
					t.Errorf("Trash holds %d messages, want 0", n)
				}
			default:
				if rec.Code != tt.wantStatus {
					t.Fatalf("status = %d, want %d; body = %s", rec.Code, tt.wantStatus, rec.Body.String())
				}
				assertNothingSent(t, srv)
			}
		})
	}
}

// bulkResultJSON is one entry of the bulk response.
type bulkResultJSON struct {
	Folder      string  `json:"folder"`
	UID         uint32  `json:"uid"`
	Error       *string `json:"error"`
	NewUID      *uint32 `json:"newUid"`
	UIDValidity *uint32 `json:"uidValidity"`
}

func postBulk(t *testing.T, handler http.Handler, body string) []bulkResultJSON {
	t.Helper()
	rec := serve(handler, http.MethodPost, "/api/v1/accounts/acct1/messages/bulk", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body = %s", rec.Code, rec.Body.String())
	}
	var got struct {
		Results []bulkResultJSON `json:"results"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	return got.Results
}

// TestMessageIdentityVectors_Bulk: the bulk row (A current, B stale), for
// every action; move and delete results carry the destination's
// uidValidity next to newUid.
func TestMessageIdentityVectors_Bulk(t *testing.T) {
	t.Parallel()
	// A: INBOX uid 1 under 7 (current). B: Archive uid 4 under 7, but
	// Archive is 9.
	const targets = `[{"folder":"INBOX","uid":1,"uidValidity":7},{"folder":"Archive","uid":4,"uidValidity":7}]`
	tests := []struct {
		action   string
		body     string
		destUIDV uint32 // 0: no newUid in results
	}{
		{"set_flags", `{"action":"set_flags","add":["\\Flagged"],"remove":[],"targets":` + targets + `}`, 0},
		{"move", `{"action":"move","destFolder":"Trash","targets":` + targets + `}`, 5},
		{"delete", `{"action":"delete","targets":` + targets + `}`, 5},
	}
	for _, tt := range tests {
		t.Run(tt.action, func(t *testing.T) {
			srv, handler := identityServer(t, 7)
			results := postBulk(t, handler, tt.body)
			if len(results) != 2 {
				t.Fatalf("results = %+v, want 2", results)
			}
			a, b := results[0], results[1]
			if a.Error != nil {
				t.Errorf("A error = %q, want null", *a.Error)
			}
			if b.Error == nil || !strings.HasPrefix(*b.Error, "uid_validity_changed") {
				t.Errorf("B error = %v, want a uid_validity_changed prefix", b.Error)
			}
			if tt.destUIDV != 0 {
				if a.NewUID == nil || a.UIDValidity == nil || *a.UIDValidity != tt.destUIDV {
					t.Errorf("A = %+v, want newUid set and uidValidity %d", a, tt.destUIDV)
				}
			} else if a.UIDValidity != nil {
				t.Errorf("set_flags A uidValidity = %d, want absent", *a.UIDValidity)
			}
			if b.UIDValidity != nil {
				t.Errorf("B uidValidity = %d, want absent (nothing moved)", *b.UIDValidity)
			}
			// B's folder untouched.
			archive := srv.MessagesIn("Archive")
			if len(archive) != 1 {
				t.Fatalf("Archive holds %d messages, want 1", len(archive))
			}
			for _, f := range archive[0].Flags {
				if f == `\Flagged` || f == `\Deleted` {
					t.Errorf("Archive uid 4 flags = %v, want unchanged", archive[0].Flags)
				}
			}
		})
	}
}

// TestMessageIdentityVectors_SearchResults: every search result carries
// its folder's uidValidity.
func TestMessageIdentityVectors_SearchResults(t *testing.T) {
	t.Parallel()
	_, handler := identityServer(t, 7)
	rec := serve(handler, http.MethodGet, "/api/v1/accounts/acct1/search?q=alice&scope=all_folders", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body = %s", rec.Code, rec.Body.String())
	}
	var got struct {
		Results []struct {
			Folder      string  `json:"folder"`
			UIDValidity *uint32 `json:"uidValidity"`
		} `json:"results"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	want := map[string]uint32{"INBOX": 7, "Archive": 9, "Trash": 5}
	if len(got.Results) != 4 {
		t.Fatalf("results = %d, want 4; body = %s", len(got.Results), rec.Body.String())
	}
	for _, r := range got.Results {
		if r.UIDValidity == nil {
			t.Errorf("%s result uidValidity absent, want %d", r.Folder, want[r.Folder])
		} else if *r.UIDValidity != want[r.Folder] {
			t.Errorf("%s result uidValidity = %d, want %d", r.Folder, *r.UIDValidity, want[r.Folder])
		}
	}
}

// The fake keeps no keywords, so a list never runs the mute check on it.
func (f *fakeEngine) FolderKeywords(ctx context.Context, folder string) (bool, error) {
	return false, nil
}

func (f *fakeEngine) UnseenUIDs(ctx context.Context, folder string, uidValidity, fromUID uint32) ([]uint32, uint32, error) {
	panic("fakeEngine: UnseenUIDs not supported")
}

func (f *fakeEngine) ReplyIDs(ctx context.Context, folder string, uidValidity uint32, uids []uint32) (map[uint32][]string, error) {
	panic("fakeEngine: ReplyIDs not supported")
}

func (f *fakeEngine) ConversationFolders(ctx context.Context) ([]string, error) {
	panic("fakeEngine: ConversationFolders not supported")
}

func (f *fakeEngine) MutedIDs(ctx context.Context, folder string, ids []string) ([]string, error) {
	panic("fakeEngine: MutedIDs not supported")
}
