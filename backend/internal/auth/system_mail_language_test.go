package auth

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/i18n"
)

// recordingMailer keeps each message whole, so a test can read its language
// and render its HTML, which fakeMailer drops.
type recordingMailer struct {
	mu   sync.Mutex
	sent []recordedMail
}

type recordedMail struct {
	to  string
	msg SystemMessage
}

func (m *recordingMailer) SendSystemMail(_ context.Context, to string, msg SystemMessage) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sent = append(m.sent, recordedMail{to, msg})
	return nil
}

func (m *recordingMailer) all() []recordedMail {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]recordedMail(nil), m.sent...)
}

// last is the newest message sent.
func (m *recordingMailer) last(t *testing.T) recordedMail {
	t.Helper()
	sent := m.all()
	if len(sent) == 0 {
		t.Fatal("no mail sent")
	}
	return sent[len(sent)-1]
}

// token reads the token from the newest message's link.
func (m *recordingMailer) token(t *testing.T) string {
	t.Helper()
	_, after, ok := strings.Cut(m.last(t).msg.URL, "#token=")
	if !ok {
		t.Fatalf("no link in %+v", m.last(t).msg)
	}
	return after
}

// withSubject finds the messages whose subject is key's phrase in lang.
func (m *recordingMailer) withSubject(lang, key string) []recordedMail {
	want := i18n.T(lang, key, nil)
	var out []recordedMail
	for _, s := range m.all() {
		if s.msg.Subject == want {
			out = append(out, s)
		}
	}
	return out
}

// brandLanguages answers the brand language of addresses at the listed
// domains, "" for others.
func brandLanguages(byDomain map[string]string) BrandLanguageFinder {
	return func(address string) string {
		_, domain, _ := strings.Cut(address, "@")
		return byDomain[domain]
	}
}

func setLanguage(t *testing.T, store *fakeStore, userID, lang string) {
	t.Helper()
	raw, err := json.Marshal(lang)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.PatchPreferences(context.Background(), userID, map[string]json.RawMessage{"language": raw}); err != nil {
		t.Fatal(err)
	}
}

// wantWrittenIn checks a message is key's message in lang throughout, and,
// for any language but English, that it isn't the English one.
func wantWrittenIn(t *testing.T, msg SystemMessage, lang, key string) {
	t.Helper()
	wantParts(t, msg, lang, "mail."+key+".subject", "mail."+key+".foot")
}

// wantParts is wantWrittenIn for a message whose subject and foot are the
// given phrases, as security notices share one foot.
func wantParts(t *testing.T, msg SystemMessage, lang, subjectKey, footKey string) {
	t.Helper()
	if msg.Lang != lang {
		t.Errorf("Lang = %q, want %q", msg.Lang, lang)
	}
	for _, part := range []struct{ name, key, got string }{
		{"subject", subjectKey, msg.Subject},
		{"foot", footKey, msg.Foot},
	} {
		if want := i18n.T(lang, part.key, nil); part.got != want {
			t.Errorf("%s = %q, want %q", part.name, part.got, want)
		}
		if lang != "en" && part.got == i18n.T("en", part.key, nil) {
			t.Errorf("%s is the English %q", part.name, part.got)
		}
	}
}

func newLanguageResetFixture(t *testing.T, brands map[string]string) (*resetFixture, *recordingMailer) {
	t.Helper()
	f := newResetFixture(t)
	mailer := &recordingMailer{}
	WithSystemMail(mailer, func(string) string { return "https://mail.example.com" })(f.svc)
	WithBrandLanguage(brandLanguages(brands))(f.svc)
	return f, mailer
}

func TestSystemMailLanguage_Reset(t *testing.T) {
	for _, tc := range []struct {
		name       string
		preference string
		brands     map[string]string
		want       string
	}{
		{name: "the person's choice", preference: "de", want: "de"},
		{name: "the person's choice over the brand's", preference: "de", brands: map[string]string{"example.com": "ar"}, want: "de"},
		{name: "the brand's when the person has none", brands: map[string]string{"example.com": "ar"}, want: "ar"},
		{name: "the brand's when the person's isn't shipped", preference: "xx", brands: map[string]string{"example.com": "ar"}, want: "ar"},
		// The brand is the mailbox's, not the recovery address's domain.
		{name: "not the recovery address's brand", brands: map[string]string{"example.net": "ar"}, want: "en"},
		{name: "English with neither", want: "en"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, mailer := newLanguageResetFixture(t, tc.brands)
			if tc.preference != "" {
				setLanguage(t, f.store, f.userID, tc.preference)
			}
			f.requestLink()
			sent := mailer.last(t)
			if sent.to != recoveryAddress {
				t.Fatalf("to %q", sent.to)
			}
			wantWrittenIn(t, sent.msg, tc.want, "reset")

			// The notice that follows the reset is in the same language.
			if err := f.reset(mailer.token(t), "new-password-1", ""); err != nil {
				t.Fatalf("reset: %v", err)
			}
			wantWrittenIn(t, mailer.last(t).msg, tc.want, "resetNotice")
		})
	}
}

