package main

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"net/mail"
	"strings"
	"sync"

	"github.com/eigenpost/webmail/backend/internal/api"
	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/mailadmin"
	"github.com/eigenpost/webmail/backend/internal/smtp"
)

// domainSendKey names the send key Eigenpost makes on each domain's noreply.
// It is not the name of the System emails sender's, which may be the same
// mailbox, so neither replaces the other's.
const domainSendKey = "Eigenpost account mail"

// domainSenderServer is what domainSender asks of the bundled mail server.
type domainSenderServer interface {
	NoReplyAccount(ctx context.Context, domain string) (string, bool, error)
	CreateSendKey(ctx context.Context, name, keyName string) (string, mailadmin.SendKey, error)
	RemoveSendKeysNamed(ctx context.Context, name, keyName string) error
}

// domainSender keeps the send key of each domain's own noreply on the
// bundled server, in memory only: one is made again after a restart.
type domainSender struct {
	server domainSenderServer
	smtp   config.Endpoint

	mu sync.Mutex
	// trusted reports whether a domain's DNS lets other servers trust mail
	// from it; nil until the database, which keeps the checks, is open.
	trusted  func(ctx context.Context, domain string) (bool, error)
	keys     map[string]string // by domain
	problems map[string]string // by domain
}

func newDomainSender(server domainSenderServer, endpoint config.Endpoint) *domainSender {
	return &domainSender{server: server, smtp: endpoint, keys: map[string]string{}, problems: map[string]string{}}
}

// useChecks holds back the noreply of every domain whose last DNS check,
// kept in checks, didn't pass: mail from it would be queued here and then
// refused elsewhere, where nobody sees it.
func (d *domainSender) useChecks(checks *mailadmin.PostgresChecks) {
	if d == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.trusted = func(ctx context.Context, domain string) (bool, error) {
		found, checked, err := checks.DomainCheck(ctx, domain)
		return checked && api.SendsTrusted(found), err
	}
}

// canSend reports whether mail from domain is trusted elsewhere.
func (d *domainSender) canSend(ctx context.Context, domain string) (bool, error) {
	d.mu.Lock()
	trusted := d.trusted
	d.mu.Unlock()
	if trusted == nil {
		return true, nil
	}
	return trusted(ctx, domain)
}

// problem is why domain's noreply couldn't send last, "" when it did.
func (d *domainSender) problem(domain string) string {
	if d == nil {
		return ""
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.problems[domain]
}

func (d *domainSender) note(domain, problem string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if problem == "" {
		delete(d.problems, domain)
		return
	}
	d.problems[domain] = problem
}

// key is the send key of domain's noreply, made when there is none yet or
// when refused is the one that no longer signs in. False when the domain has
// no noreply to send from.
func (d *domainSender) key(ctx context.Context, domain, refused string) (string, bool, error) {
	account, ok, err := d.server.NoReplyAccount(ctx, domain)
	if err != nil || !ok {
		return "", false, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if key, ok := d.keys[domain]; ok && key != refused {
		return key, true, nil
	}
	if err := d.server.RemoveSendKeysNamed(ctx, account, domainSendKey); err != nil {
		return "", false, err
	}
	key, _, err := d.server.CreateSendKey(ctx, account, domainSendKey)
	if err != nil {
		return "", false, err
	}
	d.keys[domain] = key
	return key, true, nil
}

// Reasons a domain's noreply couldn't send, as the admin app's API names them.
const (
	senderNoKey   = "no_key"
	senderRefused = "refused"
	senderDNS     = "dns"
)

// sendFromDomain sends msg from the noreply of the domain of the mailbox it
// is about. False when it didn't go out that way and nothing was sent: the
// domain has no noreply, or the server refused its mail, and the System
// emails sender sends it instead. fallback is that sender, whose name is
// shown for a domain without a brand.
func (m *systemMailer) sendFromDomain(ctx context.Context, fallback config.SystemMail, to string, msg auth.SystemMessage) (bool, error) {
	_, domain, ok := strings.Cut(strings.ToLower(msg.Account), "@")
	if m.domains == nil || !ok {
		return false, nil
	}
	name := ""
	if a, err := mail.ParseAddress(fallback.From); err == nil {
		name = a.Name
	}
	sender := config.SystemMail{
		From:     (&mail.Address{Name: name, Address: mailadmin.NoReply + "@" + domain}).String(),
		Server:   m.domains.smtp,
		Username: mailadmin.NoReply + "@" + domain,
	}
	fellBack := func(problem string, err error) (bool, error) {
		m.domains.note(domain, problem)
		slog.Default().ErrorContext(ctx, "system mail: the domain's own noreply couldn't send; sending from the System emails sender", "domain", domain, "error", err)
		return false, nil
	}
	key := ""
	for range 2 {
		var found bool
		var err error
		if key, found, err = m.domains.key(ctx, domain, key); err != nil {
			return fellBack(senderNoKey, err)
		}
		if !found {
			m.domains.note(domain, "")
			return false, nil
		}
		if ok, err := m.domains.canSend(ctx, domain); err != nil || !ok {
			return fellBack(senderDNS, cmp.Or(err, errors.New("the domain's last DNS check didn't pass")))
		}
		err = m.send(ctx, sender, key, false, to, msg)
		var reauth *smtp.ErrReauthRequired
		var rejected *smtp.SendRejected
		switch {
		case errors.As(err, &reauth):
			// The key may have been removed, or replaced by the invite
			// command; a new one is tried once.
			continue
		case errors.As(err, &rejected):
			return fellBack(senderRefused, err)
		}
		// Sent, or failed in a way that may have delivered it: never twice.
		if err == nil {
			m.domains.note(domain, "")
		}
		return true, err
	}
	return fellBack(senderRefused, errors.New("the mail server refused a new send key"))
}
