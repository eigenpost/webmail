package importer

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"github.com/eigenpost/webmail/backend/internal/contacts"
	"github.com/eigenpost/webmail/backend/internal/mailadmin"
)

// Mailbox copies one mailbox of req, telling hooks how far it has got, and
// returns where it ended. A ctx that ends stops it where it is, with ctx's
// error; any other error carries the contract's code (Code).
func (im *Importer) Mailbox(ctx context.Context, req Request, address string, hooks Hooks) (MailboxProgress, error) {
	r := &run{im: im, req: req, address: address, hooks: hooks, p: MailboxProgress{Address: address, State: StateCopying}}
	// Callers settle the form once for every mailbox (ResolveForm); one
	// that didn't still signs in with the right one.
	resolved, err := im.ResolveForm(ctx, req)
	if err == nil {
		r.req = resolved
		err = r.mailbox(ctx)
	}
	switch {
	case err == nil:
		r.p.State = StateDone
	case ctx.Err() != nil:
		r.p.State, err = StateStopped, ctx.Err()
	default:
		r.p.State, r.p.Error = StateFailed, Code(err)
	}
	r.report()
	return r.p, err
}

// run is one mailbox being copied.
type run struct {
	im      *Importer
	req     Request
	address string
	hooks   Hooks
	p       MailboxProgress
	target  *target
}

func (r *run) report() {
	if r.hooks.Progress != nil {
		r.hooks.Progress(r.p)
	}
}

func (r *run) mailbox(ctx context.Context) error {
	r.report()
	log := r.im.logger().With("mailbox", r.address)
	src, err := connect(ctx, r.im.DialSource, r.req.Source.imap(), r.req.Login.credential(r.address), log)
	if errors.Is(err, errRefused) && r.req.Login.fallback != "" {
		// A Dovecot without master users refuses an authorization identity;
		// one with a separator configured takes the next form.
		log.Info("import: the source refused the first form; trying the next", "form", r.req.Login.Form, "next", r.req.Login.fallback)
		r.req.Login.Form, r.req.Login.fallback = r.req.Login.fallback, ""
		src, err = connect(ctx, r.im.DialSource, r.req.Source.imap(), r.req.Login.credential(r.address), log)
	}
	switch {
	case errors.Is(err, errRefused):
		return fail(ErrSourceSignIn, err)
	case err != nil:
		return fail(ErrSourceUnavailable, err)
	}
	if r.req.Login.Kind == KindMaster {
		r.p.Form = r.req.Login.Form
		r.report()
	}
	defer func() {
		if err := src.close(); err != nil {
			log.Debug("import: closing the source", "error", err)
		}
	}()
	folders, err := listFolders(src.client)
	if err != nil {
		return fail(ErrSourceUnavailable, err)
	}
	for _, f := range folders {
		status, err := src.client.Status(f.name, &imap.StatusOptions{NumMessages: true}).Wait()
		if err != nil {
			return fail(ErrSourceUnavailable, err)
		}
		if status.NumMessages != nil {
			r.p.Messages += int(*status.NumMessages)
		}
	}
	r.p.Folders = len(folders)
	r.report()

	password, kind, earlier, account, err := r.im.password(ctx, r.req.Domain, r.address)
	if err != nil {
		return err
	}
	r.p.Password = kind
	r.report()
	// The mailbox keeps the password it was given, which is the person's;
	// the import signs in with an app password of its own where the server
	// makes them, since a domain that requires a second factor refuses the
	// mailbox's password on IMAP and ManageSieve.
	value, remove, ok, err := r.im.appPassword(ctx, account, log)
	if err != nil {
		return err
	}
	if ok {
		defer remove()
		// A refusal then says nothing about the password someone may have
		// changed.
		password, earlier = value, false
	}
	r.target = &target{im: r.im, address: r.address, password: password, earlier: earlier, log: log}
	defer r.target.close()

	for _, f := range folders {
		copied, skipped, err := r.folder(ctx, src, f)
		if err != nil {
			return err
		}
		r.p.FoldersDone++
		r.report()
		if r.hooks.Folder != nil {
			r.hooks.Folder(r.address, f.name, copied, skipped)
		}
	}
	if err := r.contacts(ctx); err != nil {
		return err
	}
	return r.filters(ctx, log)
}

