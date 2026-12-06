package mcp

import (
	"context"
	"io"

	"github.com/eigenpost/webmail/backend/internal/conversation"
	"github.com/eigenpost/webmail/backend/internal/imap"
)

// MailReader is all of the mail engine this package can reach: reading, and
// writing the connection's own drafts. It has no method that sends, moves,
// flags, marks or deletes mail, so no tool can do any of those, whatever an
// assistant asks for. imap.Engine, and so a pooled lease, satisfies it.
type MailReader interface {
	// Close releases the session (a pooled lease goes back to the pool).
	Close(ctx context.Context) error

	ListFolders(ctx context.Context) ([]imap.Folder, bool, error)
	SpecialFolders(ctx context.Context) (map[imap.SpecialFolder]string, error)
	Search(ctx context.Context, folder string, q imap.SearchQuery) ([]imap.SearchResult, []imap.SearchFilter, error)
	FetchMessagesByUID(ctx context.Context, folder string, uids []uint32, deferPreviews bool) ([]imap.MessageSummary, uint32, error)
	FetchStructure(ctx context.Context, folder string, uid, uidValidity uint32) (imap.MessageStructure, error)
	FetchBodyPart(ctx context.Context, folder string, uid, uidValidity uint32, partPath string) (io.ReadCloser, imap.BodyPartMeta, error)
	MailboxState(ctx context.Context, folder string) (imap.MailboxState, error)
	FolderUIDs(ctx context.Context, folder string, uidValidity uint32) ([]uint32, error)
	ConversationEntries(ctx context.Context, folder string, uidValidity uint32, uids []uint32) ([]conversation.Entry, error)

	// SaveDraft and ReplaceDraft write only to the Drafts folder; the draft
	// tools check that a replaced draft is the connection's own.
	SaveDraft(ctx context.Context, raw []byte, messageID string) (folder string, uid uint32, err error)
	ReplaceDraft(ctx context.Context, oldUID uint32, raw []byte, messageID string) (folder string, newUID uint32, oldRemoved bool, err error)
}

// The engine the REST handlers use must keep satisfying MailReader.
var _ MailReader = imap.Engine(nil)

// Resolver opens a mail session on one of userID's accounts, as the REST
// handlers' resolver does but for a user named outright rather than taken
// from a signed-in request. The caller closes it.
type Resolver func(ctx context.Context, userID, accountID string) (MailReader, error)
