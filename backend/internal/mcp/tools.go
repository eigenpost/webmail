package mcp

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/conversation"
	"github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/eigenpost/webmail/backend/internal/searchfilter"
)

// readTools are the tools every connection has.
var readTools = map[string]bool{
	"list_accounts":     true,
	"list_folders":      true,
	"search_messages":   true,
	"read_message":      true,
	"read_conversation": true,
}

// allFolders is search_messages' folder for every folder at once.
const allFolders = "all"

// conversationWindow is how many of a folder's newest messages a
// conversation is looked for in, as many as the app's conversation index
// starts with.
const conversationWindow = 2000

// tools answers one request's tool calls for one connection.
type tools struct {
	h    *Handler
	conn auth.AssistantConnection
}

type noInput struct{}

type accountInput struct {
	Account string `json:"account" jsonschema:"the account's id, from list_accounts"`
}

type searchInput struct {
	Account string        `json:"account" jsonschema:"the account's id, from list_accounts"`
	Folder  string        `json:"folder" jsonschema:"a folder name from list_folders, or all to search every folder"`
	Query   string        `json:"query,omitempty" jsonschema:"words to find in the subject, sender or text; optional when a filter is given"`
	Filters *filtersInput `json:"filters,omitempty" jsonschema:"filters, all of which must match"`
	Limit   int           `json:"limit,omitempty" jsonschema:"how many messages to return, at most 50 (the default)"`
	Cursor  string        `json:"cursor,omitempty" jsonschema:"the next value of the previous page, to continue it"`
}

type filtersInput struct {
	Unread      bool   `json:"unread,omitempty" jsonschema:"only unread messages"`
	Flagged     bool   `json:"flagged,omitempty" jsonschema:"only flagged messages"`
	Attachments bool   `json:"attachments,omitempty" jsonschema:"only messages with attachments"`
	From        string `json:"from,omitempty" jsonschema:"text the From header contains"`
	To          string `json:"to,omitempty" jsonschema:"text the To or Cc header contains"`
	After       string `json:"after,omitempty" jsonschema:"only messages received on or after this day, YYYY-MM-DD"`
	Before      string `json:"before,omitempty" jsonschema:"only messages received on or before this day, YYYY-MM-DD"`
	LargerThan  *int   `json:"largerThan,omitempty" jsonschema:"only messages larger than this many megabytes, 1 to 1000"`
}

type messageInput struct {
	Account string `json:"account" jsonschema:"the account's id, from list_accounts"`
	Folder  string `json:"folder" jsonschema:"the message's folder"`
	UID     uint32 `json:"uid" jsonschema:"the message's uid in that folder"`
}

type accountOut struct {
	ID      string `json:"id"`
	Address string `json:"address"`
	Name    string `json:"name"`
}

type folderOut struct {
	Name   string `json:"name"`
	Role   string `json:"role"`
	Unread uint32 `json:"unread"`
	Total  uint32 `json:"total"`
}

var readOnly = &sdk.ToolAnnotations{ReadOnlyHint: true, IdempotentHint: true}

// registerRead adds the read tools to s.
func (t *tools) registerRead(s *sdk.Server) {
	sdk.AddTool(s, &sdk.Tool{
		Name:        "list_accounts",
		Description: "Lists the mail accounts this connection may use.",
		Annotations: readOnly,
	}, t.listAccounts)
	sdk.AddTool(s, &sdk.Tool{
		Name:        "list_folders",
		Description: "Lists an account's folders with their role (inbox, drafts, sent, archive, trash, junk or empty) and unread and total counts.",
		Annotations: readOnly,
	}, t.listFolders)
	sdk.AddTool(s, &sdk.Tool{
		Name:        "search_messages",
		Description: "Searches an account's mail, newest first, with the same search and filters as the app. Returns at most 50 messages and a next cursor when there are more.",
		Annotations: readOnly,
	}, t.searchMessages)
	sdk.AddTool(s, &sdk.Tool{
		Name:        "read_message",
		Description: "Reads one message: headers, text, and attachment names and sizes. Long text is cut and says so.",
		Annotations: readOnly,
	}, t.readMessage)
	sdk.AddTool(s, &sdk.Tool{
		Name:        "read_conversation",
		Description: "Reads the conversation a message is in, oldest first, at most 50 messages, each with headers, text and attachment names and sizes.",
		Annotations: readOnly,
	}, t.readConversation)
}

