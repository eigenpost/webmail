package auth

import (
	"strings"
	"testing"
)

func TestSystemMessage_Renders(t *testing.T) {
	code := verificationCodeMessage("588954")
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
	invite := invitationMessage("<b>info</b>@example.org", link)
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
	m := &SMTPSystemMailer{BrandName: func(domain string) string {
		if domain == "example.org" {
			return "Example Co"
		}
		return ""
	}}
	tests := []struct{ account, sender, want string }{
		{"alice@example.org", "Mail Service", "Example Co"},
		{"alice@example.net", "Mail Service", "Mail Service"},
		{"alice@example.net", "", "Mail"},
		{"", "Mail Service", "Mail Service"},
	}
	for _, tt := range tests {
		if got := m.brandOf(SystemMessage{Account: tt.account}, tt.sender); got != tt.want {
			t.Errorf("brandOf(%q, %q) = %q, want %q", tt.account, tt.sender, got, tt.want)
		}
	}
}
