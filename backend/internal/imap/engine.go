package imap

import (
	"context"
	"io"
	"strings"
	"time"

	"github.com/eigenpost/webmail/backend/internal/conversation"
)

// Engine is the IMAP-facing capability this package exposes. Callers obtain an
// Engine per authenticated account session; all methods are safe to call
// concurrently for the same Engine (internally serialized per Research §2), and
// all methods respect ctx cancellation per Research §3.
type Engine interface {
	// Connect establishes (or re-establishes) the IMAP connection and performs
	// authentication + capability discovery. Idempotent: safe to call again
	// after ErrUnavailable/ErrReauthRequired to retry with fresh credentials.
	Connect(ctx context.Context, cfg SessionConfig) error

	// Close releases the underlying connection. Safe to call on an
	// already-closed or never-connected Engine.
	Close(ctx context.Context) error

	// ListFolders returns the full folder list for the connected account,
	// and whether the server was asked for subscription state (LIST RETURN
	// (SUBSCRIBED)); when false, "\Subscribed" is never present and its
	// absence does not mean "not subscribed".
	ListFolders(ctx context.Context) ([]Folder, bool, error)

	// ListMessages returns message summaries for the given folder, most
	// recent first, bounded by the given window, and the folder's
	// UIDVALIDITY. Selecting the folder is an internal implementation
	// detail (SELECT/EXAMINE) triggered as needed.
	ListMessages(ctx context.Context, folder string, window FetchWindow) ([]MessageSummary, uint32, error)

	// FetchMessagesByUID returns the summaries of exactly uids (1 to
	// MaxFetchUIDs) in ListMessages' order, omitting UIDs that don't exist,
	// and the folder's UIDVALIDITY.
	FetchMessagesByUID(ctx context.Context, folder string, uids []uint32, deferPreviews bool) ([]MessageSummary, uint32, error)

	// FetchBodyPart streams a single MIME part, its transfer encoding
	// removed (or the whole message as stored when partPath is "" or "-"),
	// of one message, never setting \Seen. The
	// returned io.ReadCloser streams directly from the IMAP literal per
	// Research §4; callers MUST Close it. An unknown or container part path
	// is ErrNotFound; a non-zero uidValidity is checked like SetFlags'.
	FetchBodyPart(ctx context.Context, folder string, uid, uidValidity uint32, partPath string) (io.ReadCloser, BodyPartMeta, error)

	// FetchStructure returns one message's decoded headers and MIME parts
	// with each part's role and the text/HTML bodies to show
	// (structure.go). Never sets \Seen. A
	// non-zero uidValidity is checked like SetFlags'; a missing UID is
	// ErrNotFound.
	FetchStructure(ctx context.Context, folder string, uid, uidValidity uint32) (MessageStructure, error)

	// RecentEnvelopes returns the ENVELOPE addresses of the newest limit
	// messages in folder, newest first, for address suggestions.
	RecentEnvelopes(ctx context.Context, folder string, limit int) ([]EnvelopeAddresses, error)

	// MailboxState, FolderUIDs, ConversationEntries, MessageFlags and
	// SpecialFolders feed the conversation index; see conversations.go.
	MailboxState(ctx context.Context, folder string) (MailboxState, error)
	FolderUIDs(ctx context.Context, folder string, uidValidity uint32) ([]uint32, error)
	ConversationEntries(ctx context.Context, folder string, uidValidity uint32, uids []uint32) ([]conversation.Entry, error)
	MessageFlags(ctx context.Context, folder string, uidValidity uint32, uids []uint32) (map[uint32][]string, error)
	SpecialFolders(ctx context.Context) (map[SpecialFolder]string, error)

	// Capabilities returns the cached capability set from the last connect,
	// for API-layer diagnostics / feature-gating decisions (Research §6).
	Capabilities(ctx context.Context) (map[string]bool, error)

	// SetFlags adds/removes IMAP flags on one message (e.g. `add: ["\Seen"]`
	// to mark read, `remove: ["\Seen"]` to mark unread). Either slice may be
	// empty but not both. A non-zero uidValidity is the folder's UIDVALIDITY
	// the caller read uid under: when the folder now reports another one,
	// nothing is sent and ErrUIDValidityChanged is returned, since the UID
	// may now name another message. 0 skips the check. The same parameter on Move, Copy
	// and PermanentDelete (Trash's), and BulkTarget.UIDValidity, work alike.
	SetFlags(ctx context.Context, folder string, uid, uidValidity uint32, add, remove []string) error

	// PermanentFlags returns folder's PERMANENTFLAGS from a fresh SELECT:
	// the flags a STORE there keeps, with `\*` when new keywords can be
	// created (RFC 9051 §7.1). Empty when the server sent none or an empty
	// list. Use FlagPermitted to test one flag.
	PermanentFlags(ctx context.Context, folder string) ([]string, error)

	// ResolveSpecialFolder finds the real folder name for a well-known
	// mailbox role, for API-layer feature-gating (message-actions plan) and
	// Move's destFolder argument below. Resolution order: (1) the
	// server-declared SPECIAL-USE attribute (`\Trash`/`\Archive`/`\Drafts`/
	// `\Sent`) from ListFolders; (2) case-insensitive name match against a
	// short built-in candidate list (Trash: "Trash", "Deleted Items";
	// Archive: "Archive", "All Mail"; Drafts: "Drafts"; Sent: "Sent",
	// "Sent Items", "Sent Mail") -- most real servers, including the dev Greenmail instance
	// (backend/scripts/seed-dev-folders.py creates plain "Trash"/"Archive"
	// via raw IMAP CREATE with no SPECIAL-USE attribute), only support (2).
	// Returns ErrUnsupported if neither resolves.
	ResolveSpecialFolder(ctx context.Context, kind SpecialFolder) (string, error)

	// Move relocates one message from folder to destFolder: UID MOVE when
	// the server supports it (RFC 6851), otherwise a checked UID COPY, then
	// UID STORE \Deleted and UID EXPUNGE of exactly that UID (RFC 4315). A
	// server with neither MOVE nor UIDPLUS gets ErrUnsupported before
	// anything is copied. destFolder is a
	// real folder name (typically the result of ResolveSpecialFolder), not a
	// symbolic role -- this keeps Move general enough to reuse for a future
	// "move to any folder" feature. If folder or destFolder doesn't exist,
	// returns ErrNotFound (404 not_found at the API).
	//
	// IMAP UIDs are unique only within one mailbox: the moved message gets a
	// *new* UID in destFolder, unrelated to uid. The DestUID surfaces that
	// new UID and destFolder's UIDVALIDITY from the server's COPYUID
	// response code (RFC 4315 UIDPLUS) when present; Known is false when the
	// server doesn't support it, meaning there is no reliable way to learn
	// the new UID (callers -- e.g. an "undo" affordance -- MUST NOT guess it,
	// and MUST re-list destFolder instead).
	Move(ctx context.Context, folder string, uid, uidValidity uint32, destFolder string) (DestUID, error)

	// Search returns messages matching q, using the same MessageSummary
	// shape as ListMessages. folder is the base folder for
	// q.Scope == SearchScopeFolder; for SearchScopeAllFolders, folder is
	// ignored (every selectable folder is searched).
	// Windowing (q.Window) is applied to the cheap UID-search result before
	// the expensive envelope FETCH, not after. skipped lists the filters
	// the server refused: they were dropped, and the results match the
	// rest of q.
	Search(ctx context.Context, folder string, q SearchQuery) (results []SearchResult, skipped []SearchFilter, err error)

	// CreateFolder creates a new mailbox, optionally nested under parent
	// (empty parent = top-level). Minimal validation only (non-empty name,
	// sensible length) -- deeper naming rules are left to the server,
	// which knows its own; a server rejection surfaces as a
	// plain wrapped error, mapped to 400/409 by the API layer per the
	// server's response.
	CreateFolder(ctx context.Context, parent, name string) error

	// RenameFolder renames folder to newName. Returns ErrProtectedFolder
	// without issuing any IMAP command if IsProtectedFolder(folder's
	// current Folder value) is true.
	RenameFolder(ctx context.Context, folder, newName string) error

	// DeleteFolder deletes folder. Returns ErrProtectedFolder without
	// issuing any IMAP command if IsProtectedFolder is true.
	// Deleting a folder that still contains messages or has subfolders is
	// permitted at this layer -- the warn-before-delete requirement
	// is a frontend confirmation-copy concern, not an
	// engine-level restriction.
	DeleteFolder(ctx context.Context, folder string) error

	// SubscribeFolder marks folder as subscribed (shown in the default
	// folder list).
	SubscribeFolder(ctx context.Context, folder string) error

	// UnsubscribeFolder marks folder as unsubscribed (hidden from the
	// default folder list).
	UnsubscribeFolder(ctx context.Context, folder string) error

	// Copy copies one message into destFolder, leaving the original in
	// folder untouched. Same return contract as Move: the DestUID
	// carries the COPYUID-reported new UID when the server supports UIDPLUS;
	// Known is false (and the UID must not be guessed) otherwise.
	Copy(ctx context.Context, folder string, uid, uidValidity uint32, destFolder string) (DestUID, error)

	// PermanentDelete permanently removes one message that is already in
	// the account's Trash folder. Takes no folder
	// argument -- Trash is resolved internally via ResolveSpecialFolder, so
	// this method cannot be used to hard-delete from any other folder.
	// Returns ErrUnsupported if Trash cannot be resolved
	// (mirrors ResolveSpecialFolder's own contract). uidValidity is Trash's,
	// checked like SetFlags'.
	PermanentDelete(ctx context.Context, uid, uidValidity uint32) error

	// DeleteAll removes every message of folder whose UID is below uidNext,
	// the folder's UIDNEXT when the person confirmed (so later mail is
	// kept): permanently in Trash or Junk or when
	// the account has no Trash, else by one UID MOVE to Trash. uidValidity
	// is checked like SetFlags'. The folder is never listed or fetched.
	DeleteAll(ctx context.Context, folder string, uidValidity, uidNext uint32) (DeleteAllResult, error)

	// MoveUIDs moves the messages uids of folder to destFolder with one UID
	// MOVE: Undo of DeleteAll.
	// uidValidity is checked like SetFlags'; UIDs no longer in folder are
	// skipped by the server.
	MoveUIDs(ctx context.Context, folder string, uidValidity uint32, uids []UIDRange, destFolder string) error

	// MarkAllRead marks read every unread message of folder whose UID is
	// below uidNext, the folder's UIDNEXT when the person asked. uidValidity
	// is checked like SetFlags'. The result's UIDs are what Undo restores.
	MarkAllRead(ctx context.Context, folder string, uidValidity, uidNext uint32) (MarkAllReadResult, error)

	// SetFlagsUIDs adds and removes flags on uids of folder: Undo of
	// MarkAllRead. uidValidity is checked like SetFlags'.
	SetFlagsUIDs(ctx context.Context, folder string, uidValidity uint32, uids []UIDRange, add, remove []string) error

	// FolderKeywords, UnseenUIDs, ReplyIDs, ConversationFolders and
	// MutedIDs are the reads behind muting a conversation; see mute.go.
	FolderKeywords(ctx context.Context, folder string) (bool, error)
	UnseenUIDs(ctx context.Context, folder string, uidValidity, fromUID uint32) ([]uint32, uint32, error)
	ReplyIDs(ctx context.Context, folder string, uidValidity uint32, uids []uint32) (map[uint32][]string, error)
	ConversationFolders(ctx context.Context) ([]string, error)
	MutedIDs(ctx context.Context, folder string, ids []string) ([]string, error)

	// BulkSetFlags applies the same add/remove flag change as SetFlags to
	// every target, grouped by folder to minimize SELECT round trips.
	// One BulkResult per target, in the same order as
	// targets; a target's own SELECT/STORE failure does not abort
	// processing of the remaining targets.
	BulkSetFlags(ctx context.Context, targets []BulkTarget, add, remove []string) []BulkResult

	// BulkMove moves every target to destFolder, grouped by source folder.
	// Each successful BulkResult carries the same
	// NewUID/NewUIDKnown contract as the single-message Move method.
	BulkMove(ctx context.Context, targets []BulkTarget, destFolder string) []BulkResult

	// BulkDelete moves every target to the account's Trash folder (the
	// existing move-to-Trash delete semantics: only Trash is ever deleted
	// for good -- this is NOT
	// PermanentDelete/DeleteAll's hard-delete path). Grouped by source
	// folder.
	BulkDelete(ctx context.Context, targets []BulkTarget) []BulkResult

	// BulkPermanentDelete removes targets for good. Each must be in Trash;
	// one elsewhere fails with ErrNotInTrash.
	BulkPermanentDelete(ctx context.Context, targets []BulkTarget) []BulkResult

	// BulkSpam stores the spam keywords where the source folder's
	// PERMANENTFLAGS allow them (spam: +$Junk -$NotJunk; not spam: the
	// reverse), then moves every target to destFolder (the junk-role
	// folder or INBOX), grouped by source folder. Results are BulkMove's;
	// a target already in destFolder fails ErrAlreadyThere.
	BulkSpam(ctx context.Context, targets []BulkTarget, spam bool, destFolder string) []BulkResult

	// EnsureSpecialFolder resolves kind like ResolveSpecialFolder and, for
	// SpecialFolderDrafts/SpecialFolderSent only, creates a top-level
	// "Drafts"/"Sent" folder when none resolves.
	// Trash/Archive are never created: their resolve error is returned as-is.
	EnsureSpecialFolder(ctx context.Context, kind SpecialFolder) (string, error)

	// SaveDraft APPENDs raw (a complete RFC 5322 message) to the Drafts
	// folder with \Draft \Seen and returns the folder and the new UID --
	// from APPENDUID, else a Message-ID search for messageID; ErrUIDUnknown
	// if neither yields exactly one UID.
	SaveDraft(ctx context.Context, raw []byte, messageID string) (folder string, uid uint32, err error)

	// ReplaceDraft replaces draft oldUID with raw. Returns ErrDraftGone,
	// having appended nothing, when oldUID is missing from Drafts or lacks
	// \Draft. Otherwise APPENDs raw, then permanently removes oldUID;
	// oldRemoved is false (with err nil) when that removal failed, e.g. on
	// a server without UIDPLUS.
	ReplaceDraft(ctx context.Context, oldUID uint32, raw []byte, messageID string) (folder string, newUID uint32, oldRemoved bool, err error)

	// DeleteDraft permanently removes uid from the Drafts folder -- never
	// any other folder, and never via Trash. Without UIDPLUS it leaves the
	// message \Deleted and returns ErrUnsupported{Capability: "UIDPLUS"}
	// rather than issuing a mailbox-wide EXPUNGE.
	DeleteDraft(ctx context.Context, uid uint32) error

	// SaveSentCopy APPENDs raw to the Sent folder (created if missing) with
	// \Seen.
	SaveSentCopy(ctx context.Context, raw []byte) error

	// FetchPreviews returns the preview text of each existing message in
	// uids (at most MaxPreviewUIDs), keyed by UID -- the second half of a
	// list fetched with FetchWindow.DeferPreviews.
	FetchPreviews(ctx context.Context, folder string, uids []uint32) (map[uint32]string, error)

	// ServerFilesSentMail reports whether the provider stores mail
	// submitted over SMTP in Sent by itself -- Gmail (X-GM-EXT-1) or a known
	// Microsoft 365 / Outlook.com host -- so SaveSentCopy must be skipped to
	// avoid duplicates.
	ServerFilesSentMail(ctx context.Context) (bool, error)

	// FetchRaw returns one whole message as stored, read into memory (at
	// most MaxRawMessageBytes), never setting \Seen: for a message Eigenpost
	// stored to send later. A non-zero uidValidity is checked like
	// SetFlags'; a missing UID is ErrNotFound.
	FetchRaw(ctx context.Context, folder string, uid, uidValidity uint32) ([]byte, error)

	// FindFolder returns the server's name for the top-level folder name,
	// matched case-insensitively; ErrNotFound when there is none.
	FindFolder(ctx context.Context, name string) (string, error)

	// EnsureFolder is FindFolder, creating the top-level folder when it is
	// missing.
	EnsureFolder(ctx context.Context, name string) (string, error)

	// AppendTo APPENDs raw to folder with flags and returns folder's
	// UIDVALIDITY and the new UID: from APPENDUID, else a search for raw's
	// Message-ID; ErrUIDUnknown when neither yields exactly one UID.
	AppendTo(ctx context.Context, folder string, flags []string, raw []byte) (uidValidity, uid uint32, err error)

	// MoveToDrafts moves one message to Drafts (created if missing), adding
	// \Draft, and returns its UID there: from COPYUID, else a search for its
	// Message-ID; ErrUIDUnknown when neither finds it. uidValidity is
	// checked like SetFlags'; a missing UID is ErrNotFound.
	MoveToDrafts(ctx context.Context, folder string, uid, uidValidity uint32) (uint32, error)

	// DeleteUID permanently removes one message from folder, never through
	// Trash. uidValidity is checked like SetFlags'; a missing UID is
	// ErrNotFound. Without UIDPLUS the message is left \Deleted and
	// ErrUnsupported is returned.
	DeleteUID(ctx context.Context, folder string, uid, uidValidity uint32) error
}

