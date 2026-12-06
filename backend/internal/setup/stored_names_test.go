package setup

import "testing"

// The cookie's name is a stored name kept from before the rename: a browser midway through
// setup holds it.
func TestStoredNames(t *testing.T) {
	if CookieName != "imapio_setup" {
		t.Errorf("CookieName = %q, want imapio_setup", CookieName)
	}
}
