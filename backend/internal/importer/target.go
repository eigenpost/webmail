package importer

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

// target is the mailbox on the bundled server, connected the first time
// there is something to copy, so a run with nothing new never signs in.
type target struct {
	im       *Importer
	address  string
	password string
	// earlier is whether password is the one an earlier import set, which
	// someone may have changed since.
	earlier bool
	log     *slog.Logger

	s *session
	// delim is the server's hierarchy separator; roles its folders by special
	// use; names every folder it has.
	delim     rune
	roles     map[imap.MailboxAttr]string
	names     map[string]bool
	createUse bool
}

// open signs in, once, and reads the folders.
func (t *target) open(ctx context.Context) error {
	if t.s != nil {
		return nil
	}
	s, err := connect(ctx, t.im.DialTarget, t.im.Target, credential{username: t.address, password: t.password}, t.log)
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.Is(err, errRefused) && t.earlier:
		return fail(ErrPasswordChanged, err)
	case err != nil:
		return fail(ErrBundled, err)
	}
	t.s = s
	data, err := s.client.List("", "*", listOptions(s.client)).Collect()
	if err != nil {
		return t.err(ctx, err)
	}
	t.roles, t.names = map[imap.MailboxAttr]string{}, map[string]bool{}
	for _, d := range data {
		t.names[d.Mailbox] = true
		if t.delim == 0 {
			t.delim = d.Delim
		}
		for _, role := range roles {
			if _, taken := t.roles[role]; !taken && containsAttr(d.Attrs, role) {
				t.roles[role] = d.Mailbox
			}
		}
	}
	t.createUse = s.client.Caps().Has(imap.CapCreateSpecialUse)
	return nil
}

func containsAttr(attrs []imap.MailboxAttr, a imap.MailboxAttr) bool {
	for _, x := range attrs {
		if strings.EqualFold(string(x), string(a)) {
			return true
		}
	}
	return false
}

func (t *target) close() {
	if t.s == nil {
		return
	}
	if err := t.s.close(); err != nil {
		t.log.Debug("import: closing the bundled server's connection", "error", err)
	}
}

// err is a failed command on the bundled server: a refusal (over its size
// limit, a name it won't take) is rejected, anything else unavailable.
func (t *target) err(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var refusal *imap.Error
	if errors.As(err, &refusal) {
		return fail(ErrRejected, err)
	}
	return fail(ErrBundled, err)
}

// folderFor is the folder f's mail goes to, created when missing: the one
// with f's special use, else the one of f's name.
func (t *target) folderFor(ctx context.Context, f folderInfo) (string, error) {
	if err := t.open(ctx); err != nil {
		return "", err
	}
	if f.role != "" {
		if name, ok := t.roles[f.role]; ok {
			return name, nil
		}
	}
	name := mapName(f.name, f.delim, t.delim)
	if strings.EqualFold(name, "INBOX") {
		return "INBOX", nil
	}
	if t.names[name] {
		return name, nil
	}
	var options *imap.CreateOptions
	if f.role != "" && t.createUse {
		options = &imap.CreateOptions{SpecialUse: []imap.MailboxAttr{f.role}}
	}
	err := t.s.client.Create(name, options).Wait()
	if err != nil && options != nil && !alreadyExists(err) {
		// The server may refuse the use (it gives it to one folder only); the folder still goes in.
		t.log.Info("import: folder created without its special use", "folder", name, "error", err)
		err = t.s.client.Create(name, nil).Wait()
	}
	if err != nil && !alreadyExists(err) {
		return "", t.err(ctx, err)
	}
	t.names[name] = true
	if f.role != "" && options != nil {
		t.roles[f.role] = name
	}
	return name, nil
}

func alreadyExists(err error) bool {
	var refusal *imap.Error
	return errors.As(err, &refusal) && refusal.Code == imap.ResponseCodeAlreadyExists
}

// mapName is a source folder's name with the target's hierarchy separator.
// A separator of the target's inside a name part becomes "_", so it doesn't
// make a level the source didn't have.
func mapName(name string, from, to rune) string {
	if from == 0 || to == 0 {
		return name
	}
	parts := strings.Split(name, string(from))
	for i, part := range parts {
		parts[i] = strings.ReplaceAll(part, string(to), "_")
	}
	return strings.Join(parts, string(to))
}

// present counts the messages already in folder by what makes them the same
// (meta.key), and leaves the folder selected.
func (t *target) present(ctx context.Context, folder string) (map[string]int, error) {
	sel, err := t.s.client.Select(folder, &imap.SelectOptions{ReadOnly: true}).Wait()
	if err != nil {
		return nil, t.err(ctx, err)
	}
	out := map[string]int{}
	if sel.NumMessages == 0 {
		return out, nil
	}
	list, err := t.s.client.Fetch(imap.SeqSet{imap.SeqRange{Start: 1, Stop: 0}}, metaItems).Collect()
	if err != nil {
		return nil, t.err(ctx, err)
	}
	for _, b := range list {
		out[metaOf(b).key()]++
	}
	return out, nil
}

// appendFrom streams the message cmd fetches into folder, with m's flags and
// date. It reports false, with no error, for a message gone at the source.
func (t *target) appendFrom(ctx context.Context, cmd *imapclient.FetchCommand, folder string, m meta) (bool, error) {
	literal, err := literalOf(cmd)
	if errors.Is(err, errGone) {
		return false, nil
	}
	app := t.s.client.Append(folder, literal.Size(), &imap.AppendOptions{Flags: m.flags, Time: m.date})
	w := &errWriter{w: app}
	_, copyErr := io.Copy(w, literal)
	closeErr := app.Close()
	if copyErr != nil || closeErr != nil {
		// A message sent short can't be finished, and the server would wait
		// for the rest: the connection goes, and the APPEND fails with it.
		if err := closeConn(t.s.conn); err != nil {
			t.log.Debug("import: closing the bundled server's connection", "error", err)
		}
	}
	_, waitErr := app.Wait()
	switch {
	case copyErr != nil && w.err == nil:
		// The source broke mid-message; the bundled server's half message
		// fails the APPEND, so nothing half is kept.
		return false, sourceErr(ctx, copyErr)
	case copyErr != nil:
		return false, t.err(ctx, copyErr)
	case closeErr != nil:
		return false, t.err(ctx, closeErr)
	case waitErr != nil:
		return false, t.err(ctx, waitErr)
	}
	return true, nil
}