// folderInfo is one folder at the source.
type folderInfo struct {
	name  string
	delim rune
	// role is its special use, "" without one.
	role imap.MailboxAttr
}

// roles are the special uses a folder is matched by.
var roles = []imap.MailboxAttr{imap.MailboxAttrSent, imap.MailboxAttrDrafts, imap.MailboxAttrTrash, imap.MailboxAttrJunk, imap.MailboxAttrArchive}

// listOptions asks for special uses where the server needs asking: a server
// without LIST-EXTENDED refuses any option.
func listOptions(c *imapclient.Client) *imap.ListOptions {
	caps := c.Caps()
	if (caps.Has(imap.CapListExtended) || caps.Has(imap.CapIMAP4rev2)) && caps.Has(imap.CapSpecialUse) {
		return &imap.ListOptions{ReturnSpecialUse: true}
	}
	return nil
}

// listFolders lists the folders that can be opened, the virtual ones aside:
// their messages are in other folders.
func listFolders(c *imapclient.Client) ([]folderInfo, error) {
	data, err := c.List("", "*", listOptions(c)).Collect()
	if err != nil {
		return nil, err
	}
	var out []folderInfo
	for _, d := range data {
		if slices.Contains(d.Attrs, imap.MailboxAttrNoSelect) || slices.Contains(d.Attrs, imap.MailboxAttrNonExistent) ||
			slices.Contains(d.Attrs, imap.MailboxAttrAll) || slices.Contains(d.Attrs, imap.MailboxAttrFlagged) {
			continue
		}
		f := folderInfo{name: d.Mailbox, delim: d.Delim}
		if strings.EqualFold(f.name, "INBOX") {
			f.name = "INBOX"
		}
		for _, role := range roles {
			if slices.Contains(d.Attrs, role) {
				f.role = role
				break
			}
		}
		out = append(out, f)
	}
	return out, nil
}

// meta is what is known of a source message before it is copied.
type meta struct {
	uid   imap.UID
	flags []imap.Flag
	date  time.Time
	size  int64
	id    string
}

// key is what makes two messages the same here: Message-ID, internal date
// (to the second, as IMAP keeps it) and size.
func (m meta) key() string {
	return m.id + "\x00" + strconv.FormatInt(m.date.Unix(), 10) + "\x00" + strconv.FormatInt(m.size, 10)
}

func metaOf(b *imapclient.FetchMessageBuffer) meta {
	m := meta{uid: b.UID, date: b.InternalDate, size: b.RFC822Size}
	if b.Envelope != nil {
		m.id = b.Envelope.MessageID
	}
	for _, f := range b.Flags {
		// \Recent belongs to the session that sees a message first; no client may set it.
		if !strings.EqualFold(string(f), `\Recent`) {
			m.flags = append(m.flags, f)
		}
	}
	return m
}

var metaItems = &imap.FetchOptions{UID: true, Flags: true, InternalDate: true, RFC822Size: true, Envelope: true}

// folder copies one folder and records it finished. It returns what it
// copied and what it found already there.
func (r *run) folder(ctx context.Context, src *session, f folderInfo) (copied, skipped int, err error) {
	sel, err := src.client.Select(f.name, &imap.SelectOptions{ReadOnly: true}).Wait()
	if err != nil {
		return 0, 0, sourceErr(ctx, err)
	}
	var since uint32
	validity, last, ok, err := r.im.Store.Folder(ctx, r.address, f.name)
	if err != nil {
		return 0, 0, fail(ErrInternal, err)
	}
	if ok && validity == sel.UIDValidity {
		since = last
	}
	var pending []meta
	if sel.NumMessages > 0 {
		set := imap.UIDSet{imap.UIDRange{Start: imap.UID(since + 1), Stop: 0}}
		list, err := src.client.Fetch(set, metaItems).Collect()
		if err != nil {
			return 0, 0, sourceErr(ctx, err)
		}
		for _, b := range list {
			// n:* names the last message even when its UID is below n.
			if uint32(b.UID) > since {
				pending = append(pending, metaOf(b))
			}
		}
	}
	skipped = max(int(sel.NumMessages)-len(pending), 0)
	r.p.Skipped += skipped
	r.report()
	highest := since
	if len(pending) > 0 {
		name, err := r.target.folderFor(ctx, f)
		if err != nil {
			return copied, skipped, err
		}
		present, err := r.target.present(ctx, name)
		if err != nil {
			return copied, skipped, err
		}
		// Oldest first, so the new UIDs follow date order.
		slices.SortStableFunc(pending, func(a, b meta) int {
			return cmp.Or(a.date.Compare(b.date), cmp.Compare(a.uid, b.uid))
		})
		for _, m := range pending {
			if err := ctx.Err(); err != nil {
				return copied, skipped, err
			}
			highest = max(highest, uint32(m.uid))
			if present[m.key()] > 0 {
				present[m.key()]--
				skipped++
				r.p.Skipped++
				r.report()
				continue
			}
			done, err := r.copyMessage(ctx, src, name, m)
			if err != nil {
				return copied, skipped, err
			}
			if done {
				copied++
				r.p.Copied++
			} else {
				skipped++
				r.p.Skipped++
			}
			r.report()
		}
	}
	if err := r.im.Store.SaveFolder(ctx, r.address, f.name, sel.UIDValidity, highest); err != nil {
		return copied, skipped, fail(ErrInternal, err)
	}
	return copied, skipped, nil
}

