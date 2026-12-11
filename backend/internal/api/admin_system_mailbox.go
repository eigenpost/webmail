package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/mail"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/mailadmin"
	"github.com/eigenpost/webmail/backend/internal/settings"
)

// SystemMailServer is what sending Eigenpost's own mail from a system mailbox
// needs of the bundled server. *mailadmin.Mox is one.
type SystemMailServer interface {
	SystemMailboxes(ctx context.Context) (map[string]string, error)
	SystemMailboxOf(ctx context.Context, address string) (string, error)
	CreateSendKey(ctx context.Context, name, keyName string) (string, mailadmin.SendKey, error)
	RemoveSendKey(ctx context.Context, name string, id int64) error
	RemoveSendKeysNamed(ctx context.Context, name, keyName string) error
}

// BundledSystemMail is the bundled server Eigenpost's own mail can go out
// from: its administration and its submission endpoint.
type BundledSystemMail struct {
	Server SystemMailServer
	SMTP   config.Endpoint
}

const (
	// systemSendKey names the send key Eigenpost makes on the mailbox it sends
	// from. Only a key of this name is ever replaced or removed, so keys an
	// administrator made for other software are left alone.
	systemSendKey = "Eigenpost"
	// testSendKey names the key a test signs in with; it is removed after.
	testSendKey = "Eigenpost test"
	// senderNameMax is the longest display name, in characters.
	senderNameMax = 64
	// keyCleanupTimeout bounds removing keys once the request is answered.
	keyCleanupTimeout = 15 * time.Second
)

// systemMailboxRoute lists the system mailboxes to send from.
const systemMailboxRoute = "GET /api/v1/admin/settings/systemMail/mailboxes"

// systemSender is a system mailbox mail goes out from: the address it signs
// in as, and the account the address delivers to, which holds its keys.
type systemSender struct {
	address, account string
}

// systemMailboxBody is what PUT and the test read to tell a sender on a
// system mailbox from one on another server: a mailbox named.
type systemMailboxBody struct {
	Mailbox     *string `json:"mailbox"`
	Name        *string `json:"name"`
	Invitations struct {
		Mailbox *string `json:"mailbox"`
	} `json:"invitations"`
	Which string `json:"which"`
}

// onSystemMailbox reads body for a system mailbox to send from; false when
// it names none, or doesn't read, which the store then answers as before.
func onSystemMailbox(body []byte) (systemMailboxBody, bool) {
	var v systemMailboxBody
	if err := json.Unmarshal(body, &v); err != nil {
		return systemMailboxBody{}, false
	}
	return v, v.Mailbox != nil && strings.TrimSpace(*v.Mailbox) != ""
}

// onBundled reports whether e is the bundled server's submission endpoint.
func (b *BundledSystemMail) onBundled(e settings.Endpoint) bool {
	return strings.EqualFold(strings.TrimSuffix(e.Host, "."), strings.TrimSuffix(b.SMTP.Host, ".")) && e.Port == b.SMTP.Port
}

// mailboxOf is the system mailbox username signs in to; zero when it isn't
// one, or the server has none.
func (b *BundledSystemMail) mailboxOf(ctx context.Context, username string) (systemSender, error) {
	address, err := config.NormalizeAddress(username)
	if err != nil {
		return systemSender{}, nil
	}
	account, err := b.Server.SystemMailboxOf(ctx, address)
	switch {
	case errors.Is(err, mailadmin.ErrNotFound), errors.Is(err, mailadmin.ErrNotSupported):
		return systemSender{}, nil
	case err != nil:
		return systemSender{}, err
	}
	return systemSender{address: address, account: account}, nil
}

// sendingMailboxes are the system mailboxes v sends from: its own and the
// invitation sender's, each zero when it isn't one. Only senders that go
// through the bundled server's submission endpoint can be, whoever set them.
func (d SettingsAdmin) sendingMailboxes(ctx context.Context, v settings.SystemMail) (system, invitations systemSender, err error) {
	b := d.SystemMailboxes
	if b == nil || !b.onBundled(v.SMTP) {
		return systemSender{}, systemSender{}, nil
	}
	if v.Username != "" {
		if system, err = b.mailboxOf(ctx, v.Username); err != nil {
			return systemSender{}, systemSender{}, err
		}
	}
	if v.Invitations.Address != "" && v.Invitations.Username != "" {
		if invitations, err = b.mailboxOf(ctx, v.Invitations.Username); err != nil {
			return systemSender{}, systemSender{}, err
		}
	}
	return system, invitations, nil
}

