package auth

import "testing"

// Stored names kept from before the rename: browsers hold the cookie, people hold assistant
// secrets with the prefix, and access tokens in use are signed with the label's subkey.
func TestStoredNames(t *testing.T) {
	for _, tc := range []struct{ name, got, want string }{
		{"session cookie", SessionCookieName, "imapio_session"},
		{"assistant secret prefix", AssistantSecretPrefix, "imapio_ac_"},
		{"access token key label", accessTokenHMACInfo, "imapio-access-token-v1"},
	} {
		if tc.got != tc.want {
			t.Errorf("%s = %q, want %q", tc.name, tc.got, tc.want)
		}
	}
}
