package version

import "testing"

func TestStringPrefersTheBuildSetting(t *testing.T) {
	saved := version
	t.Cleanup(func() { version = saved })

	version = "v0.9.0"
	if got := String(); got != "0.9.0" {
		t.Errorf("String() = %q, want 0.9.0", got)
	}
	if got := UserAgent(); got != "Eigenpost webmail/0.9.0" {
		t.Errorf("UserAgent() = %q", got)
	}

	version = ""
	if got := String(); got == "" {
		t.Error("String() is empty without a build setting")
	}
}