// SearchScope selects how far a Search call looks.
type SearchScope string

const (
	// SearchScopeFolder searches only the folder named in the request path.
	SearchScopeFolder SearchScope = "folder"
	// SearchScopeAllFolders searches every selectable folder.
	SearchScopeAllFolders SearchScope = "all_folders"
)

// SearchQuery is what a Search looks for: the messages matching Keyword
// (subject, sender or body) and every filter in Filters. Either may be
// empty, but not both.
type SearchQuery struct {
	Keyword string
	Filters SearchFilters
	Scope   SearchScope
	// Window: with SearchScopeFolder, Before (a UID) and Limit page the one
	// folder. With SearchScopeAllFolders only Limit is used, and it caps the
	// total across every folder; After is that scope's cursor instead,
	// since a UID means nothing across folders.
	Window FetchWindow
	// After, for SearchScopeAllFolders, is the last result of the previous
	// page: results resume after it (lower UIDs in After.Folder, then the
	// folders that follow it in search order). Nil starts from the top.
	After *SearchCursor
}

// SearchFilters narrow a search; each one set must match. The zero value
// filters nothing.
type SearchFilters struct {
	Unread  bool
	Flagged bool
	// Attachments is approximate: there is no standard attachment search,
	// so it matches multipart/mixed mail, plus mail carrying the
	// $HasAttachment keyword where the folder lists it.
	Attachments bool
	// From matches the From header; To matches To or Cc.
	From string
	To   string
	// Since and Until are whole days, both inclusive, by the date the
	// server received the message; only their year, month and day count.
	// Zero leaves that end open.
	Since time.Time
	Until time.Time
	// LargerBytes keeps messages larger than this many bytes; zero is unset.
	LargerBytes int64
}

