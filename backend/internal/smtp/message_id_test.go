package smtp

import (
	"strings"
	"testing"
)

func TestGenerateMessageID_UsesTheSendersDomain(t *testing.T) {
	for _, tc := range []struct{ from, want string }{
		{"no-reply@example.org", "@example.org"},
		{" Alice@Mail.Example.COM ", "@mail.example.com"},
		{"", "@localhost"},
		{"not-an-address", "@localhost"},
		{"a@bad domain>", "@localhost"},
	} {
		if id := GenerateMessageID(tc.from); !strings.HasSuffix(id, tc.want) {
			t.Errorf("GenerateMessageID(%q) = %q, want a suffix of %q", tc.from, id, tc.want)
		}
	}
	if GenerateMessageID("a@example.org") == GenerateMessageID("a@example.org") {
		t.Error("two ids were the same")
	}
}