// copyMessage streams one message from the source into folder on the
// bundled server, with its flags and internal date. It reports false for a
// message removed at the source meanwhile.
func (r *run) copyMessage(ctx context.Context, src *session, folder string, m meta) (bool, error) {
	cmd := src.client.Fetch(imap.UIDSetNum(m.uid), &imap.FetchOptions{
		UID: true, BodySection: []*imap.FetchItemBodySection{{Peek: true}},
	})
	copied, copyErr := r.target.appendFrom(ctx, cmd, folder, m)
	if err := cmd.Close(); err != nil && copyErr == nil {
		return false, sourceErr(ctx, err)
	}
	return copied, copyErr
}

// sourceErr is a failed command at the source: the stop, when ctx ended.
func sourceErr(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return fail(ErrSourceUnavailable, err)
}

// contacts copies the mailbox's address books once, when the source has
// CardDAV and the login can reach it.
func (r *run) contacts(ctx context.Context) error {
	if r.req.Contacts == "" {
		return nil
	}
	cred, ok := r.req.Login.davCredential(r.address)
	if !ok {
		return nil
	}
	done, err := r.im.Store.ContactsCopied(ctx, r.address)
	if err != nil {
		return fail(ErrInternal, err)
	}
	if done {
		return nil
	}
	read := r.im.ReadContacts
	if read == nil {
		read = func(ctx context.Context, url, username, password string) ([]contacts.Imported, error) {
			return contacts.ReadAllCardDAV(ctx, url, username, password, maxCards)
		}
	}
	cards, err := read(ctx, r.req.Contacts, cred.username, cred.password)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		// The mail is in; contacts stay unread (null) and the next run tries again.
		r.im.logger().Warn("import: reading contacts failed", "mailbox", r.address, "error", err)
		return nil
	}
	if err := r.im.Store.SaveContacts(ctx, r.address, cards); err != nil {
		return fail(ErrInternal, err)
	}
	n := len(cards)
	r.p.Contacts = &n
	r.report()
	return nil
}

// password readies the mailbox on the bundled server and returns the
// password to sign in to it with, as the contract's table says: Eigenpost's
// held one, else the one an earlier import gave it (earlier), else a new one
// on a mailbox created now. account is the mailbox's account name there.
func (im *Importer) password(ctx context.Context, domain, address string) (password, kind string, earlier bool, account string, err error) {
	localparts, _, err := im.Bundled.DomainLocalparts(ctx, domain)
	if err != nil {
		return "", "", false, "", bundledErr(ctx, err)
	}
	localPart, _, _ := strings.Cut(address, "@")
	for lp, name := range localparts {
		if strings.EqualFold(lp, localPart) {
			account = name
		}
	}
	held, ok, err := im.Store.HeldPassword(ctx, address)
	if err != nil {
		return "", "", false, "", fail(ErrInternal, err)
	}
	if ok {
		if account == "" {
			err = im.Bundled.CreateMailbox(ctx, address, held)
		} else {
			err = im.Bundled.SetPassword(ctx, account, held)
		}
		var rejected *mailadmin.ErrRejected
		switch {
		case err == nil:
			if account == "" {
				// CreateMailbox names the account after the address.
				account = address
			}
			return held, PasswordKept, false, account, nil
		case errors.As(err, &rejected):
			// The bundled server won't take it (too short for it, say): the
			// mailbox is given its own, as if Eigenpost held none.
			im.logger().Info("import: the bundled server refused the held password", "mailbox", address)
		default:
			return "", "", false, "", bundledErr(ctx, err)
		}
	}
	if account != "" {
		earlierPassword, ok, err := im.Store.ImportPassword(ctx, address)
		if err != nil {
			return "", "", false, "", fail(ErrInternal, err)
		}
		if !ok {
			return "", "", false, "", fail(ErrNoPassword, errors.New("the mailbox is there and Eigenpost holds no password for it"))
		}
		return earlierPassword, PasswordReset, true, account, nil
	}
	// Kept before the mailbox exists, so a run stopped in between still knows it.
	password = rand.Text()
	if err := im.Store.SaveImportPassword(ctx, address, password); err != nil {
		return "", "", false, "", fail(ErrInternal, err)
	}
	if err := im.Bundled.CreateMailbox(ctx, address, password); err != nil {
		return "", "", false, "", bundledErr(ctx, err)
	}
	return password, PasswordReset, false, address, nil
}

