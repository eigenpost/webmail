package auth

import (
	"context"
	"encoding/json"
	"fmt"
	"html/template"
	"log/slog"
	"net/mail"
	"net/url"
	"strings"

	"github.com/eigenpost/webmail/backend/internal/i18n"
	"github.com/eigenpost/webmail/backend/internal/smtp"
)

// SystemMessage is one of Eigenpost's own emails, before it's rendered.
type SystemMessage struct {
	Subject string
	Lead    string
	// Code is a one-time code to show large, if any.
	Code string
	// Button and URL are the one action, if any.
	Button string
	URL    string
	Foot   string
	// Account is the address the message is about, which decides its brand. It is often
	// not where the message goes: that can be a recovery address anywhere.
	Account string
	// Lang is the language the message is written in, which its own labels
	// and direction follow. Empty reads as English.
	Lang string
}

// Text is the plain-text form, for mail apps that don't show HTML.
func (m SystemMessage) Text() string {
	var b strings.Builder
	b.WriteString(m.Subject + "\n\n" + m.Lead + "\n\n")
	if m.Code != "" {
		b.WriteString(i18n.T(m.Lang, "mail.code", nil) + " " + m.Code + "\n\n")
	}
	if m.URL != "" {
		b.WriteString(i18n.T(m.Lang, "mail.openLink", nil) + " " + m.URL + "\n\n")
	}
	b.WriteString(m.Foot + "\n")
	return b.String()
}

// The layout uses tables and inline styles because mail apps strip most else.
// The link and the code read left to right even in a right-to-left message,
// so they're marked that way rather than left to the reader's guess.
var systemMailLayout = template.Must(template.New("mail").Parse(`<!doctype html>
<html lang="{{.Lang}}" dir="{{.Dir}}"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><meta name="color-scheme" content="light dark"><meta name="supported-color-schemes" content="light dark">
<style>
:root{color-scheme:light dark;supported-color-schemes:light dark}
@media (prefers-color-scheme:dark){
.m-page{background:{{.DarkPage}}!important}
.m-card{background:{{.DarkCard}}!important;border-color:{{.DarkBorder}}!important}
.m-text{color:{{.DarkText}}!important}
.m-lead{color:{{.DarkLead}}!important}
.m-muted{color:{{.DarkMuted}}!important}
.m-code{background:{{.DarkCode}}!important;color:{{.DarkText}}!important}
.m-button{background:{{.DarkButton}}!important;color:{{.DarkButtonText}}!important}
}
</style></head>
<body class="m-page" style="margin:0;padding:0;background:{{.LightPage}}">
<table role="presentation" class="m-page" dir="{{.Dir}}" width="100%" cellpadding="0" cellspacing="0" style="background:{{.LightPage}}"><tr><td align="center" style="padding:32px 16px">
<table role="presentation" dir="{{.Dir}}" width="100%" cellpadding="0" cellspacing="0" style="max-width:480px;text-align:start;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;color:#18181b">
<tr><td class="m-text" style="text-align:start;padding:0 4px 16px;font-size:14px;font-weight:600;color:#18181b">{{.Brand}}</td></tr>
<tr><td class="m-card" style="text-align:start;background:{{.LightCard}};border:1px solid {{.LightBorder}};border-radius:{{.CardRadius}};padding:32px">
<h1 class="m-text" style="margin:0 0 8px;font-size:20px;line-height:28px;font-weight:600;color:#18181b">{{.Subject}}</h1>
<p class="m-lead" style="margin:0;font-size:15px;line-height:24px;color:#3f3f46">{{.Lead}}</p>
{{if .Code}}<p class="m-code" dir="ltr" style="margin:24px 0 0;padding:16px;background:#f4f4f5;color:#18181b;border-radius:{{.Radius}};text-align:center;font-family:ui-monospace,SFMono-Regular,Menlo,Consolas,monospace;font-size:32px;line-height:40px;font-weight:600;letter-spacing:8px">{{.Code}}</p>{{end}}
{{if .URL}}<p style="margin:24px 0 0"><a class="m-button" href="{{.URL}}" style="display:inline-block;background:{{.ButtonColour}};color:{{.ButtonText}};text-decoration:none;font-size:15px;font-weight:600;line-height:20px;padding:12px 20px;border-radius:{{.Radius}}">{{.Button}}</a></p>
<p class="m-muted" style="margin:16px 0 0;font-size:12px;line-height:18px;color:#71717a;word-break:break-all">{{.OpenLink}} <span dir="ltr">{{.URL}}</span></p>{{end}}
</td></tr>
<tr><td class="m-muted" style="text-align:start;padding:16px 4px 0;font-size:13px;line-height:20px;color:#71717a">{{.Foot}}</td></tr>
</table></td></tr></table></body></html>
`))