func (t *tools) listAccounts(ctx context.Context, _ *sdk.CallToolRequest, _ noInput) (*sdk.CallToolResult, any, error) {
	rec := recordFrom(ctx)
	accounts, err := t.h.opts.People.ListAccounts(ctx, t.conn.UserID)
	if err != nil {
		return t.h.internal(ctx, rec, err), nil, nil
	}
	out := []accountOut{}
	for _, a := range accounts {
		if t.conn.Granted(a.ID) {
			out = append(out, accountOut{ID: a.ID, Address: accountAddress(rec.user, a), Name: a.IMAPUsername})
		}
	}
	res, err := result(map[string]any{"accounts": out})
	return res, nil, err
}

// accountAddress is the account's own address, as the app's account list
// gives it: the sign-in address for the primary account, else the IMAP
// username when it is an address, else "".
func accountAddress(user auth.User, a auth.AccountSummary) string {
	if a.IsPrimary && user.SignInAddress != nil {
		if addr, err := config.NormalizeAddress(*user.SignInAddress); err == nil {
			return addr
		}
	}
	if addr, err := config.NormalizeAddress(a.IMAPUsername); err == nil {
		return addr
	}
	return ""
}

func (t *tools) listFolders(ctx context.Context, _ *sdk.CallToolRequest, in accountInput) (*sdk.CallToolResult, any, error) {
	rec := recordFrom(ctx)
	if refused := t.checkAccount(ctx, rec, in.Account); refused != nil {
		return refused, nil, nil
	}
	r, refused := t.open(ctx, rec)
	if refused != nil {
		return refused, nil, nil
	}
	defer t.close(ctx, r)

	folders, _, err := r.ListFolders(ctx)
	if err != nil {
		return t.mailError(ctx, rec, err), nil, nil
	}
	roles := map[string]string{}
	for _, kind := range []imap.SpecialFolder{imap.SpecialFolderDrafts, imap.SpecialFolderSent, imap.SpecialFolderArchive, imap.SpecialFolderTrash, imap.SpecialFolderJunk} {
		if name, err := imap.SpecialFolderIn(folders, kind); err == nil {
			if _, taken := roles[name]; !taken {
				roles[name] = string(kind)
			}
		}
	}
	out := []folderOut{}
	for _, f := range folders {
		if hasFlag(f.Attributes, `\Noselect`) || hasFlag(f.Attributes, `\NonExistent`) {
			continue
		}
		role := roles[f.Name]
		if strings.EqualFold(f.Name, "INBOX") {
			role = "inbox"
		}
		out = append(out, folderOut{Name: f.Name, Role: role, Unread: f.Unseen, Total: f.Exists})
	}
	res, err := result(map[string]any{"folders": out})
	return res, nil, err
}

func (t *tools) searchMessages(ctx context.Context, _ *sdk.CallToolRequest, in searchInput) (*sdk.CallToolResult, any, error) {
	rec := recordFrom(ctx)
	if refused := t.checkAccount(ctx, rec, in.Account); refused != nil {
		return refused, nil, nil
	}
	q, bad := buildSearch(in)
	if bad != "" {
		return refuse(rec, refusal{Message: bad}), nil, nil
	}
	limit := q.Window.Limit
	// One more than a page says whether another follows.
	q.Window.Limit++
	if q.Scope == imap.SearchScopeFolder {
		rec.folder = in.Folder
	}

	r, refused := t.open(ctx, rec)
	if refused != nil {
		return refused, nil, nil
	}
	defer t.close(ctx, r)

	results, skipped, err := r.Search(ctx, in.Folder, q)
	if err != nil {
		return t.mailError(ctx, rec, err), nil, nil
	}
	var next *string
	if len(results) > limit {
		results = results[:limit]
		last := results[limit-1]
		cursor := strconv.FormatUint(uint64(last.Message.UID), 10)
		if q.Scope == imap.SearchScopeAllFolders {
			cursor = last.Folder + ":" + cursor
		}
		next = &cursor
	}
	messages := make([]summaryOut, 0, len(results))
	for _, res := range results {
		messages = append(messages, newSummary(res.Folder, res.Message))
	}
	n := len(messages)
	rec.count = &n
	res, err := result(map[string]any{"messages": messages, "next": next, "skipped": skippedNames(skipped)})
	return res, nil, err
}

