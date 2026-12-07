package mcp

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/compose"
	"github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/eigenpost/webmail/backend/internal/smtp"
)

// The kinds of draft create_draft writes.
const (
	kindNew      = "new"
	kindReply    = "reply"
	kindReplyAll = "reply_all"
	kindForward  = "forward"
)

const (
	reasonNotOwn   = "not_own"
	reasonTooLarge = "too_large"
)

type createDraftInput struct {
	Account string   `json:"account" jsonschema:"the account's id, from list_accounts"`
	Kind    string   `json:"kind" jsonschema:"new, reply, reply_all or forward"`
	To      []string `json:"to,omitempty" jsonschema:"recipients, one address each, such as Bob <bob@example.org>; for a reply or forward, omit to use the ones the app would"`
	Cc      []string `json:"cc,omitempty" jsonschema:"copy recipients, one address each; for a reply, omit to use the ones the app would"`
	Bcc     []string `json:"bcc,omitempty" jsonschema:"blind copy recipients, one address each"`
	Subject *string  `json:"subject,omitempty" jsonschema:"the subject; for a reply or forward, omit to use Re: or Fwd: and the original's"`
	Text    string   `json:"text,omitempty" jsonschema:"what you write, as plain text; the signature, and the quote or forwarded message, are added after it"`
	Folder  string   `json:"folder,omitempty" jsonschema:"for a reply or forward: the original message's folder"`
	UID     uint32   `json:"uid,omitempty" jsonschema:"for a reply or forward: the original message's uid"`
}

type updateDraftInput struct {
	Account string   `json:"account" jsonschema:"the account's id, from list_accounts"`
	UID     uint32   `json:"uid" jsonschema:"the draft's uid, as create_draft or the last update_draft returned it"`
	To      []string `json:"to,omitempty" jsonschema:"recipients, one address each; omit to keep the draft's"`
	Cc      []string `json:"cc,omitempty" jsonschema:"copy recipients, one address each; omit to keep the draft's"`
	Bcc     []string `json:"bcc,omitempty" jsonschema:"blind copy recipients, one address each; omit to keep the draft's"`
	Subject *string  `json:"subject,omitempty" jsonschema:"the subject; omit to keep the draft's"`
	Text    *string  `json:"text,omitempty" jsonschema:"the draft's whole new text, signature and quote included (read the draft to see them); omit to keep it"`
}

type draftOut struct {
	Folder    string `json:"folder"`
	UID       uint32 `json:"uid"`
	MessageID string `json:"messageId"`
}

var writesDraft = &sdk.ToolAnnotations{DestructiveHint: new(bool), OpenWorldHint: new(bool)}

// registerDrafts adds the draft tools to s.
func (t *tools) registerDrafts(s *sdk.Server) {
	sdk.AddTool(s, &sdk.Tool{
		Name:        "create_draft",
		Description: "Writes a plain-text draft in the account's Drafts folder: a new message, or a reply, reply to all or forward of a message, threaded, quoted and addressed as the app would. Nothing is sent; the person reviews and sends it.",
		Annotations: writesDraft,
	}, t.createDraft)
	sdk.AddTool(s, &sdk.Tool{
		Name:        "update_draft",
		Description: "Changes a draft this connection wrote, in place. A draft the person has edited since, or one this connection didn't write, is refused.",
		Annotations: writesDraft,
	}, t.updateDraft)
}