// showSystemMail fills in the system mailboxes the system mail setting in
// entry sends from. A server that doesn't answer shows none: the setting
// still reads, as sent through another server.
func (d SettingsAdmin) showSystemMail(ctx context.Context, entry settings.Entry) settings.Entry {
	v, ok := entry.Value.(settings.SystemMail)
	if !ok {
		return entry
	}
	system, invitations, err := d.sendingMailboxes(ctx, v)
	if err != nil {
		slog.Default().WarnContext(ctx, "admin: the bundled mail server didn't say which mailbox system mail is sent from", "error", err)
	}
	v.Mailbox, v.Invitations.Mailbox = system.address, invitations.address
	entry.Value = v
	return entry
}

// fromAddress is the From address of a sender: the mailbox, under name
// when there is one, written plainly when that reads back as it is.
func fromAddress(name, mailbox string) string {
	if name == "" {
		return mailbox
	}
	plain := name + " <" + mailbox + ">"
	if a, err := mail.ParseAddress(plain); err == nil && a.Name == name && a.Address == mailbox {
		return plain
	}
	return (&mail.Address{Name: name, Address: mailbox}).String()
}

// validSenderName is a display name the From header can carry as typed:
// 1 to 64 characters, no angle brackets, quotes or control characters.
func validSenderName(name string) bool {
	if !utf8.ValidString(name) {
		return false
	}
	n := utf8.RuneCountInString(name)
	return n >= 1 && n <= senderNameMax && !strings.ContainsAny(name, `<>"`) && !strings.ContainsFunc(name, unicode.IsControl)
}

func writeSystemMailUnsupported(w http.ResponseWriter, message string) {
	writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_supported", "message": message})
}

// writeSystemMailboxError answers a failure to use a system mailbox, field
// naming the one sent.
func writeSystemMailboxError(w http.ResponseWriter, r *http.Request, field string, err error) {
	switch {
	case errors.Is(err, mailadmin.ErrNotFound):
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{
			"error": "not_system_mailbox", "field": field, "message": "That isn't a system mailbox on this server.",
		})
	case errors.Is(err, mailadmin.ErrNotSupported):
		writeSystemMailUnsupported(w, "Needs the Eigenpost build of mox.")
	default:
		writeMailAdminError(w, r, err)
	}
}

// pickedSenders are the system mailboxes a body names, checked: the sender
// and, when invitations come from another mailbox, the invitation sender.
type pickedSenders struct {
	name                string
	system, invitations systemSender
}

// pickSenders checks what a body names for a sender on a system mailbox,
// what it leaves out of name and invitations.mailbox taken from current. It
// answers the request itself and returns false when it doesn't pass.
func (d SettingsAdmin) pickSenders(w http.ResponseWriter, r *http.Request, sent systemMailboxBody, current *pickedSenders) (pickedSenders, bool) {
	b := d.SystemMailboxes
	if b == nil {
		writeSystemMailUnsupported(w, "There's no bundled mail server.")
		return pickedSenders{}, false
	}
	var out pickedSenders
	switch {
	case sent.Name != nil:
		out.name = strings.TrimSpace(*sent.Name)
	case current != nil:
		out.name = current.name
	}
	if out.name != "" && !validSenderName(out.name) {
		writeInvalid(w, "name", "Enter a name of 1 to 64 characters, without <, > or \".")
		return pickedSenders{}, false
	}
	ctx := r.Context()
	check := func(field, address string) (systemSender, bool) {
		normal, err := config.NormalizeAddress(address)
		if err != nil {
			writeSystemMailboxError(w, r, field, mailadmin.ErrNotFound)
			return systemSender{}, false
		}
		account, err := b.Server.SystemMailboxOf(ctx, normal)
		if err != nil {
			writeSystemMailboxError(w, r, field, err)
			return systemSender{}, false
		}
		return systemSender{address: normal, account: account}, true
	}
	var ok bool
	if out.system, ok = check("mailbox", *sent.Mailbox); !ok {
		return pickedSenders{}, false
	}
	invitations := ""
	switch {
	case sent.Invitations.Mailbox != nil:
		invitations = strings.TrimSpace(*sent.Invitations.Mailbox)
	case current != nil:
		invitations = current.invitations.address
	}
	if invitations != "" && !strings.EqualFold(invitations, out.system.address) {
		if out.invitations, ok = check("invitations.mailbox", invitations); !ok {
			return pickedSenders{}, false
		}
	}
	return out, true
}