// IsZero reports whether f filters nothing.
func (f SearchFilters) IsZero() bool {
	return f == SearchFilters{}
}

// SearchFilter names one of SearchFilters' filters, for reporting which
// ones a server refused. The names are the API's query parameter names.
type SearchFilter string

const (
	SearchFilterUnread      SearchFilter = "unread"
	SearchFilterFlagged     SearchFilter = "flagged"
	SearchFilterAttachments SearchFilter = "attachments"
	SearchFilterFrom        SearchFilter = "from"
	SearchFilterTo          SearchFilter = "to"
	SearchFilterSince       SearchFilter = "since"
	SearchFilterUntil       SearchFilter = "until"
	SearchFilterLarger      SearchFilter = "larger"
)

// SearchCursor is a position in an all-folders search: a folder and a UID
// in it (the API's "folder:uid" cursor). UID is non-zero.
type SearchCursor struct {
	Folder string
	UID    uint32
}

// SearchResult -- one match, tagged with the folder it was
// found in (always the request's folder for SearchScopeFolder).
type SearchResult struct {
	Folder string
	// UIDValidity is Folder's UIDVALIDITY from the SELECT the result was
	// found under.
	UIDValidity uint32
	Message     MessageSummary // reused unchanged from engine.go
}

// BulkTarget -- one (folder, uid) pair for a bulk method.
// UIDValidity, when non-zero, is the folder's UIDVALIDITY the caller read
// UID under; a folder whose UIDVALIDITY differs fails every target of that
// folder with ErrUIDValidityChanged and nothing is sent for them.
type BulkTarget struct {
	Folder      string
	UID         uint32
	UIDValidity uint32
}

