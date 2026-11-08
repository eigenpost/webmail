package auth

import (
	"context"
	"errors"
	"testing"

	"github.com/imapio/imapio/backend/internal/imap"
)

func TestLogin_OnlyAtTheDomainsOwnAddress(t *testing.T) {
	connects := 0
	svc, _ := newTestService(t, func(context.Context, imap.SessionConfig) error {
		connects++
		return nil
	})
	WithSignInAddresses(func(domain string) string {
		if domain == "example.com" {
			return "https://mail.example.com"
		}
		return ""
	})(svc)
	ctx := context.Background()

	var wrong *ErrWrongAddress
	_, err := svc.Login(ctx, LoginRequest{Email: "Alice@Example.com", Password: "hunter2", Host: "mail.example.net"})
	if !errors.As(err, &wrong) || wrong.SignInAt != "https://mail.example.com" {
		t.Fatalf("elsewhere: %v", err)
	}
	if connects != 0 {
		t.Fatal("the password was checked before the address")
	}
	if _, err := svc.Login(ctx, LoginRequest{Email: "alice@example.com", Password: "hunter2", Host: "MAIL.example.com"}); err != nil {
		t.Fatalf("at its own address: %v", err)
	}
	if _, err := svc.Login(ctx, LoginRequest{Email: "bob@example.org", Password: "hunter2", Host: "mail.example.net"}); err != nil {
		t.Fatalf("a domain that signs in anywhere: %v", err)
	}
}
