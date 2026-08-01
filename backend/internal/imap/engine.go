package imap

import (
	"context"
	"io"
	"time"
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

	// ListFolders returns the full folder list for the connected account.
	ListFolders(ctx context.Context) ([]Folder, error)

	// ListMessages returns message summaries for the given folder, most
	// recent first, bounded by the given window. Selecting the folder is an
	// internal implementation detail (SELECT/EXAMINE) triggered as needed.
	ListMessages(ctx context.Context, folder string, window FetchWindow) ([]MessageSummary, error)

	// FetchBodyPart streams a single MIME part (or the whole body when
	// partPath is empty) of one message. The returned io.ReadCloser streams
	// directly from the IMAP literal per Research §4; callers MUST Close it.
	FetchBodyPart(ctx context.Context, folder string, uid uint32, partPath string) (io.ReadCloser, BodyPartMeta, error)

	// Capabilities returns the cached capability set from the last connect,
	// for API-layer diagnostics / feature-gating decisions (Research §6).
	Capabilities(ctx context.Context) (map[string]bool, error)

	// SetFlags adds/removes IMAP flags on one message (e.g. `add: ["\Seen"]`
	// to mark read, `remove: ["\Seen"]` to mark unread). Either slice may be
	// empty but not both.
	SetFlags(ctx context.Context, folder string, uid uint32, add, remove []string) error

	// ResolveSpecialFolder finds the real folder name for a well-known
	// mailbox role, for API-layer feature-gating (message-actions plan) and
	// Move's destFolder argument below. Resolution order: (1) the
	// server-declared SPECIAL-USE attribute (`\Trash`/`\Archive`) from
	// ListFolders; (2) case-insensitive name match against a short built-in
	// candidate list (Trash: "Trash", "Deleted Items"; Archive: "Archive",
	// "All Mail") -- most real servers, including the dev Greenmail instance
	// (backend/scripts/seed-dev-folders.py creates plain "Trash"/"Archive"
	// via raw IMAP CREATE with no SPECIAL-USE attribute), only support (2).
	// Returns ErrUnsupported if neither resolves.
	ResolveSpecialFolder(ctx context.Context, kind SpecialFolder) (string, error)

	// Move relocates one message from folder to destFolder, delegating to
	// go-imap/v2's own Client.Move (UID-MOVE-vs-COPY+STORE+EXPUNGE branching
	// per RFC 6851/4315 -- not re-implemented by hand here). destFolder is a
	// real folder name (typically the result of ResolveSpecialFolder), not a
	// symbolic role -- this keeps Move general enough to reuse for a future
	// "move to any folder" feature. If destFolder doesn't exist, returns a
	// plain wrapped error (none of the three sentinel types) -- same as any
	// other "no such mailbox" IMAP `NO` response elsewhere in this package --
	// which writeImapError's default branch already maps to 404 not_found.
	//
	// IMAP UIDs are unique only within one mailbox: the moved message gets a
	// *new* UID in destFolder, unrelated to uid. newUID/ok surface that new
	// UID from the server's COPYUID response code (RFC 4315 UIDPLUS) when
	// present; ok is false when the server doesn't support it, meaning there
	// is no reliable way to learn the new UID (callers -- e.g. an "undo"
	// affordance -- MUST NOT guess it, and MUST re-list destFolder instead).
	Move(ctx context.Context, folder string, uid uint32, destFolder string) (newUID uint32, ok bool, err error)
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
)

// TLSMode selects the transport security mode used when connecting to an IMAP
// server. Per data-model.md: None is only permitted for explicit local/dev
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
}

// FetchWindow bounds a ListMessages call.
type FetchWindow struct {
	Limit  int    // max messages to return
	Before uint32 // UID cursor for pagination; 0 = start from newest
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
}

// Envelope carries the header/envelope-level fields of a message, mirroring
// go-imap's imap.Envelope without exposing its type.
type Envelope struct {
	From      []string
	To        []string
	Cc        []string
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
	// BodyStructure is the MIME part tree, fetched on demand.
	BodyStructure *BodyStructure
}

// BodyPartMeta describes a fetched MIME part's metadata, returned alongside
// its streamed content by FetchBodyPart.
type BodyPartMeta struct {
	// MIMEType, e.g. text/plain, image/png.
	MIMEType string
	// Encoding is the Content-Transfer-Encoding as reported (base64,
	// quoted-printable, 7bit, ...); decoding is a caller/API-layer concern,
	// this package returns raw IMAP literal bytes unless a decoding is
	// explicitly requested.
	Encoding string
	// Size is the byte length if known from BODYSTRUCTURE, else -1 (unknown,
	// stream to EOF).
	Size int64
}