// BulkResult -- one outcome per BulkTarget, same order as
// the request. Err is nil on success. NewUID/NewUIDKnown/NewUIDValidity are
// only meaningful for BulkMove results; NewUIDValidity is the destination's
// UIDVALIDITY from COPYUID, set when NewUIDKnown is.
type BulkResult struct {
	Folder         string
	UID            uint32
	Err            error
	NewUID         uint32
	NewUIDKnown    bool
	NewUIDValidity uint32
}

// DeleteAllResult is what DeleteAll did: Count messages, moved to Trash
// (Result DeleteAllMoved) or removed permanently (DeleteAllDeleted).
type DeleteAllResult struct {
	Count  uint32
	Result string
	// Moved is where a move put the messages, from the server's COPYUID;
	// nil when nothing moved or the server reported none.
	Moved *MovedUIDs
}

// MarkAllReadResult is what MarkAllRead did: Count messages marked read,
// and UIDs, the ranges it marked; nil when Count is 0 or the ranges pass
// MaxUIDRanges.
type MarkAllReadResult struct {
	Count uint32
	UIDs  []UIDRange
}

// MovedUIDs is a set of messages in Folder, as UID ranges.
type MovedUIDs struct {
	Folder      string
	UIDValidity uint32
	UIDs        []UIDRange
}

