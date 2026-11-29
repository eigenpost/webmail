package compose

import (
	"strings"
	"testing"
)

func TestRecipientProblem(t *testing.T) {
	tests := []struct {
		name        string
		to, cc, bcc []string
		wantField   string
	}{
		{"none", nil, nil, nil, ""},
		{"bare and named", []string{"bob@example.org", "Alice <alice@example.com>"}, nil, nil, ""},
		{"bad cc", []string{"bob@example.org"}, []string{"not an address"}, nil, "cc[0]"},
		{"bad bcc after good", nil, nil, []string{"bob@example.org", `"Bob <bob"@example.org>>`}, "bcc[1]"},
		{"first list wins", []string{"x"}, []string{"y"}, nil, "to[0]"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			field, reason := RecipientProblem(tt.to, tt.cc, tt.bcc)
			if field != tt.wantField {
				t.Fatalf("field = %q, want %q (reason %q)", field, tt.wantField, reason)
			}
			if (reason == "") != (tt.wantField == "") {
				t.Fatalf("reason = %q with field %q", reason, field)
			}
		})
	}
}

func TestContentIDProblem(t *testing.T) {
	tests := []struct {
		id    string
		valid bool
	}{
		{"logo@example.com", true},
		{strings.Repeat("a", MaxContentIDLength), true},
		{"", false},
		{strings.Repeat("a", MaxContentIDLength+1), false},
		{"a b", false},
		{"<logo@example.com>", false},
		{"logo\x7f", false},
		{"logó", false},
	}
	for _, tt := range tests {
		if got := ContentIDProblem(tt.id); (got == "") != tt.valid {
			t.Errorf("ContentIDProblem(%q) = %q, want valid %v", tt.id, got, tt.valid)
		}
	}
}