// systemMailValue is the system mail setting as the store takes it, for
// senders on system mailboxes signing in with keys: the invitation sender
// is off when invitations come from the sender's own mailbox.
func (b *BundledSystemMail) systemMailValue(p pickedSenders, key, invitationsKey string) ([]byte, error) {
	type invitations struct {
		Address  string `json:"address"`
		Username string `json:"username"`
		Password string `json:"password,omitempty"`
	}
	v := struct {
		Address     string            `json:"address"`
		SMTP        settings.Endpoint `json:"smtp"`
		Username    string            `json:"username"`
		Password    string            `json:"password"`
		Invitations invitations       `json:"invitations"`
	}{
		Address: fromAddress(p.name, p.system.address),
		SMTP:    settings.Endpoint{Host: b.SMTP.Host, Port: b.SMTP.Port, TLS: string(b.SMTP.TLS)},
		// The mailbox signs in as itself, its key for a password.
		Username: p.system.address, Password: key,
	}
	if p.invitations.address != "" {
		v.Invitations = invitations{Address: fromAddress(p.name, p.invitations.address), Username: p.invitations.address, Password: invitationsKey}
	}
	return json.Marshal(v)
}

// madeKey is a send key made on an account, to take back if what it was
// made for fails.
type madeKey struct {
	account string
	id      int64
}

// makeKey replaces the account's key named keyName with a new one and
// returns it. Its value is never logged.
func (b *BundledSystemMail) makeKey(ctx context.Context, account, keyName string) (string, madeKey, error) {
	if err := b.Server.RemoveSendKeysNamed(ctx, account, keyName); err != nil {
		return "", madeKey{}, err
	}
	key, info, err := b.Server.CreateSendKey(ctx, account, keyName)
	if err != nil {
		return "", madeKey{}, err
	}
	return key, madeKey{account: account, id: info.ID}, nil
}

// takeBack removes keys just made, after what they were for failed. It runs
// past the request, which may have ended.
func (b *BundledSystemMail) takeBack(ctx context.Context, keys []madeKey) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), keyCleanupTimeout)
	defer cancel()
	for _, k := range keys {
		if err := b.Server.RemoveSendKey(ctx, k.account, k.id); err != nil && !errors.Is(err, mailadmin.ErrNotFound) {
			slog.Default().ErrorContext(ctx, "admin: a send key made for system mail couldn't be removed", "mailbox", k.account, "keyID", k.id, "error", err)
		}
	}
}

// leave removes Eigenpost's key from the accounts in before that system mail
// no longer goes out from, so a mailbox left can't be sent from with it.
func (d SettingsAdmin) leave(ctx context.Context, before, after []systemSender) {
	b := d.SystemMailboxes
	if b == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), keyCleanupTimeout)
	defer cancel()
	var done []string
	for _, s := range before {
		if s.account == "" || slices.Contains(done, s.account) || slices.ContainsFunc(after, func(a systemSender) bool { return a.account == s.account }) {
			continue
		}
		done = append(done, s.account)
		if err := b.Server.RemoveSendKeysNamed(ctx, s.account, systemSendKey); err != nil &&
			!errors.Is(err, mailadmin.ErrNotFound) && !errors.Is(err, mailadmin.ErrNotSupported) {
			slog.Default().ErrorContext(ctx, "admin: the send key of a mailbox system mail no longer comes from couldn't be removed", "mailbox", s.address, "error", err)
		}
	}
}

