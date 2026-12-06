package api

import (
	"context"
	"log/slog"
	"net/http"
	"strings"

	"github.com/eigenpost/webmail/backend/internal/auth"
)

// DraftAuthors says which drafts of an account an assistant connection
// wrote. *auth.Assistants implements it.
type DraftAuthors interface {
	Drafts(ctx context.Context, userID, accountID string) ([]auth.AssistantDraft, error)
}

// WithDraftAuthors marks the drafts an assistant wrote with madeBy, in
// message lists, search results, conversation rows and the structure the
// app opens a draft from. Without it nothing is marked.
func WithDraftAuthors(d DraftAuthors) ImapHandlersOption {
	return func(c *imapHandlersConfig) {
		c.draftAuthors = d
	}
}

// madeByResponse names the assistant connection that wrote a draft.
type madeByResponse struct {
	ConnectionID string `json:"connectionId"`
	Name         string `json:"name"`
}

type draftKey struct {
	folder      string
	uidValidity uint32
	uid         uint32
}

// draftMarks are an account's assistant drafts by where they are.
type draftMarks map[draftKey]auth.AssistantDraft

// loadDraftMarks reads the account's assistant drafts, once for a whole
// response, and only when need is true (a row in it is a draft), so lists
// without drafts cost nothing. A failed read is logged and marks nothing:
// the marker is not worth failing the list for.
func loadDraftMarks(r *http.Request, authors DraftAuthors, need bool) draftMarks {
	if authors == nil || !need {
		return nil
	}
	user, ok := UserFromContext(r.Context())
	if !ok {
		return nil
	}
	accountID := r.PathValue("accountID")
	rows, err := authors.Drafts(r.Context(), user.ID, accountID)
	if err != nil {
		slog.Default().WarnContext(r.Context(), "api: reading assistant drafts failed", "accountID", accountID, "error", err)
		return nil
	}
	marks := make(draftMarks, len(rows))
	for _, d := range rows {
		marks[draftKey{d.Folder, d.UIDValidity, d.UID}] = d
	}
	return marks
}

// madeBy is the connection that wrote folder/uid under uidValidity, nil
// when none did.
func (m draftMarks) madeBy(folder string, uidValidity, uid uint32) *madeByResponse {
	d, ok := m[draftKey{folder, uidValidity, uid}]
	if !ok {
		return nil
	}
	return &madeByResponse{ConnectionID: d.ConnectionID, Name: d.ConnectionName}
}

// madeByMessage is madeBy for an opened message whose UIDVALIDITY the
// request may not have given: then the Message-ID must match the row's
// too, so a folder recreated since can't lend the mark to another message.
func (m draftMarks) madeByMessage(folder string, uidValidity, uid uint32, messageID string) *madeByResponse {
	id := strings.Trim(strings.TrimSpace(messageID), "<>")
	for k, d := range m {
		if k.folder != folder || k.uid != uid || (uidValidity != 0 && k.uidValidity != uidValidity) {
			continue
		}
		if uidValidity == 0 && (id == "" || strings.Trim(d.MessageID, "<>") != id) {
			continue
		}
		return &madeByResponse{ConnectionID: d.ConnectionID, Name: d.ConnectionName}
	}
	return nil
}

// isDraft reports whether flags carry \Draft.
func isDraft(flags []string) bool {
	for _, f := range flags {
		if strings.EqualFold(f, `\Draft`) {
			return true
		}
	}
	return false
}