// MailLook is how a brand changes system mail. An empty field keeps the default.
type MailLook struct {
	Name           string
	ButtonColour   string
	ButtonText     string
	Radius         string
	CardRadius     string
	LightPage      string
	LightCard      string
	LightBorder    string
	DarkPage       string
	DarkCard       string
	DarkBorder     string
	DarkText       string
	DarkLead       string
	DarkMuted      string
	DarkCode       string
	DarkButton     string
	DarkButtonText string
}

func (l MailLook) withDefaults() MailLook {
	for _, f := range []struct {
		field    *string
		fallback string
	}{
		{&l.ButtonColour, "#18181b"}, {&l.ButtonText, "#ffffff"},
		{&l.Radius, "8px"}, {&l.CardRadius, "12px"},
		{&l.LightPage, "#f4f4f5"}, {&l.LightCard, "#ffffff"}, {&l.LightBorder, "#e4e4e7"},
		{&l.DarkPage, "#09090b"}, {&l.DarkCard, "#18181b"}, {&l.DarkBorder, "#27272a"},
		{&l.DarkText, "#fafafa"}, {&l.DarkLead, "#d4d4d8"}, {&l.DarkMuted, "#a1a1aa"},
		{&l.DarkCode, "#27272a"}, {&l.DarkButton, "#fafafa"}, {&l.DarkButtonText, "#18181b"},
	} {
		if *f.field == "" {
			*f.field = f.fallback
		}
	}
	return l
}

// HTML renders the message in the default look under brand, the name it's sent from.
func (m SystemMessage) HTML(brand string) (string, error) {
	return m.render(MailLook{Name: brand})
}

func (m SystemMessage) render(look MailLook) (string, error) {
	var b strings.Builder
	look = look.withDefaults()
	// An unknown or empty language reads as English, so the page never
	// claims a language its words aren't in.
	lang := i18n.Choose(m.Lang, "")
	dir := "ltr"
	if i18n.IsRTL(lang) {
		dir = "rtl"
	}
	data := struct {
		SystemMessage
		MailLook
		Brand    string
		Lang     string
		Dir      string
		OpenLink string
	}{m, look, look.Name, lang, dir, i18n.T(lang, "mail.openLink", nil)}
	if err := systemMailLayout.Execute(&b, data); err != nil {
		return "", fmt.Errorf("auth: system mail: render: %w", err)
	}
	return b.String(), nil
}

// SystemMailer sends Eigenpost's own mail: links and notices, never a person's mail.
type SystemMailer interface {
	SendSystemMail(ctx context.Context, to string, msg SystemMessage) error
}

// SwitchableMailer is a SystemMailer that may be set up or taken away while
// the server runs, as the admin app changes the sender.
type SwitchableMailer interface {
	SystemMailer
	// MailOn reports whether there is a sender now.
	MailOn() bool
}

// mailOn reports whether Eigenpost can send its own mail now.
func (s *service) mailOn() bool {
	if s.mailer == nil {
		return false
	}
	if m, ok := s.mailer.(SwitchableMailer); ok {
		return m.MailOn()
	}
	return true
}

// SMTPSystemMailer sends through the operator's system mailbox.
type SMTPSystemMailer struct {
	Client *smtp.Client
	Config smtp.SMTPConfig
	// From is the operator's sender, such as "Mail <no-reply@example.com>".
	From string
	// BrandLook returns how the brand of the person signing in with an
	// address (theirs, else their domain's) changes the mail, its name "" for none.
	BrandLook func(address string) MailLook
}

// SendSystemMail implements SystemMailer.
func (m *SMTPSystemMailer) SendSystemMail(ctx context.Context, to string, msg SystemMessage) error {
	from, err := mail.ParseAddress(m.From)
	if err != nil {
		return fmt.Errorf("auth: system mail: sender: %w", err)
	}
	look := m.lookOf(msg, from.Name)
	brand := look.Name
	html, err := msg.render(look)
	if err != nil {
		return err
	}
	_, err = m.Client.Send(ctx, m.Config, smtp.OutgoingMessage{
		From: from.Address, FromName: brand, To: []string{to}, Subject: msg.Subject, TextBody: msg.Text(), HTMLBody: html, AutoSubmitted: true,
	})
	if err != nil {
		return fmt.Errorf("auth: system mail: %w", err)
	}
	return nil
}

// lookOf is the look a message is sent in: the brand of the account it concerns, else the
// operator's own sender name in the default look.
func (m *SMTPSystemMailer) lookOf(msg SystemMessage, senderName string) MailLook {
	var look MailLook
	if m.BrandLook != nil {
		look = m.BrandLook(msg.Account)
	}
	if look.Name == "" {
		look = MailLook{Name: senderName}
	}
	if look.Name == "" {
		look.Name = "Mail"
	}
	return look
}