// putSystemMail keeps the system mail setting: from a system mailbox of the
// bundled server when the body names one, which Eigenpost gives a key of its
// own; otherwise as sent. Either way a mailbox system mail no longer comes
// from loses Eigenpost's key once the setting is kept.
func (d SettingsAdmin) putSystemMail(w http.ResponseWriter, r *http.Request, adminID string, body []byte) {
	ctx := r.Context()
	key := config.KeySystemMail
	current, err := d.Settings.Get(key)
	if err != nil {
		writeSettingError(w, r, err)
		return
	}
	before, beforeInvitations, beforeErr := d.sendingMailboxes(ctx, current.Value.(settings.SystemMail))
	sent, picked := onSystemMailbox(body)
	if !picked {
		entry, err := d.Settings.Put(ctx, key, body, adminID)
		if err != nil {
			writeSettingError(w, r, err)
			return
		}
		d.kept(r, adminID, key, "")
		if beforeErr != nil {
			slog.Default().ErrorContext(ctx, "admin: system mail changed, but the bundled server didn't say which mailbox it was sent from; its Eigenpost key stays", "error", beforeErr)
		} else {
			now, nowInvitations, err := d.sendingMailboxes(ctx, entry.Value.(settings.SystemMail))
			if err != nil {
				slog.Default().ErrorContext(ctx, "admin: system mail changed, but the bundled server didn't say which mailbox it is sent from; the old one's Eigenpost key stays", "error", err)
			} else {
				d.leave(ctx, []systemSender{before, beforeInvitations}, []systemSender{now, nowInvitations})
			}
		}
		writeJSON(w, http.StatusOK, d.showSystemMail(ctx, entry))
		return
	}

	p, ok := d.pickSenders(w, r, sent, nil)
	if !ok {
		return
	}
	if beforeErr != nil {
		// Without the mailbox left, its key couldn't be removed later.
		writeSystemMailboxError(w, r, "mailbox", beforeErr)
		return
	}
	b := d.SystemMailboxes
	// The setting must fit before any key is made, so a value the store
	// refuses leaves the mailboxes as they were.
	shape, err := b.systemMailValue(p, "unchecked", "unchecked")
	if err != nil {
		writeInternalError(w, r, err)
		return
	}
	if err := d.Settings.Check(key, shape); err != nil {
		writeSettingError(w, r, err)
		return
	}
	systemKey, made, err := b.makeKey(ctx, p.system.account, systemSendKey)
	if err != nil {
		writeSystemMailboxError(w, r, "mailbox", err)
		return
	}
	keys := []madeKey{made}
	invitationsKey := ""
	switch {
	case p.invitations.address == "":
	case p.invitations.account == p.system.account:
		// Two addresses of one mailbox share its one key: a second of the
		// same name would replace the first.
		invitationsKey = systemKey
	default:
		var made madeKey
		if invitationsKey, made, err = b.makeKey(ctx, p.invitations.account, systemSendKey); err != nil {
			b.takeBack(ctx, keys)
			writeSystemMailboxError(w, r, "invitations.mailbox", err)
			return
		}
		keys = append(keys, made)
	}
	value, err := b.systemMailValue(p, systemKey, invitationsKey)
	if err != nil {
		b.takeBack(ctx, keys)
		writeInternalError(w, r, err)
		return
	}
	entry, err := d.Settings.Put(ctx, key, value, adminID)
	if err != nil {
		b.takeBack(ctx, keys)
		writeSettingError(w, r, err)
		return
	}
	d.kept(r, adminID, key, p.system.address, "invitations", p.invitations.address)
	d.leave(ctx, []systemSender{before, beforeInvitations}, []systemSender{p.system, p.invitations})
	entry = d.showSystemMail(ctx, entry)
	writeJSON(w, http.StatusOK, entry)
}