// UIDRange is the UIDs First through Last, inclusive.
type UIDRange struct {
	First, Last uint32
}

// DeleteAllResult.Result values.
const (
	DeleteAllMoved   = "moved"
	DeleteAllDeleted = "deleted"
)

// DestUID is where Move or Copy put a message: its UID in the destination
// folder and that folder's UIDVALIDITY, both from the server's COPYUID
// response code (RFC 4315). Known is false when the server reported none;
// UID and UIDValidity are then meaningless and must not be guessed.
type DestUID struct {
	UID         uint32
	UIDValidity uint32
	Known       bool
}

// protectedFolderAttrs are the SPECIAL-USE imap.MailboxAttr values
// that make a folder protected regardless
// of its name.
var protectedFolderAttrs = []string{
	`\Sent`, `\Drafts`, `\Trash`, `\Junk`, `\Archive`, `\All`, `\Important`,
}

// protectedFolderNameFallback is the case-insensitive name-fallback list
// (the same precedence as for Trash/Archive, extended with the
// conventional names for Sent/Drafts/Junk) consulted when a
// folder carries no SPECIAL-USE attribute at all -- the common case for
// this project's own dev/test IMAP server (backend/scripts/
// seed-dev-folders.py creates plain "Trash"/"Archive" etc. via raw IMAP
// CREATE with no SPECIAL-USE attribute, same rationale as
// trashCandidates/archiveCandidates in actions.go).
var protectedFolderNameFallback = []string{
	"Trash", "Deleted Items",
	"Archive", "All Mail",
	"Sent", "Sent Items",
	"Drafts",
	"Junk", "Spam",
}

