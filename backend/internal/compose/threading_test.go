package compose

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func ptr(s string) *string { return &s }

func ids(from, to int) []string {
	var out []string
	for i := from; i <= to; i++ {
		out = append(out, fmt.Sprintf("<r%d@x>", i))
	}
	return out
}

// Every malformed In-Reply-To or reference is named by its field; valid
// and absent ones pass.
func TestThreadingProblem(t *testing.T) {
	tests := []struct {
		name      string
		inReplyTo *string
		refs      []string
		wantField string // "" means valid
	}{
		{"absent", nil, nil, ""},
		{"valid pair", ptr("<a@x>"), []string{"<r1@x>", "<a@x>"}, ""},
		{"header injection", ptr("<a@x>\r\nBcc: bob@example.net"), nil, "inReplyTo"},
		{"space inside", ptr("<a b@x>"), nil, "inReplyTo"},
		{"missing brackets", ptr("a@x"), nil, "inReplyTo"},
		{"two ids", ptr("<a@x><b@x>"), nil, "inReplyTo"},
		{"two ats", ptr("<a@b@x>"), nil, "inReplyTo"},
		{"empty local", ptr("<@x>"), nil, "inReplyTo"},
		{"empty", ptr(""), nil, "inReplyTo"},
		{"non-ASCII", ptr("<café@example.com>"), nil, "inReplyTo"},
		{"too long", ptr("<" + strings.Repeat("a", MaxMessageIDLen) + "@x>"), nil, "inReplyTo"},
		{"bad reference", nil, []string{"<r1@x>", "r2@x"}, "references[1]"},
		{"over the cap", nil, ids(1, MaxReferencesInput+1), "references"},
		{"at the cap", nil, ids(1, MaxReferencesInput), ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ThreadingProblem(tt.inReplyTo, tt.refs)
			if tt.wantField == "" {
				if got != "" {
					t.Fatalf("ThreadingProblem = %q, want valid", got)
				}
				return
			}
			if !strings.HasPrefix(got, tt.wantField+":") {
				t.Fatalf("ThreadingProblem = %q, want it to name %q", got, tt.wantField)
			}
		})
	}
}

// The trim keeps the thread root and the newest ten once more than eleven
// ids are given.
func TestTrimReferences(t *testing.T) {
	tests := []struct {
		name string
		in   []string
		want []string
	}{
		{"none", nil, nil},
		{"eleven kept", ids(1, 11), ids(1, 11)},
		{"twelve trimmed", ids(1, 12), append([]string{"<r1@x>"}, ids(3, 12)...)},
		{"sixteen trimmed", ids(1, 16), append([]string{"<r1@x>"}, ids(7, 16)...)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := TrimReferences(tt.in); !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("TrimReferences = %v, want %v", got, tt.want)
			}
		})
	}
}