// WebmailFinder returns the webmail address a domain's links use.
type WebmailFinder func(domain string) string

// WithSystemMail lets the Service send mail, with links to each person's own
// domain's address. Without it there is no password reset.
func WithSystemMail(m SystemMailer, webmail WebmailFinder) ServiceOption {
	return func(s *service) {
		s.mailer = m
		s.webmailFor = webmail
	}
}

// BrandLanguageFinder returns the language the brand of the person signing
// in with an address sets (theirs, else their domain's), "" for none.
type BrandLanguageFinder func(address string) string

// WithBrandLanguage lets system mail fall back on the language of the brand
// its address belongs to, for people who haven't chosen one.
func WithBrandLanguage(f BrandLanguageFinder) ServiceOption {
	return func(s *service) { s.brandLanguage = f }
}

// brandLanguageOf is the brand language of address's person, "" for none.
func (s *service) brandLanguageOf(address string) string {
	if s.brandLanguage == nil || address == "" {
		return ""
	}
	return s.brandLanguage(address)
}

// preferredLanguage is the language userID chose in their preferences, ""
// for none. The mail matters more than its language, so a failed read is
// logged and the mail goes out in the fallback language.
func (s *service) preferredLanguage(ctx context.Context, userID string) string {
	if userID == "" {
		return ""
	}
	prefs, _, err := s.store.GetPreferences(ctx, userID)
	if err != nil {
		slog.Default().ErrorContext(ctx, "auth: system mail: language preference not read", "userID", userID, "error", err)
		return ""
	}
	raw, ok := prefs["language"]
	if !ok {
		return ""
	}
	var lang string
	if err := json.Unmarshal(raw, &lang); err != nil {
		// Unknown fields are kept as sent, so this may be anything; a value
		// that isn't a language name counts as no choice.
		slog.Default().WarnContext(ctx, "auth: system mail: language preference is not a string", "userID", userID)
		return ""
	}
	return lang
}

// personLanguage is the language of mail to the person userID about their own
// mailbox address: their choice, else the brand's, else English.
func (s *service) personLanguage(ctx context.Context, userID, address string) string {
	return i18n.Choose(s.preferredLanguage(ctx, userID), s.brandLanguageOf(address))
}

// invitationLanguage is the language of an invitation to address. The reader
// is the invited person, not the administrator, so the invited domain's brand
// comes first and the administrator's own choice only after it. adminID is ""
// for the operator's command.
func (s *service) invitationLanguage(ctx context.Context, adminID, address string) string {
	return i18n.Choose(s.brandLanguageOf(address), s.preferredLanguage(ctx, adminID))
}

// noticeLanguage is personLanguage for a security notice to userID, read from
// their own mailbox address. With no mailer nothing is sent, so nothing is read.
// A failed read is logged and the notice goes out in the fallback language,
// since the person must hear of the change either way.
func (s *service) noticeLanguage(ctx context.Context, userID string) string {
	if !s.mailOn() {
		return ""
	}
	user, err := s.store.GetUserByID(ctx, userID)
	if err != nil {
		slog.Default().ErrorContext(ctx, "auth: security notice: mailbox not read for its language", "userID", userID, "error", err)
		return s.personLanguage(ctx, userID, "")
	}
	return s.personLanguage(ctx, userID, user.SignInSubject())
}

// WithBackground bounds work that outlives its request, such as sending a
// reset link: it stops when ctx ends.
func WithBackground(ctx context.Context) ServiceOption {
	return func(s *service) { s.background = ctx }
}

// sendSecurityNotice tells the person a security setting changed, at their
// recovery address when they have one, because someone inside the mailbox could
// delete a notice sent there. The change has already happened, so a failure is
// logged and nothing more.
func (s *service) sendSecurityNotice(ctx context.Context, userID string, msg SystemMessage) {
	if !s.mailOn() {
		return
	}
	ctx = context.WithoutCancel(ctx)
	to, ok, err := s.store.GetRecoveryAddress(ctx, userID)
	if err != nil {
		slog.Default().ErrorContext(ctx, "auth: security notice not sent", "userID", userID, "error", err)
		return
	}
	if !ok {
		user, err := s.store.GetUserByID(ctx, userID)
		if err != nil {
			slog.Default().ErrorContext(ctx, "auth: security notice not sent", "userID", userID, "error", err)
			return
		}
		to = user.SignInSubject()
	}
	s.sendNoticeTo(ctx, userID, to, msg)
}