// IsProtectedFolder reports whether f is a system/special-use folder that
// RenameFolder/DeleteFolder must refuse to act on. Pure function, no IMAP
// round trip -- callers already
// have a Folder value from a prior ListFolders call.
//
// Returns true when f.Name case-insensitively equals "INBOX" (the one name
// IMAP itself reserves, RFC 3501 §5.1), or f.Attributes contains any of
// \Sent/\Drafts/\Trash/\Junk/\Archive/\All/\Important, or -- for servers
// without SPECIAL-USE -- f.Name case-insensitively
// matches the short name-fallback list (Trash, Deleted Items, Archive, All
// Mail, Sent, Sent Items, Drafts, Junk, Spam).
func IsProtectedFolder(f Folder) bool {
	if strings.EqualFold(f.Name, "INBOX") {
		return true
	}

	for _, attr := range f.Attributes {
		for _, protected := range protectedFolderAttrs {
			if strings.EqualFold(attr, protected) {
				return true
			}
		}
	}

	for _, candidate := range protectedFolderNameFallback {
		if strings.EqualFold(f.Name, candidate) {
			return true
		}
	}

	return false
}

// SpecialFolder identifies a well-known mailbox role for
// ResolveSpecialFolder.
type SpecialFolder string

const (
	// SpecialFolderTrash identifies the mailbox role used for
	// delete-as-move-to-trash.
	SpecialFolderTrash SpecialFolder = "trash"
	// SpecialFolderArchive identifies the mailbox role used for archiving.
	SpecialFolderArchive SpecialFolder = "archive"
	// SpecialFolderDrafts identifies the mailbox role drafts are saved to.
	SpecialFolderDrafts SpecialFolder = "drafts"
	// SpecialFolderSent identifies the mailbox role copies of sent mail are
	// saved to.
	SpecialFolderSent SpecialFolder = "sent"
	// SpecialFolderJunk identifies the spam folder, which the conversation
	// list never groups.
	SpecialFolderJunk SpecialFolder = "junk"
)