func (t *tools) createDraft(ctx context.Context, _ *sdk.CallToolRequest, in createDraftInput) (*sdk.CallToolResult, any, error) {
	rec := recordFrom(ctx)
	if refused := t.checkAccount(ctx, rec, in.Account); refused != nil {
		return refused, nil, nil
	}
	answering := in.Kind == kindReply || in.Kind == kindReplyAll || in.Kind == kindForward
	switch {
	case !answering && in.Kind != kindNew:
		return refuse(rec, refusal{Message: "kind must be new, reply, reply_all or forward"}), nil, nil
	case answering && in.Folder == "":
		return refuse(rec, refusal{Message: "folder is required for a " + in.Kind}), nil, nil
	case answering && in.UID == 0:
		return refuse(rec, refusal{Message: "uid is required for a " + in.Kind}), nil, nil
	}
	account := rec.account()
	lang, err := t.h.opts.Language(ctx, t.conn.UserID)
	if err != nil {
		return t.h.internal(ctx, rec, err), nil, nil
	}
	sigID := account.NewSignatureID
	if answering {
		sigID = account.ReplySignatureID
	}
	signature, err := t.signatureText(ctx, sigID)
	if err != nil {
		return t.h.internal(ctx, rec, err), nil, nil
	}

	r, refused := t.open(ctx, rec)
	if refused != nil {
		return refused, nil, nil
	}
	defer t.close(ctx, r)

	d := compose.Draft{
		From: t.fromAddress(rec, account),
		To:   in.To, Cc: in.Cc, Bcc: in.Bcc,
		TextBody: compose.NewBody(in.Text, signature),
	}
	if in.Subject != nil {
		d.Subject = *in.Subject
	}
	if answering {
		original, refused := t.readOriginal(ctx, rec, r, in.Folder, in.UID)
		if refused != nil {
			return refused, nil, nil
		}
		d.InReplyTo, d.References = compose.ReplyReferences(original.References, original.MessageID)
		if in.Kind == kindForward {
			d.TextBody = compose.ForwardBody(lang, in.Text, signature, original)
			if in.Subject == nil {
				d.Subject = compose.ForwardSubject(original.Subject)
			}
		} else {
			mode := compose.ReplySender
			if in.Kind == kindReplyAll {
				mode = compose.ReplyAll
			}
			to, cc := compose.ReplyRecipients(original, mode, t.ownAddresses(rec))
			if in.To == nil {
				d.To = addressList(to)
			}
			if in.Cc == nil {
				d.Cc = addressList(cc)
			}
			d.TextBody = compose.ReplyBody(lang, in.Text, signature, original)
			if in.Subject == nil {
				d.Subject = compose.ReplySubject(original.Subject)
			}
		}
	}
	if _, reason := compose.RecipientProblem(d.To, d.Cc, d.Bcc); reason != "" {
		return refuse(rec, refusal{Message: reason}), nil, nil
	}
	messageID, raw, refused := t.build(rec, d)
	if refused != nil {
		return refused, nil, nil
	}

	folder, uid, err := r.SaveDraft(ctx, raw, messageID)
	if err != nil {
		return t.mailError(ctx, rec, err), nil, nil
	}
	rec.folder, rec.draftUID = folder, &uid
	st, err := r.MailboxState(ctx, folder)
	if err != nil {
		return t.mailError(ctx, rec, err), nil, nil
	}
	if err := t.h.opts.Assistants.RecordDraft(ctx, t.conn.UserID, auth.AssistantDraft{
		ConnectionID: t.conn.ID, AccountID: rec.accountID, Folder: folder,
		UIDValidity: st.UIDValidity, UID: uid, MessageID: messageID,
	}); err != nil {
		// The draft is saved, but without its row it isn't the assistant's
		// to update, so the call failed as far as the assistant can tell.
		return t.h.internal(ctx, rec, err), nil, nil
	}
	res, err := result(draftOut{Folder: folder, UID: uid, MessageID: "<" + messageID + ">"})
	return res, nil, err
}

