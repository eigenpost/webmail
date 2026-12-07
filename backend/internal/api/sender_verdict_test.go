package api

import "testing"

// The vectors in docs/api/messages.md#test-vectors-sender-verification, for an
// account on mail.example.org.
func TestSenderVerified(t *testing.T) {
	t.Parallel()
	const from = "Bob <bob@example.net>"
	tests := []struct {
		verdict string
		want    bool
	}{
		{"mail.example.org; dmarc=pass header.from=example.net", true},
		{"mail.example.org; dkim=pass header.d=example.net; spf=fail", true},
		{"mail.example.org; dkim=pass header.d=other.example", false},
		{"evil.example; dmarc=pass header.from=example.net", false},
		{"", false},
		{"mail.example.org; dmarc=fail header.from=example.net", false},
		{"mail.example.org; dmarc=pass header.from=other.example", false},
	}
	for _, tt := range tests {
		if got := SenderVerified(tt.verdict, "mail.example.org", from); got != tt.want {
			t.Errorf("SenderVerified(%q) = %v, want %v", tt.verdict, got, tt.want)
		}
	}
}
