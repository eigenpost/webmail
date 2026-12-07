package imap

import "testing"

func TestXOAuth2Client(t *testing.T) {
	t.Parallel()
	c := NewXOAuth2Client("alice@example.com", "access-token")
	mech, ir, err := c.Start()
	if err != nil || mech != "XOAUTH2" {
		t.Fatalf("Start() = %q, %v", mech, err)
	}
	if want := "user=alice@example.com\x01auth=Bearer access-token\x01\x01"; string(ir) != want {
		t.Fatalf("initial response %q, want %q", ir, want)
	}
	resp, err := c.Next([]byte(`{"status":"401","schemes":"bearer","scope":"https://mail.google.com/"}`))
	if err != nil || resp == nil || len(resp) != 0 {
		t.Fatalf("Next(error challenge) = %q, %v; want an empty response", resp, err)
	}
	if _, err := c.Next([]byte("again")); err == nil {
		t.Fatal("a second challenge was answered")
	}
}