// filterFields names searchfilter's fields as the tool's input does.
var filterFields = map[searchfilter.Field]string{
	searchfilter.FieldFrom:   "filters.from",
	searchfilter.FieldTo:     "filters.to",
	searchfilter.FieldSince:  "filters.after",
	searchfilter.FieldUntil:  "filters.before",
	searchfilter.FieldLarger: "filters.largerThan",
}

// buildSearch turns the tool's input into the query the app's search runs
// for the same choice, or says what is wrong with it.
func buildSearch(in searchInput) (imap.SearchQuery, string) {
	if in.Folder == "" {
		return imap.SearchQuery{}, "folder is required; all searches every folder"
	}
	var raw searchfilter.Input
	if f := in.Filters; f != nil {
		raw = searchfilter.Input{
			Unread: f.Unread, Flagged: f.Flagged, Attachments: f.Attachments,
			From: f.From, To: f.To, Since: f.After, Until: f.Before,
		}
		if f.LargerThan != nil {
			raw.Larger = strconv.Itoa(*f.LargerThan)
		}
	}
	filters, bad := searchfilter.Parse(raw)
	if bad != nil {
		return imap.SearchQuery{}, filterFields[bad.Field] + ": " + bad.Message
	}
	if in.Query == "" && filters.IsZero() {
		return imap.SearchQuery{}, "query or a filter is required"
	}

	q := imap.SearchQuery{Keyword: in.Query, Filters: filters, Scope: imap.SearchScopeFolder}
	switch {
	case in.Limit < 0:
		return imap.SearchQuery{}, "limit must be from 1 to 50"
	case in.Limit == 0 || in.Limit > maxMessages:
		q.Window.Limit = maxMessages
	default:
		q.Window.Limit = in.Limit
	}
	if in.Folder == allFolders {
		q.Scope = imap.SearchScopeAllFolders
	}
	if in.Cursor != "" {
		if q.Scope == imap.SearchScopeAllFolders {
			i := strings.LastIndexByte(in.Cursor, ':')
			uid, err := strconv.ParseUint(in.Cursor[i+1:], 10, 32)
			if i <= 0 || err != nil || uid == 0 {
				return imap.SearchQuery{}, "cursor is not one this search returned"
			}
			q.After = &imap.SearchCursor{Folder: in.Cursor[:i], UID: uint32(uid)}
		} else {
			uid, err := strconv.ParseUint(in.Cursor, 10, 32)
			if err != nil || uid == 0 {
				return imap.SearchQuery{}, "cursor is not one this search returned"
			}
			q.Window.Before = uint32(uid)
		}
	}
	return q, ""
}

func (t *tools) readMessage(ctx context.Context, _ *sdk.CallToolRequest, in messageInput) (*sdk.CallToolResult, any, error) {
	rec := recordFrom(ctx)
	if refused := t.checkAccount(ctx, rec, in.Account); refused != nil {
		return refused, nil, nil
	}
	if refused := checkMessage(rec, in); refused != nil {
		return refused, nil, nil
	}
	rec.folder = in.Folder
	r, refused := t.open(ctx, rec)
	if refused != nil {
		return refused, nil, nil
	}
	defer t.close(ctx, r)

	summaries, uidValidity, err := r.FetchMessagesByUID(ctx, in.Folder, []uint32{in.UID}, false)
	if err != nil {
		return t.mailError(ctx, rec, err), nil, nil
	}
	if len(summaries) == 0 {
		return refuse(rec, refusal{Reason: reasonNotFound, Message: "no such message"}), nil, nil
	}
	budget := &textBudgetLeft{left: textBudget}
	msg, err := readOne(ctx, r, in.Folder, uidValidity, summaries[0], budget)
	if err != nil {
		return t.mailError(ctx, rec, err), nil, nil
	}
	n := 1
	rec.count = &n
	res, err := result(msg)
	return res, nil, err
}