func (t *tools) updateDraft(ctx context.Context, _ *sdk.CallToolRequest, in updateDraftInput) (*sdk.CallToolResult, any, error) {
	rec := recordFrom(ctx)
	if refused := t.checkAccount(ctx, rec, in.Account); refused != nil {
		return refused, nil, nil
	}
	if in.UID == 0 {
		return refuse(rec, refusal{Message: "uid is required"}), nil, nil
	}
	account := rec.account()
	notOwn := refusal{Reason: reasonNotOwn, Message: "this connection didn't write that draft, or it was changed since"}

	r, refused := t.open(ctx, rec)
	if refused != nil {
		return refused, nil, nil
	}
	defer t.close(ctx, r)

	roles, err := r.SpecialFolders(ctx)
	if err != nil {
		return t.mailError(ctx, rec, err), nil, nil
	}
	drafts := roles[imap.SpecialFolderDrafts]
	if drafts == "" {
		return refuse(rec, notOwn), nil, nil
	}
	rec.folder = drafts
	st, err := r.MailboxState(ctx, drafts)
	if err != nil {
		return t.mailError(ctx, rec, err), nil, nil
	}
	// Only the exact message this connection saved: a draft the person
	// edited has a new UID, which has no row.
	row, err := t.h.opts.Assistants.FindDraft(ctx, t.conn.UserID, rec.accountID, drafts, st.UIDValidity, in.UID)
	switch {
	case errors.Is(err, auth.ErrAssistantDraftNotFound):
		return refuse(rec, notOwn), nil, nil
	case err != nil:
		return t.h.internal(ctx, rec, err), nil, nil
	case row.ConnectionID != t.conn.ID:
		return refuse(rec, notOwn), nil, nil
	}
	gone := func() *sdk.CallToolResult {
		if err := t.h.opts.Assistants.ForgetDraft(ctx, t.conn.UserID, rec.accountID, drafts, st.UIDValidity, in.UID); err != nil {
			t.h.opts.Logger.WarnContext(ctx, "mcp: forgetting a gone draft failed", "connectionID", t.conn.ID, "error", err)
		}
		return refuse(rec, refusal{Reason: reasonNotFound, Message: "that draft is gone"})
	}

	current, err := r.FetchStructure(ctx, drafts, in.UID, st.UIDValidity)
	var notFound *imap.ErrNotFound
	if errors.As(err, &notFound) {
		return gone(), nil, nil
	}
	if err != nil {
		return t.mailError(ctx, rec, err), nil, nil
	}
	d := compose.Draft{
		From:    t.fromAddress(rec, account),
		To:      keepAddresses(in.To, current.Headers.To),
		Cc:      keepAddresses(in.Cc, current.Headers.Cc),
		Bcc:     keepAddresses(in.Bcc, current.Headers.Bcc),
		Subject: current.Headers.Subject,
	}
	if in.Subject != nil {
		d.Subject = *in.Subject
	}
	d.InReplyTo, d.References = keptThreading(current.Headers)
	if in.Text != nil {
		d.TextBody = *in.Text
	} else {
		text, err := bodyText(ctx, r, drafts, in.UID, st.UIDValidity, current)
		if errors.As(err, &notFound) {
			return gone(), nil, nil
		}
		if err != nil {
			return t.mailError(ctx, rec, err), nil, nil
		}
		d.TextBody = text
	}
	if _, reason := compose.RecipientProblem(d.To, d.Cc, d.Bcc); reason != "" {
		return refuse(rec, refusal{Message: reason}), nil, nil
	}
	messageID, raw, refused := t.build(rec, d)
	if refused != nil {
		return refused, nil, nil
	}

	// Held as the app holds it, so an autosave of the same draft and this
	// replace run one after the other and the second finds it gone.
	unlock := t.h.opts.LockDrafts(rec.accountID)
	folder, newUID, _, err := r.ReplaceDraft(ctx, in.UID, raw, messageID)
	unlock()
	var draftGone *imap.ErrDraftGone
	if errors.As(err, &draftGone) || errors.As(err, &notFound) {
		return gone(), nil, nil
	}
	if err != nil {
		return t.mailError(ctx, rec, err), nil, nil
	}
	rec.folder, rec.draftUID = folder, &newUID
	// An old copy the server couldn't remove stays, but it is no longer the
	// assistant's draft: the row follows the new one.
	if err := t.h.opts.Assistants.MoveDraft(ctx, t.conn.UserID, rec.accountID, drafts, st.UIDValidity, in.UID, newUID, messageID); err != nil {
		return t.h.internal(ctx, rec, err), nil, nil
	}
	res, err := result(draftOut{Folder: folder, UID: newUID, MessageID: "<" + messageID + ">"})
	return res, nil, err
}