// TLSMode selects the transport security mode used when connecting to an IMAP
// server. None is only permitted for explicit local/dev
// testing, never selectable in production account config.
type TLSMode string

const (
	// TLSModeTLS connects using implicit TLS (typically port 993).
	TLSModeTLS TLSMode = "tls"
	// TLSModeStartTLS connects in plaintext then upgrades via STARTTLS
	// (typically port 143).
	TLSModeStartTLS TLSMode = "starttls"
	// TLSModeNone connects in plaintext with no transport security. Dev/local
	// use only.
	TLSModeNone TLSMode = "none"
)

// SessionConfig carries the parameters needed to establish one authenticated
// IMAP connection for one account.
type SessionConfig struct {
	AccountID string
	Host      string
	Port      int
	TLSMode   TLSMode
	Username  string
	Secret    string // never logged; caller owns lifecycle/redaction upstream
	// Token, when set, gives an OAuth access token for Username, and the
	// session signs in with XOAUTH2 instead of LOGIN; Secret is unused. It
	// is called for every connection, so it should hand out a cached token
	// while one is valid. An error that is an *ErrReauthRequired marks the
	// grant as withdrawn; any other, other than the context's, means the
	// token couldn't be had just now (*ErrUnavailable). Tokens are never
	// logged.
	Token func(ctx context.Context) (string, error)
	// Dial opens the TCP connection to Host:Port. Nil dials directly. The
	// server wiring passes a dialer that refuses private addresses for every
	// host the operator's configuration doesn't name. TLS
	// still verifies the certificate for Host, never the address dialled.
	Dial DialFunc
}

// FetchWindow bounds a ListMessages call.
//
// Before/BeforeDate together form a keyset-pagination cursor matching
// ListMessages' own sort key (Envelope.Date descending, UID descending as
// tiebreak — messages.go): a message is included only if it sorts strictly
// after the cursor, i.e. BeforeDate == nil (no cursor: start from newest),
// or m.Date.Before(*BeforeDate), or (m.Date.Equal(*BeforeDate) && m.UID <
// Before). BeforeDate is a pointer rather than a bare time.Time so "no
// cursor" (nil) is unambiguous from "cursor is the zero time" (an envelope
// whose Date failed to parse) — the two are otherwise indistinguishable via
// time.Time.IsZero(). Before alone (BeforeDate == nil) is NOT sufficient to
// bound a date-sorted list: a UID cursor only tracks pagination position
// correctly when UID order matches Date order, which real IMAP servers
// don't guarantee — a moved/copied/restored message (e.g. restore-from-
// Trash) gets a fresh, high UID in its destination folder while keeping its
// original (possibly much older) Envelope Date, so a UID-only cursor can
// silently skip or duplicate messages once any such message is in the
// folder. Search (search.go's applySearchWindow) sorts by UID rather than
// Date, so it deliberately keeps using Before alone and ignores BeforeDate.
type FetchWindow struct {
	Limit      int        // max messages to return
	Before     uint32     // UID tiebreak cursor
	BeforeDate *time.Time // date cursor; nil = start from newest
	// DeferPreviews leaves the preview text out (Snippet empty,
	// PreviewPending set), so rows come back faster; the caller fetches the
	// previews with FetchPreviews.
	DeferPreviews bool
}

// Folder represents one IMAP mailbox/folder.
type Folder struct {
	// Name is the server-reported mailbox name (raw, encoded per IMAP UTF-7
	// rules — decoding to UTF-8 happens at the mapping boundary into this
	// struct).
	Name string
	// Delimiter is the hierarchy separator reported by LIST.
	Delimiter string
	// Attributes are IMAP mailbox attributes (\Noselect, \HasChildren,
	// special-use \Sent/\Drafts/etc.).
	Attributes []string
	// UIDValidity is required to safely interpret cached UIDs across
	// sessions; surfaced so a caching layer above this package can
	// invalidate correctly.
	UIDValidity uint32
	// Exists is the message count from STATUS/SELECT.
	Exists uint32
	// Unseen is the unseen count, when requested.
	Unseen uint32
	// UIDNext is the folder's UIDNEXT from STATUS; 0 when the server
	// didn't answer it.
	UIDNext uint32
	// Keywords is whether the folder keeps keywords (its PERMANENTFLAGS
	// list `\*`), which muting a conversation needs.
	Keywords bool
}

