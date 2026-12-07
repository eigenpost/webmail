package sieve

import "testing"

// The script's name and its markers are stored names kept from before the rename: scripts on
// people's mail servers carry them, so they must never change.
func TestStoredNames(t *testing.T) {
	for _, tc := range []struct{ name, got, want string }{
		{"script name", ScriptName, "imapio"},
		{"marker prefix", markerPrefix, "# imapio:"},
		{"require marker", requireMarker, "# imapio:require"},
		{"auto-reply header", blockHeaderPrefix(blockAutoReply), "# imapio:auto-reply "},
		{"auto-reply footer", blockFooter(blockAutoReply), "# imapio:auto-reply end"},
		{"rules header", blockHeaderPrefix(blockRules), "# imapio:rules "},
		{"rules footer", blockFooter(blockRules), "# imapio:rules end"},
	} {
		if tc.got != tc.want {
			t.Errorf("%s = %q, want %q", tc.name, tc.got, tc.want)
		}
	}
}