func TestSystemMailLanguage_RightToLeft(t *testing.T) {
	f, mailer := newLanguageResetFixture(t, map[string]string{"example.com": "ar"})
	f.requestLink()
	html, err := mailer.last(t).msg.HTML("Mail")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`lang="ar"`, `dir="rtl"`, i18n.T("ar", "mail.reset.button", nil), i18n.T("ar", "mail.openLink", nil)} {
		if !strings.Contains(html, want) {
			t.Errorf("html lacks %q", want)
		}
	}
	if strings.Contains(html, i18n.T("en", "mail.openLink", nil)) {
		t.Errorf("html has English:\n%s", html)
	}
	// Only the link reads left to right.
	if n := strings.Count(html, `dir="ltr"`); n != 1 {
		t.Errorf("%d parts marked left to right, want only the link:\n%s", n, html)
	}
	if !strings.Contains(html, `<span dir="ltr">https://mail.example.com/reset-password#token=`) {
		t.Errorf("the link isn't marked left to right:\n%s", html)
	}
}

func TestSystemMailLanguage_HTMLLanguage(t *testing.T) {
	for _, tc := range []struct{ lang, wantLang, wantDir string }{
		{"de", "de", "ltr"},
		{"ar", "ar", "rtl"},
		{"pt-BR", "pt-BR", "ltr"},
		// A language that isn't shipped would claim words the mail isn't in.
		{"xx", "en", "ltr"},
		{"", "en", "ltr"},
	} {
		html, err := resetMessage(tc.lang, "https://mail.example.com/reset-password#token=a").HTML("Mail")
		if err != nil {
			t.Fatal(err)
		}
		if want := `<html lang="` + tc.wantLang + `" dir="` + tc.wantDir + `">`; !strings.Contains(html, want) {
			t.Errorf("%q: html lacks %s", tc.lang, want)
		}
	}
}

func TestSystemMailLanguage_PlainText(t *testing.T) {
	const link = "https://mail.example.com/reset-password#token=a"
	for _, lang := range []string{"de", "ar"} {
		code := verificationCodeMessage(lang, "588954").Text()
		if want := i18n.T(lang, "mail.code", nil) + " 588954"; !strings.Contains(code, want) {
			t.Errorf("%s code text lacks %q:\n%s", lang, want, code)
		}
		reset := resetMessage(lang, link).Text()
		if want := i18n.T(lang, "mail.openLink", nil) + " " + link; !strings.Contains(reset, want) {
			t.Errorf("%s reset text lacks %q:\n%s", lang, want, reset)
		}
		for _, english := range []string{"Your code is", "Or open this link:"} {
			if strings.Contains(code+reset, english) {
				t.Errorf("%s text has the English %q", lang, english)
			}
		}
	}
}

func TestSystemMailLanguage_Invitation(t *testing.T) {
	for _, tc := range []struct {
		name     string
		operator bool
		admin    string // the administrator's preference
		brand    string // the invited domain's brand language
		want     string
	}{
		{name: "the invited domain's brand over the administrator's choice", admin: "de", brand: "ar", want: "ar"},
		{name: "the administrator's choice when the domain has none", admin: "de", want: "de"},
		{name: "English with neither", want: "en"},
		{name: "the brand for the operator's command", operator: true, brand: "ar", want: "ar"},
		{name: "English for the operator's command with no brand", operator: true, want: "en"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newInviteFixture(t)
			mailer := &recordingMailer{}
			WithSystemMail(mailer, func(string) string { return "https://mail.example.com" })(f.svc)
			WithBrandLanguage(brandLanguages(map[string]string{"example.com": tc.brand}))(f.svc)
			if tc.admin != "" {
				setLanguage(t, f.store, f.adminID, tc.admin)
			}
			by := Inviter{AdminUserID: f.adminID}
			if tc.operator {
				by = Inviter{Operator: true}
			}
			if _, err := f.svc.CreateInvitation(context.Background(), by, "carol@example.com", "carol@example.net"); err != nil {
				t.Fatalf("CreateInvitation: %v", err)
			}
			sent := mailer.last(t)
			wantWrittenIn(t, sent.msg, tc.want, "invitation")
			if want := i18n.T(tc.want, "mail.invitation.lead", map[string]any{"mailbox": "carol@example.com"}); sent.msg.Lead != want {
				t.Errorf("lead = %q, want %q", sent.msg.Lead, want)
			}
		})
	}
}

