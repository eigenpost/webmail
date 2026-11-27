package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/imapio/imapio/backend/internal/imap"
	"github.com/imapio/imapio/backend/internal/smtp"
)

// keptSource is the attachments a draft keeps from the version it replaces
// (specs/021 contracts/compose-api.md "keepAttachments", research.md R5):
// each named part of that draft is streamed from IMAP into the new message,
// so the browser uploads an attachment once and never downloads it to
// reopen a draft.
type keptSource struct {
	engine  imap.Engine
	folder  string
	uid     uint32
	parts   []imap.MessagePart
	readers []*partStream
}

// errKeptPath is a keepAttachments path that is not an attachment or
// inline part of the draft: 400 with field keepAttachments[i].
type errKeptPath struct {
	index int
	path  string
}

func (e *errKeptPath) Error() string {
	return fmt.Sprintf("keepAttachments[%d]: %q is not an attachment of the draft", e.index, e.path)
}

// checkKept resolves paths against draft uid's structure before anything
// is saved or sent. A draft that no longer exists is *imap.ErrDraftGone
// (409); a path that names no attachment or inline part is *errKeptPath.
func checkKept(ctx context.Context, engine imap.Engine, uid uint32, paths []string) (*keptSource, error) {
	folder, err := engine.EnsureSpecialFolder(ctx, imap.SpecialFolderDrafts)
	if err != nil {
		return nil, err
	}
	structure, err := engine.FetchStructure(ctx, folder, uid, 0)
	if err != nil {
		var notFound *imap.ErrNotFound
		if errors.As(err, &notFound) {
			return nil, &imap.ErrDraftGone{UID: uid}
		}
		return nil, err
	}
	byPath := make(map[string]imap.MessagePart, len(structure.Parts))
	for _, part := range structure.Parts {
		if part.Role == imap.PartRoleAttachment || part.Role == imap.PartRoleInline {
			byPath[part.Path] = part
		}
	}
	kept := &keptSource{engine: engine, folder: folder, uid: uid}
	for i, path := range paths {
		part, ok := byPath[path]
		if !ok {
			return nil, &errKeptPath{index: i, path: path}
		}
		kept.parts = append(kept.parts, part)
	}
	return kept, nil
}

// attachments returns fresh streamed attachments of the kept parts, in the
// order they were named. An inline part keeps its Content-ID.
func (k *keptSource) attachments(ctx context.Context) []smtp.Attachment {
	out := make([]smtp.Attachment, 0, len(k.parts))
	for _, part := range k.parts {
		r := &partStream{ctx: ctx, engine: k.engine, folder: k.folder, uid: k.uid, path: part.Path}
		k.readers = append(k.readers, r)
		att := smtp.Attachment{
			Filename: part.Filename,
			MIMEType: part.Type,
			Content:  r,
			Size:     int64(part.Size),
		}
		if part.Role == imap.PartRoleInline {
			att.ContentID = part.ContentID
		}
		out = append(out, att)
	}
	return out
}

func (k *keptSource) err() error { return streamsErr(k.readers) }
func (k *keptSource) release()   { releaseStreams(k.readers) }

// composeExtras are the parts of a message streamed from IMAP rather than
// sent in the request: an attachOriginal (018) and kept attachments (021).
// Both are nil-safe, so handlers treat "none" and "some" alike.
type composeExtras struct {
	original *originalSource
	kept     *keptSource
}

// check resolves req's attachOriginal and, for a draft being replaced or
// sent (keepFrom), its keepAttachments.
func (x *composeExtras) check(ctx context.Context, engine imap.Engine, req composeRequestBody, keepFrom uint32) error {
	if req.AttachOriginal != nil {
		original, err := checkOriginal(ctx, engine, *req.AttachOriginal)
		if err != nil {
			return err
		}
		x.original = original
	}
	if len(req.KeepAttachments) > 0 {
		kept, err := checkKept(ctx, engine, keepFrom, req.KeepAttachments)
		if err != nil {
			return err
		}
		x.kept = kept
	}
	return nil
}

// attach checks req's extras on engine (keepAttachments from the draft
// being sent, draftUid) and adds them to msg. On failure it writes the
// error (409/404/400) and returns false. The caller releases x once msg is
// composed.
func (x *composeExtras) attach(w http.ResponseWriter, r *http.Request, engine imap.Engine, req composeRequestBody, msg *smtp.OutgoingMessage) bool {
	var keepFrom uint32
	if req.DraftUID != nil {
		keepFrom = *req.DraftUID
	}
	if err := x.check(r.Context(), engine, req, keepFrom); err != nil {
		if !writeKeptPathError(w, err) {
			writeDraftError(w, r, err)
		}
		return false
	}
	x.add(r.Context(), msg)
	return true
}

// needsEngine reports whether req names anything streamed from IMAP.
func needsEngine(req composeRequestBody) bool {
	return req.AttachOriginal != nil || len(req.KeepAttachments) > 0
}

// add appends fresh streamed attachments to msg: kept parts after the
// uploaded ones, then the original.
func (x *composeExtras) add(ctx context.Context, msg *smtp.OutgoingMessage) {
	if x.kept != nil {
		msg.Attachments = append(msg.Attachments, x.kept.attachments(ctx)...)
	}
	if x.original != nil {
		msg.Attachments = append(msg.Attachments, x.original.attachment(ctx))
	}
}

// err is the first IMAP failure behind a streamed part.
func (x *composeExtras) err() error {
	if x.kept != nil {
		if err := x.kept.err(); err != nil {
			return err
		}
	}
	if x.original != nil {
		return x.original.err()
	}
	return nil
}

// release closes whatever streams a compose left open.
func (x *composeExtras) release() {
	if x.kept != nil {
		x.kept.release()
	}
	if x.original != nil {
		x.original.release()
	}
}

// writeKeptPathError answers a bad keepAttachments path with 400 naming
// the field; it reports whether err was one.
func writeKeptPathError(w http.ResponseWriter, err error) bool {
	var bad *errKeptPath
	if !errors.As(err, &bad) {
		return false
	}
	writeJSON(w, http.StatusBadRequest, map[string]any{
		"error":   "invalid_request",
		"message": bad.Error(),
		"field":   fmt.Sprintf("keepAttachments[%d]", bad.index),
	})
	return true
}

// draftAttachment is one attachment or inline part of a saved draft, as
// the draft replies list them for the next save's keepAttachments.
type draftAttachment struct {
	Path      string  `json:"path"`
	Filename  string  `json:"filename"`
	MIMEType  string  `json:"mimeType"`
	Size      uint32  `json:"size"`
	ContentID *string `json:"contentId"`
}

// listDraftAttachments reads the saved draft's attachment and inline parts
// back from the server. A failure there doesn't fail the save: the reply
// carries an empty list and the client uploads again next time.
func listDraftAttachments(ctx context.Context, engine imap.Engine, folder string, uid uint32) []draftAttachment {
	out := []draftAttachment{}
	structure, err := engine.FetchStructure(ctx, folder, uid, 0)
	if err != nil {
		slog.Default().Warn("api: draft saved but its attachments could not be listed", "folder", folder, "uid", uid, "error", err)
		return out
	}
	for _, part := range structure.Parts {
		if part.Role != imap.PartRoleAttachment && part.Role != imap.PartRoleInline {
			continue
		}
		a := draftAttachment{Path: part.Path, Filename: part.Filename, MIMEType: part.Type, Size: part.Size}
		if part.Role == imap.PartRoleInline && part.ContentID != "" {
			cid := part.ContentID
			a.ContentID = &cid
		}
		out = append(out, a)
	}
	return out
}