// kept records a setting kept, and tells setup.
func (d SettingsAdmin) kept(r *http.Request, adminID, key, target string, attrs ...any) {
	audit(r, d.Activity, adminID, "settings."+key, target, attrs...)
	if d.Changed != nil && d.Changed(r.Context(), key) {
		audit(r, d.Activity, adminID, "setup.finish", "")
	}
}

// listSystemMailboxes lists every address of the bundled server's system
// mailboxes, to send Eigenpost's own mail from.
func (d SettingsAdmin) listSystemMailboxes(w http.ResponseWriter, r *http.Request, _ string) {
	if d.SystemMailboxes == nil {
		writeSystemMailUnsupported(w, "There's no bundled mail server.")
		return
	}
	found, err := d.SystemMailboxes.Server.SystemMailboxes(r.Context())
	if err != nil {
		writeSystemMailboxError(w, r, "", err)
		return
	}
	out := make([]string, 0, len(found))
	for address := range found {
		out = append(out, address)
	}
	slices.Sort(out)
	writeJSON(w, http.StatusOK, map[string]any{"mailboxes": out})
}

// testFromSystemMailbox sends the test from a system mailbox of the bundled
// server, signed in with a key made for it and removed after, whatever the
// outcome: nothing is kept.
func (d SettingsAdmin) testFromSystemMailbox(w http.ResponseWriter, r *http.Request, adminID string, sent systemMailboxBody) {
	switch sent.Which {
	case "", settings.TrialSystem, settings.TrialInvitations:
	default:
		writeInvalid(w, "which", `must be "system" or "invitations"`)
		return
	}
	var current *pickedSenders
	if sent.Name == nil || (sent.Which == settings.TrialInvitations && sent.Invitations.Mailbox == nil) {
		// What the body leaves out comes from the setting in force.
		entry, err := d.Settings.Get(config.KeySystemMail)
		if err != nil {
			writeSettingError(w, r, err)
			return
		}
		v := entry.Value.(settings.SystemMail)
		current = &pickedSenders{name: settings.DisplayName(v.Address)}
		if d.SystemMailboxes != nil {
			_, invitations, err := d.sendingMailboxes(r.Context(), v)
			if err != nil {
				writeSystemMailboxError(w, r, "invitations.mailbox", err)
				return
			}
			current.invitations = invitations
		}
	}
	p, ok := d.pickSenders(w, r, sent, current)
	if !ok {
		return
	}
	sender := p.system
	if sent.Which == settings.TrialInvitations && p.invitations.address != "" {
		sender = p.invitations
	}
	if d.MailTest == nil || d.SenderFor == nil {
		writeInternalError(w, r, errors.New("api: no system mail tester"))
		return
	}
	if _, wait, ok := d.mailTests.Acquire("systemMailTest:" + adminID); !ok {
		writeTooManyAttempts(w, &auth.ErrTooManyAttempts{RetryAfter: wait})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), systemMailTestTimeout)
	defer cancel()
	b := d.SystemMailboxes
	key, made, err := b.makeKey(ctx, sender.account, testSendKey)
	if err != nil {
		writeSystemMailboxError(w, r, "mailbox", err)
		return
	}
	defer b.takeBack(r.Context(), []madeKey{made})
	trial := settings.SystemMailTrial{
		Mailbox: config.SystemMail{From: fromAddress(p.name, sender.address), Server: b.SMTP, Username: sender.address},
		Secret:  key,
	}
	d.sendSystemMailTest(ctx, w, r, adminID, trial)
}

// systemMailSenders are the system mailboxes the system mail setting in
// force sends from; nil when the bundled server doesn't say, which is logged.
func (d SettingsAdmin) systemMailSenders(ctx context.Context) []systemSender {
	entry, err := d.Settings.Get(config.KeySystemMail)
	if err != nil {
		slog.Default().ErrorContext(ctx, "admin: reading the system mail setting failed", "error", err)
		return nil
	}
	system, invitations, err := d.sendingMailboxes(ctx, entry.Value.(settings.SystemMail))
	if err != nil {
		slog.Default().ErrorContext(ctx, "admin: the bundled mail server didn't say which mailbox system mail is sent from", "error", err)
		return nil
	}
	return []systemSender{system, invitations}
}