// The acceptance goes to the administrator, so it's in their language and the
// invited domain's brand doesn't count.
func TestSystemMailLanguage_Acceptance(t *testing.T) {
	for _, tc := range []struct{ admin, want string }{
		{"de", "de"},
		{"", "en"},
		{"xx", "en"},
	} {
		t.Run(tc.admin, func(t *testing.T) {
			f := newInviteFixture(t)
			mailer := &recordingMailer{}
			WithSystemMail(mailer, func(string) string { return "https://mail.example.com" })(f.svc)
			WithBrandLanguage(brandLanguages(map[string]string{"example.com": "ar"}))(f.svc)
			if tc.admin != "" {
				setLanguage(t, f.store, f.adminID, tc.admin)
			}
			if _, err := f.svc.CreateInvitation(context.Background(), Inviter{AdminUserID: f.adminID}, "carol@example.com", "carol@example.net"); err != nil {
				t.Fatalf("CreateInvitation: %v", err)
			}
			if _, err := f.accept(mailer.token(t), "Carol-pass-1"); err != nil {
				t.Fatalf("accept: %v", err)
			}
			sent := mailer.withSubject(tc.want, "mail.invitationAccepted.subject")
			if len(sent) != 1 || sent[0].to != "alice@example.com" {
				t.Fatalf("acceptance in %s: %+v; all sent %+v", tc.want, sent, mailer.all())
			}
			wantWrittenIn(t, sent[0].msg, tc.want, "invitationAccepted")
		})
	}
}

func TestSystemMailLanguage_SecurityNotice(t *testing.T) {
	for _, tc := range []struct {
		name       string
		preference string
		brand      string
		want       string
	}{
		{name: "the person's choice", preference: "de", brand: "ar", want: "de"},
		{name: "the brand's", brand: "ar", want: "ar"},
		{name: "English", want: "en"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, mailer := newLanguageResetFixture(t, map[string]string{"example.com": tc.brand})
			if tc.preference != "" {
				setLanguage(t, f.store, f.userID, tc.preference)
			}
			if err := f.change("hunter2", "new-password-1"); err != nil {
				t.Fatalf("change: %v", err)
			}
			sent := mailer.last(t)
			if sent.to != recoveryAddress {
				t.Errorf("to %q", sent.to)
			}
			wantParts(t, sent.msg, tc.want, "mail.securityNotice.passwordChanged.subject", "mail.securityNotice.foot")

			// The notices that don't already have the mailbox at hand look
			// it up for the brand, and land on the same language.
			if got := f.svc.noticeLanguage(context.Background(), f.userID); got != tc.want {
				t.Errorf("noticeLanguage = %q, want %q", got, tc.want)
			}
		})
	}
}

// prefsFailStore fails every preferences read, as a database that's down for
// that table would.
type prefsFailStore struct {
	*fakeStore
}

func (s prefsFailStore) GetPreferences(context.Context, string) (Preferences, *time.Time, error) {
	return nil, nil, errors.New("preferences unavailable")
}

// A reset matters more than its language: when the preference can't be read,
// the mail still goes, in the language it would have had with no choice made.
func TestSystemMailLanguage_PreferencesUnreadable(t *testing.T) {
	for _, tc := range []struct {
		name  string
		brand string
		want  string
	}{
		{name: "English", want: "en"},
		{name: "the brand's", brand: "ar", want: "ar"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, mailer := newLanguageResetFixture(t, map[string]string{"example.com": tc.brand})
			setLanguage(t, f.store, f.userID, "de")
			f.svc.store = prefsFailStore{f.store}
			f.requestLink()
			if sent := mailer.all(); len(sent) != 1 {
				t.Fatalf("sent %+v", sent)
			}
			wantWrittenIn(t, mailer.last(t).msg, tc.want, "reset")
		})
	}
}

func TestTestSystemMail(t *testing.T) {
	for _, tc := range []struct {
		name       string
		preference string
		brands     map[string]string
		want       string
	}{
		{name: "the administrator's choice", preference: "de", brands: map[string]string{"example.com": "ar"}, want: "de"},
		{name: "the brand's when they have none", brands: map[string]string{"example.com": "ar"}, want: "ar"},
		{name: "English with neither", want: "en"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, _ := newLanguageResetFixture(t, tc.brands)
			if tc.preference != "" {
				setLanguage(t, f.store, f.userID, tc.preference)
			}
			// The mailer tried is the one passed, not the one in force.
			tried := &recordingMailer{}
			if err := f.svc.TestSystemMail(context.Background(), f.userID, tried); !errors.Is(err, ErrNotAdministrator) {
				t.Fatalf("as a non-administrator: %v", err)
			}
			f.updateUser(t, func(u *User) { u.IsAdministrator = true })
			if err := f.svc.TestSystemMail(context.Background(), f.userID, tried); err != nil {
				t.Fatal(err)
			}
			sent := tried.last(t)
			// Their own sign-in address, not their recovery address.
			if sent.to != "alice@example.com" || sent.msg.Account != "alice@example.com" {
				t.Fatalf("to %q about %q", sent.to, sent.msg.Account)
			}
			wantWrittenIn(t, sent.msg, tc.want, "test")
		})
	}
}
