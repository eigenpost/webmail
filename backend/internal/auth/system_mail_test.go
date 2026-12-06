package auth

import (
	"strings"
	"testing"
)

func TestSystemMessage_Renders(t *testing.T) {
	code := verificationCodeMessage("en", "588954")
	html, err := code.HTML("Mail & Co")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"588954", "Your verification code", "Mail &amp; Co", `content="light dark"`, "prefers-color-scheme:dark"} {
		if !strings.Contains(html, want) {
			t.Errorf("html lacks %q", want)
		}
	}
	if strings.Contains(html, "<a href") {
		t.Error("a code has no button")
	}

	link := "https://mail.example.com/invite#token=abc-_1"
	invite := invitationMessage("en", "<b>info</b>@example.org", link)
	html, err = invite.HTML("Mail")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(html, `href="`+link+`"`) || strings.Contains(html, "<b>info") {
		t.Errorf("html: %s", html)
	}
	if text := invite.Text(); !strings.Contains(text, link) || !strings.Contains(text, "Expires in 7 days") {
		t.Errorf("text: %s", text)
	}
}

func TestSystemMailBrand(t *testing.T) {
	// The look is chosen by the whole address, so a person's own brand can
	// win over their domain's.
	m := &SMTPSystemMailer{BrandLook: func(address string) MailLook {
		switch {
		case address == "bob@example.org":
			return MailLook{Name: "Bob Co"}
		case strings.HasSuffix(address, "@example.org"):
			return MailLook{Name: "Example Co"}
		}
		return MailLook{}
	}}
	tests := []struct{ account, sender, want string }{
		{"alice@example.org", "Mail Service", "Example Co"},
		{"bob@example.org", "Mail Service", "Bob Co"},
		{"alice@example.net", "Mail Service", "Mail Service"},
		{"alice@example.net", "", "Mail"},
		{"", "Mail Service", "Mail Service"},
	}
	for _, tt := range tests {
		if got := m.lookOf(SystemMessage{Account: tt.account}, tt.sender).Name; got != tt.want {
			t.Errorf("lookOf(%q, %q) = %q, want %q", tt.account, tt.sender, got, tt.want)
		}
	}
}

func TestSystemMailColours(t *testing.T) {
	invite := invitationMessage("en", "alice@example.org", "https://mail.example.org/invite#token=a")
	html, err := invite.render(MailLook{
		Name: "Example Co", ButtonColour: "#00796d", ButtonText: "#ffffff", Radius: "0.375rem",
		DarkPage: "#030303", DarkButton: "#00796d", DarkButtonText: "#ffffff",
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"background:#00796d;color:#ffffff", "border-radius:0.375rem",
		".m-page{background:#030303!important}", ".m-button{background:#00796d!important;color:#ffffff!important}",
		".m-card{background:#18181b!important",
	} {
		if !strings.Contains(html, want) {
			t.Errorf("html lacks %q", want)
		}
	}
	if strings.Contains(html, "ZgotmplZ") {
		t.Error("a colour was refused by the template")
	}
	plain, err := invite.HTML("Mail")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(plain, "background:#18181b;color:#ffffff") {
		t.Error("the default look changed")
	}
}
