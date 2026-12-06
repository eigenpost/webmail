package mailadmin

import "testing"

// The web handlers' names are stored names kept from before the rename: installed mox
// configurations hold them, and Eigenpost finds its own handlers by them.
func TestStoredNames(t *testing.T) {
	for _, tc := range []struct{ name, got, want string }{
		{"webmail handler", webmailHandler, "imapio"},
		{"admin handler prefix", adminHandlerPrefix, "imapio-admin-"},
	} {
		if tc.got != tc.want {
			t.Errorf("%s = %q, want %q", tc.name, tc.got, tc.want)
		}
	}
}