// importAppPasswordName is the name of the app password an import signs in to
// the bundled mailbox with, for the time of its run.
const importAppPasswordName = "Eigenpost import"

// appPasswordRemoveLimit bounds removing the import's app password once the
// run has ended, however it ended.
const appPasswordRemoveLimit = 15 * time.Second

// appPassword makes the import's app password for account on the bundled
// server, limited to mail, after removing one a run stopped before it could.
// ok is false on a server that makes none, where the mailbox's password signs
// in as before. remove takes it away again and only logs a failure: the next
// run removes what is left. The value is never logged.
func (im *Importer) appPassword(ctx context.Context, account string, log *slog.Logger) (value string, remove func(), ok bool, err error) {
	existing, err := im.Bundled.AppPasswords(ctx, account)
	if errors.Is(err, mailadmin.ErrNotSupported) {
		return "", nil, false, nil
	}
	if err != nil {
		return "", nil, false, bundledErr(ctx, err)
	}
	for _, p := range existing {
		if p.Name != importAppPasswordName {
			continue
		}
		if err := im.Bundled.RemoveAppPassword(ctx, account, p.ID); err != nil && !errors.Is(err, mailadmin.ErrNotFound) {
			return "", nil, false, bundledErr(ctx, err)
		}
		log.Info("import: removed the app password an earlier run left")
	}
	made, err := im.Bundled.AppPasswordAdd(ctx, account, importAppPasswordName, "mail")
	if errors.Is(err, mailadmin.ErrNotSupported) {
		// Listed but not made by the administrator: a mox from before.
		return "", nil, false, nil
	}
	if err != nil {
		return "", nil, false, bundledErr(ctx, err)
	}
	remove = func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), appPasswordRemoveLimit)
		defer cancel()
		if err := im.Bundled.RemoveAppPassword(ctx, account, made.ID); err != nil && !errors.Is(err, mailadmin.ErrNotFound) {
			log.Warn("import: removing the import's app password failed; the next run removes it", "error", err)
		}
	}
	return made.Value, remove, true, nil
}

func bundledErr(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var rejected *mailadmin.ErrRejected
	if errors.As(err, &rejected) {
		return fail(ErrRejected, err)
	}
	return fail(ErrBundled, fmt.Errorf("bundled server: %w", err))
}

// errGone is a source message that was removed before it could be read.
var errGone = errors.New("import: message gone")

// literalOf is the body section of the next message cmd answers, or errGone.
func literalOf(cmd *imapclient.FetchCommand) (imap.LiteralReader, error) {
	msg := cmd.Next()
	if msg == nil {
		return nil, errGone
	}
	for item := msg.Next(); item != nil; item = msg.Next() {
		if body, ok := item.(imapclient.FetchItemDataBodySection); ok && body.Literal != nil {
			return body.Literal, nil
		}
	}
	return nil, errGone
}

// errWriter remembers whether a copy failed writing, to tell which side broke.
type errWriter struct {
	w   io.Writer
	err error
}

func (e *errWriter) Write(p []byte) (int, error) {
	n, err := e.w.Write(p)
	if err != nil {
		e.err = err
	}
	return n, err
}