func (s *service) sendNoticeTo(ctx context.Context, userID, to string, msg SystemMessage) {
	ctx = context.WithoutCancel(ctx)
	// Sent without a brand rather than not at all: the person must hear of the change.
	if user, err := s.store.GetUserByID(ctx, userID); err != nil {
		slog.Default().ErrorContext(ctx, "auth: security notice has no brand", "userID", userID, "error", err)
	} else {
		msg.Account = user.SignInSubject()
	}
	if err := s.mailer.SendSystemMail(ctx, to, msg); err != nil {
		slog.Default().ErrorContext(ctx, "auth: security notice not sent", "userID", userID, "error", err)
	}
}

// link is the address of a screen with token after the #, which browsers don't
// send to servers, so the token stays out of every proxy's log. It is at the
// webmail address of address's domain, where its person signs in.
func (s *service) link(address, path, token string) string {
	return s.webmailFor(domainOf(address)) + path + "#token=" + url.QueryEscape(token)
}

// mailText reads one part of a system message in lang.
func mailText(lang, message, part string, values map[string]any) string {
	return i18n.T(lang, "mail."+message+"."+part, values)
}

func resetMessage(lang, link string) SystemMessage {
	return SystemMessage{
		Subject: mailText(lang, "reset", "subject", nil),
		Lead:    mailText(lang, "reset", "lead", nil),
		Button:  mailText(lang, "reset", "button", nil), URL: link,
		Foot: mailText(lang, "reset", "foot", nil),
		Lang: lang,
	}
}

func confirmRecoveryMessage(lang, mailbox, link string) SystemMessage {
	return SystemMessage{
		Subject: mailText(lang, "confirmRecovery", "subject", nil),
		Lead:    mailText(lang, "confirmRecovery", "lead", map[string]any{"mailbox": mailbox}),
		Button:  mailText(lang, "confirmRecovery", "button", nil), URL: link,
		Foot: mailText(lang, "confirmRecovery", "foot", nil),
		Lang: lang,
	}
}

func invitationMessage(lang, mailbox, link string) SystemMessage {
	return SystemMessage{
		Subject: mailText(lang, "invitation", "subject", nil),
		Lead:    mailText(lang, "invitation", "lead", map[string]any{"mailbox": mailbox}),
		Button:  mailText(lang, "invitation", "button", nil), URL: link,
		Foot: mailText(lang, "invitation", "foot", nil),
		Lang: lang,
	}
}

// invitationAcceptedMessage tells the administrator who sent an invitation that
// it was taken up; the mail's date says when.
func invitationAcceptedMessage(lang, mailbox string) SystemMessage {
	return SystemMessage{
		Subject: mailText(lang, "invitationAccepted", "subject", nil),
		Lead:    mailText(lang, "invitationAccepted", "lead", map[string]any{"mailbox": mailbox}),
		Foot:    mailText(lang, "invitationAccepted", "foot", nil),
		Lang:    lang,
	}
}

func verificationCodeMessage(lang, code string) SystemMessage {
	return SystemMessage{
		Subject: mailText(lang, "verificationCode", "subject", nil),
		Lead:    mailText(lang, "verificationCode", "lead", nil),
		Code:    code,
		Foot:    mailText(lang, "verificationCode", "foot", nil),
		Lang:    lang,
	}
}

// testMessage is the message an administrator sends themself to try a sender.
func testMessage(lang string) SystemMessage {
	return SystemMessage{
		Subject: mailText(lang, "test", "subject", nil),
		Lead:    mailText(lang, "test", "lead", nil),
		Foot:    mailText(lang, "test", "foot", nil),
		Lang:    lang,
	}
}

// TestSystemMail implements Service.TestSystemMail.
func (s *service) TestSystemMail(ctx context.Context, adminID string, mailer SystemMailer) error {
	admin, err := s.requireAdministrator(ctx, adminID)
	if err != nil {
		return err
	}
	to := admin.SignInSubject()
	if _, err := mail.ParseAddress(to); err != nil {
		return fmt.Errorf("auth: system mail test: the administrator has no mail address: %w", err)
	}
	msg := testMessage(s.personLanguage(ctx, adminID, to))
	msg.Account = to
	return mailer.SendSystemMail(ctx, to, msg)
}

// securityNotice is a short "this just happened" mail about kind, in lang.
func securityNotice(lang, kind string, values map[string]any) SystemMessage {
	return SystemMessage{
		Subject: mailText(lang, "securityNotice."+kind, "subject", values),
		Lead:    mailText(lang, "securityNotice."+kind, "lead", values),
		Foot:    i18n.T(lang, "mail.securityNotice.foot", nil),
		Lang:    lang,
	}
}

func resetNoticeMessage(lang string) SystemMessage {
	return SystemMessage{
		Subject: mailText(lang, "resetNotice", "subject", nil),
		Lead:    mailText(lang, "resetNotice", "lead", nil),
		Foot:    mailText(lang, "resetNotice", "foot", nil),
		Lang:    lang,
	}
}