// readOriginal reads the message replied to or forwarded: its headers and
// its whole text.
func (t *tools) readOriginal(ctx context.Context, rec *callRecord, r MailReader, folder string, uid uint32) (compose.Original, *sdk.CallToolResult) {
	summaries, uidValidity, err := r.FetchMessagesByUID(ctx, folder, []uint32{uid}, true)
	if err != nil {
		return compose.Original{}, t.mailError(ctx, rec, err)
	}
	if len(summaries) == 0 {
		return compose.Original{}, refuse(rec, refusal{Reason: reasonNotFound, Message: "no such message"})
	}
	st, err := r.FetchStructure(ctx, folder, uid, uidValidity)
	if err != nil {
		return compose.Original{}, t.mailError(ctx, rec, err)
	}
	text, err := bodyText(ctx, r, folder, uid, uidValidity, st)
	if err != nil {
		return compose.Original{}, t.mailError(ctx, rec, err)
	}
	h := st.Headers
	return compose.Original{
		From: h.From, To: h.To, Cc: h.Cc, ReplyTo: h.ReplyTo,
		Subject: h.Subject, Date: h.Date,
		MessageID: h.MessageID, References: h.References,
		Text: text,
	}, nil
}

// build composes d, or says why it can't be.
func (t *tools) build(rec *callRecord, d compose.Draft) (string, []byte, *sdk.CallToolResult) {
	messageID, raw, err := d.Build(t.h.opts.Now())
	var invalid *smtp.ErrInvalidMessage
	switch {
	case errors.Is(err, smtp.ErrMessageTooLarge):
		return "", nil, refuse(rec, refusal{Reason: reasonTooLarge, Message: "the draft is too large"})
	case errors.As(err, &invalid):
		return "", nil, refuse(rec, refusal{Message: invalid.Error()})
	case err != nil:
		return "", nil, fail(rec, refusal{Message: fmt.Sprintf("could not write the draft: %v", err)})
	}
	return messageID, raw, nil
}

// signatureText is the text of the person's signature id, "" for none or
// one deleted since.
func (t *tools) signatureText(ctx context.Context, id *string) (string, error) {
	if id == nil || *id == "" {
		return "", nil
	}
	signatures, err := t.h.opts.Signatures.ListSignatures(ctx, t.conn.UserID)
	if err != nil {
		return "", err
	}
	for _, s := range signatures {
		if s.ID == *id {
			return imap.HTMLToText(s.HTML), nil
		}
	}
	return "", nil
}

// fromAddress is the address a draft of the account is from, as the app
// fills it in.
func (t *tools) fromAddress(rec *callRecord, a auth.AccountSummary) string {
	if addr := accountAddress(rec.user, a); addr != "" {
		return addr
	}
	return a.IMAPUsername
}

// ownAddresses are every one of the person's accounts' addresses, which a
// reply never goes to.
func (t *tools) ownAddresses(rec *callRecord) []string {
	var own []string
	for _, a := range rec.accounts {
		if addr := t.fromAddress(rec, a); addr != "" {
			own = append(own, addr)
		}
	}
	return own
}

func addressList(as []compose.Address) []string {
	out := make([]string, 0, len(as))
	for _, a := range as {
		out = append(out, a.String())
	}
	return out
}

// keepAddresses is given when the assistant gave it, else the draft's
// header as it stands.
func keepAddresses(given []string, header string) []string {
	if given != nil {
		return given
	}
	return addressList(compose.ParseAddressList(header))
}

var messageIDs = regexp.MustCompile(`<[^<>\s]+>`)

// keptThreading is the draft's own In-Reply-To and References, so an
// updated reply stays in its conversation. Ids the headers can't carry are
// left out.
func keptThreading(h imap.MessageHeaders) (string, []string) {
	inReplyTo := messageIDs.FindString(h.InReplyTo)
	if compose.MessageIDProblem(inReplyTo) != "" {
		inReplyTo = ""
	}
	var refs []string
	for _, id := range messageIDs.FindAllString(h.References, -1) {
		if compose.MessageIDProblem(id) == "" {
			refs = append(refs, id)
		}
	}
	return inReplyTo, compose.TrimReferences(refs)
}

// skippedNames are the filters the mail server couldn't apply, by the
// names the tool's input gives them.
func skippedNames(skipped []imap.SearchFilter) []string {
	names := map[imap.SearchFilter]string{
		imap.SearchFilterSince:  "after",
		imap.SearchFilterUntil:  "before",
		imap.SearchFilterLarger: "largerThan",
	}
	out := make([]string, 0, len(skipped))
	for _, f := range skipped {
		name, ok := names[f]
		if !ok {
			name = strings.ToLower(string(f))
		}
		out = append(out, name)
	}
	return out
}