func (t *tools) readConversation(ctx context.Context, _ *sdk.CallToolRequest, in messageInput) (*sdk.CallToolResult, any, error) {
	rec := recordFrom(ctx)
	if refused := t.checkAccount(ctx, rec, in.Account); refused != nil {
		return refused, nil, nil
	}
	if refused := checkMessage(rec, in); refused != nil {
		return refused, nil, nil
	}
	rec.folder = in.Folder
	r, refused := t.open(ctx, rec)
	if refused != nil {
		return refused, nil, nil
	}
	defer t.close(ctx, r)

	members, err := conversationOf(ctx, r, in.Folder, in.UID)
	if err != nil {
		return t.mailError(ctx, rec, err), nil, nil
	}
	if len(members) == 0 {
		return refuse(rec, refusal{Reason: reasonNotFound, Message: "no such message"}), nil, nil
	}
	if len(members) > maxMessages {
		members = members[len(members)-maxMessages:]
	}

	// One FETCH per folder for the rows, then each message's structure
	// and text.
	byFolder := map[string][]uint32{}
	for _, m := range members {
		byFolder[m.Folder] = append(byFolder[m.Folder], m.UID)
	}
	type found struct {
		summary     imap.MessageSummary
		uidValidity uint32
	}
	rows := map[string]map[uint32]found{}
	for folder, uids := range byFolder {
		summaries, uidValidity, err := r.FetchMessagesByUID(ctx, folder, uids, false)
		if err != nil {
			return t.mailError(ctx, rec, err), nil, nil
		}
		rows[folder] = map[uint32]found{}
		for _, s := range summaries {
			rows[folder][s.UID] = found{s, uidValidity}
		}
	}
	budget := &textBudgetLeft{left: textBudget}
	out := make([]messageOut, 0, len(members))
	for _, m := range members {
		f, ok := rows[m.Folder][m.UID]
		if !ok {
			continue // expunged meanwhile
		}
		msg, err := readOne(ctx, r, m.Folder, f.uidValidity, f.summary, budget)
		var notFound *imap.ErrNotFound
		if errors.As(err, &notFound) {
			continue
		}
		if err != nil {
			return t.mailError(ctx, rec, err), nil, nil
		}
		out = append(out, msg)
	}
	n := len(out)
	rec.count = &n
	res, err := result(map[string]any{"messages": out})
	return res, nil, err
}

func checkMessage(rec *callRecord, in messageInput) *sdk.CallToolResult {
	switch {
	case in.Folder == "":
		return refuse(rec, refusal{Message: "folder is required"})
	case in.UID == 0:
		return refuse(rec, refusal{Message: "uid is required"})
	}
	return nil
}

// readOne reads one message whole, its text within budget.
func readOne(ctx context.Context, r MailReader, folder string, uidValidity uint32, s imap.MessageSummary, budget *textBudgetLeft) (messageOut, error) {
	st, err := r.FetchStructure(ctx, folder, s.UID, uidValidity)
	if err != nil {
		return messageOut{}, err
	}
	text, err := bodyText(ctx, r, folder, s.UID, uidValidity, st)
	if err != nil {
		return messageOut{}, err
	}
	m := messageOut{
		summaryOut:  newSummary(folder, s),
		Cc:          formatAddresses(s.Envelope.Cc),
		ReplyTo:     st.Headers.ReplyTo,
		MessageID:   st.Headers.MessageID,
		Attachments: attachmentsOf(st),
	}
	// The headers as written, whole, where the message has them.
	for _, h := range []struct {
		dst *string
		v   string
	}{{&m.From, st.Headers.From}, {&m.To, st.Headers.To}, {&m.Cc, st.Headers.Cc}, {&m.Subject, st.Headers.Subject}} {
		if h.v != "" {
			*h.dst = h.v
		}
	}
	budget.fit(&m, text)
	return m, nil
}

// conversationOf finds the conversation of folder/uid as the app links
// one: among the folder's and Sent's newest messages, by Message-ID,
// In-Reply-To and References, oldest first. Drafts, Trash and Spam are
// never grouped: the message alone.
func conversationOf(ctx context.Context, r MailReader, folder string, uid uint32) ([]conversation.Entry, error) {
	roles, err := r.SpecialFolders(ctx)
	if err != nil {
		return nil, err
	}
	st, err := r.MailboxState(ctx, folder)
	if err != nil {
		return nil, err
	}
	alone := false
	for _, kind := range []imap.SpecialFolder{imap.SpecialFolderDrafts, imap.SpecialFolderTrash, imap.SpecialFolderJunk} {
		if name := roles[kind]; name != "" && name == folder {
			alone = true
		}
	}

	var entries []conversation.Entry
	if !alone {
		if entries, err = windowEntries(ctx, r, folder, st); err != nil {
			return nil, err
		}
		if sent := roles[imap.SpecialFolderSent]; sent != "" && sent != folder {
			sentState, err := r.MailboxState(ctx, sent)
			if err != nil {
				return nil, err
			}
			more, err := windowEntries(ctx, r, sent, sentState)
			if err != nil {
				return nil, err
			}
			entries = append(entries, more...)
		}
	}
	if !slices.ContainsFunc(entries, func(e conversation.Entry) bool { return e.Folder == folder && e.UID == uid }) {
		// Below the window, or never grouped: the message itself.
		got, err := r.ConversationEntries(ctx, folder, st.UIDValidity, []uint32{uid})
		if err != nil {
			return nil, err
		}
		if len(got) == 0 {
			return nil, nil
		}
		entries = append(entries, got...)
	}
	return conversation.Of(entries, folder, uid), nil
}