// Address is a single parsed address from an envelope From/To/Cc field,
// mirroring go-imap's imap.Address without exposing its type. Name, Mailbox,
// and Host are kept separate (rather than pre-joined into one string) so
// callers can render a display name (e.g. "Alice Smith") distinctly from the
// address it resolves to.
type Address struct {
	// Name is the RFC 5322 display-name (e.g. "Alice Smith" in
	// "Alice Smith <alice@example.com>"), still RFC 2047 encoded-word if the
	// sender's client encoded it — the server does not decode this. Empty if
	// the address had no display name.
	Name string
	// Mailbox is the local-part before '@'.
	Mailbox string
	// Host is the domain after '@'.
	Host string
}

// Email returns the "mailbox@host" address, or "" if either part is missing
// (e.g. an RFC 5322 group syntax start/end marker, which go-imap surfaces as
// an Address with an empty Mailbox or Host).
func (a Address) Email() string {
	if a.Mailbox == "" || a.Host == "" {
		return ""
	}
	return a.Mailbox + "@" + a.Host
}

// Envelope carries the header/envelope-level fields of a message, mirroring
// go-imap's imap.Envelope without exposing its type.
type Envelope struct {
	From      []Address
	To        []Address
	Cc        []Address
	Subject   string
	Date      time.Time
	MessageID string
}

// BodyStructure is a minimal placeholder for a message's MIME part tree,
// needed to address individual parts/attachments for streaming fetch. It is
// intentionally minimal pending a dedicated contract/task for the full MIME
// tree shape.
type BodyStructure struct {
	MIMEType string
	Parts    []BodyStructure
}

// MessageSummary is one entry in a folder's message list (header/envelope-
// level data, not the body).
type MessageSummary struct {
	// UID is the IMAP UID, stable within a UIDValidity epoch.
	UID uint32
	// Seq is the IMAP sequence number, connection/state-scoped — not safe to
	// cache across sessions.
	Seq uint32
	// Envelope mirrors imap.Envelope.
	Envelope Envelope
	// Flags: \Seen, \Flagged, \Answered, \Deleted, \Draft, custom keywords.
	Flags []string
	// Size is the RFC822 size in bytes, from RFC822.SIZE.
	Size uint32
	// Snippet is a short best-effort plain-text preview of the message body
	// (see snippet.go), built from a small budget-bounded BODY.PEEK[TEXT]
	// partial fetch alongside the rest of this summary's data -- never a
	// second round trip, and never the full body. Empty when nothing
	// readable could be extracted from that budget (e.g. deeply nested MIME
	// structure, or the body genuinely has no text) -- callers must treat
	// "" as "no preview available," not as an error.
	Snippet string
	// BodyStructure is the MIME part tree, fetched on demand.
	BodyStructure *BodyStructure
	// HasAttachments reports whether any MIME part in the message has the
	// attachment role (attachments.go's hasAttachment, structure.go's
	// partRole), computed from the same BODYSTRUCTURE fetched alongside
	// Envelope/Flags/Snippet — never a second round trip. The structure
	// route uses the same roles, so the list and the reading pane agree.
	HasAttachments bool
	// PreviewPending is set when the list was fetched with
	// FetchWindow.DeferPreviews: Snippet is empty because it was not
	// fetched yet, not because the message has no text.
	PreviewPending bool
}

// BodyPartMeta describes a fetched MIME part's metadata, returned alongside
// its streamed content by FetchBodyPart.
type BodyPartMeta struct {
	// MIMEType is the Content-Type to serve the stream with, e.g.
	// "image/png" or "text/plain; charset=iso-8859-1" (charset only for
	// text parts that declare one); message/rfc822 for the whole message.
	MIMEType string
	// Encoding is the part's Content-Transfer-Encoding as the server
	// reported it, lower-cased (base64, quoted-printable, 7bit, ...). The
	// stream has already had it removed; the whole message is "7bit".
	Encoding string
	// Size is the stream's byte length when known up front (the whole
	// message, a part with an identity encoding), else -1 (unknown until
	// decoded: stream to EOF).
	Size int64
	// Filename is the part's decoded file name (MessagePart.Filename), ""
	// when it has none or for the whole message.
	Filename string
}