// windowEntries reads the linking headers of folder's newest messages.
func windowEntries(ctx context.Context, r MailReader, folder string, st imap.MailboxState) ([]conversation.Entry, error) {
	uids, err := r.FolderUIDs(ctx, folder, st.UIDValidity)
	if err != nil {
		return nil, err
	}
	if len(uids) > conversationWindow {
		uids = uids[len(uids)-conversationWindow:]
	}
	if len(uids) == 0 {
		return nil, nil
	}
	return r.ConversationEntries(ctx, folder, st.UIDValidity, uids)
}

// checkAccount refuses an account the connection wasn't granted or the
// person no longer has, before anything reaches a mail server, and notes
// the account in the record once it is known to be theirs.
func (t *tools) checkAccount(ctx context.Context, rec *callRecord, accountID string) *sdk.CallToolResult {
	notGranted := refusal{Reason: reasonAccount, Message: "this connection can't use that account"}
	if accountID == "" || !t.conn.Granted(accountID) {
		return refuse(rec, notGranted)
	}
	accounts, err := t.h.opts.People.ListAccounts(ctx, t.conn.UserID)
	if err != nil {
		return t.h.internal(ctx, rec, err)
	}
	i := slices.IndexFunc(accounts, func(a auth.AccountSummary) bool { return a.ID == accountID })
	if i < 0 {
		return refuse(rec, notGranted)
	}
	rec.accountID, rec.accounts = accountID, accounts
	if accounts[i].CredentialStatus == auth.CredentialStatusNeedsUpdate {
		// The app shows the same until the person signs the account in again.
		return refuse(rec, refusal{Reason: reasonCredentials, Message: "Sign-in to the mail server failed"})
	}
	return nil
}

// open starts a mail session on the record's account, checked by
// checkAccount.
func (t *tools) open(ctx context.Context, rec *callRecord) (MailReader, *sdk.CallToolResult) {
	r, err := t.h.opts.Resolve(ctx, t.conn.UserID, rec.accountID)
	if err != nil {
		return nil, t.mailError(ctx, rec, err)
	}
	return r, nil
}

func (t *tools) close(ctx context.Context, r MailReader) {
	if err := r.Close(context.WithoutCancel(ctx)); err != nil {
		t.h.opts.Logger.WarnContext(ctx, "mcp: closing a mail session failed", "error", err)
	}
}

// mailError answers a mail session's error with the reason the app would
// give for it.
func (t *tools) mailError(ctx context.Context, rec *callRecord, err error) *sdk.CallToolResult {
	var reauth *imap.ErrReauthRequired
	var unavailable *imap.ErrUnavailable
	var notFound *imap.ErrNotFound
	var stale *imap.ErrUIDValidityChanged
	var unsupported *imap.ErrUnsupported
	switch {
	case errors.As(err, &reauth):
		return refuse(rec, refusal{Reason: reasonCredentials, Message: "Sign-in to the mail server failed"})
	case errors.As(err, &unavailable), imap.IsConnectionFailure(err), errors.Is(err, context.DeadlineExceeded):
		return fail(rec, refusal{Reason: reasonUnreachable, Message: "Mail server did not respond"})
	case errors.As(err, &notFound), errors.Is(err, imap.ErrFolderGone), errors.As(err, &stale):
		return refuse(rec, refusal{Reason: reasonNotFound, Message: "Not found"})
	case errors.Is(err, auth.ErrMailAccountNotFound):
		return refuse(rec, refusal{Reason: reasonAccount, Message: "this connection can't use that account"})
	case errors.As(err, &unsupported):
		return fail(rec, refusal{Message: "Not supported by the mail server"})
	case errors.Is(err, context.Canceled):
		return fail(rec, refusal{Message: "the call was cancelled"})
	}
	return t.h.internal(ctx, rec, err)
}
