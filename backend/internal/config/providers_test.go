package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// writeProviderConfig writes yaml as eigenpost.yaml in a new directory, with the named
// files beside it, and returns its path.
func writeProviderConfig(t *testing.T, yaml string, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(dir, "eigenpost.yaml")
	if err := os.WriteFile(path, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestProvidersLoad(t *testing.T) {
	path := writeProviderConfig(t, `
providers:
  google:
    clientId: "1234.apps.googleusercontent.com"
    clientSecretFile: google-secret
  microsoft:
    clientId: "00000000-0000-0000-0000-000000000000"
    clientSecretFile: microsoft-secret
    tenant: Organizations
`, map[string]string{"google-secret": "  google-client-secret\n", "microsoft-secret": "microsoft-client-secret"})
	c, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got := c.Providers(); !reflect.DeepEqual(got, []string{"google", "microsoft"}) {
		t.Errorf("Providers() = %v", got)
	}
	g, ok := c.Provider(ProviderGoogle)
	if !ok || g.ClientID != "1234.apps.googleusercontent.com" || g.ClientSecret != "google-client-secret" || g.Tenant != "" {
		t.Errorf("google = %+v, %v", g, ok)
	}
	m, ok := c.Provider(ProviderMicrosoft)
	if !ok || m.ClientSecret != "microsoft-client-secret" || m.Tenant != "organizations" {
		t.Errorf("microsoft = %+v, %v", m, ok)
	}
	if !c.ProviderConfigured("google") || !c.ProviderConfigured("microsoft") || c.ProviderConfigured("yahoo") {
		t.Error("ProviderConfigured disagrees with the file")
	}
}

func TestProvidersDefaults(t *testing.T) {
	c, err := Parse(nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := c.Providers(); len(got) != 0 || got == nil {
		t.Errorf("Providers() without any = %#v, want an empty list", got)
	}
	if c.ProviderConfigured("google") {
		t.Error("google configured in an empty file")
	}
	var nilConfig *Config
	if nilConfig.ProviderConfigured("google") {
		t.Error("a nil config has a provider")
	}

	path := writeProviderConfig(t, "providers:\n  microsoft: {clientId: \"x\", clientSecretFile: /dev/null/none}\n", nil)
	c, err = Parse([]byte("providers:\n  microsoft: {clientId: \"x\", clientSecretFile: s}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if m, _ := c.Provider("microsoft"); m.Tenant != DefaultMicrosoftTenant || m.ClientSecret != "" {
		t.Errorf("microsoft from Parse = %+v, want the common tenant and no secret read", m)
	}
	if _, err := Load(path); err == nil {
		t.Error("Load accepted an unreadable secret file")
	}
}

func TestProvidersRefused(t *testing.T) {
	for name, tc := range map[string]struct {
		yaml  string
		files map[string]string
		want  string
	}{
		"id without secret":   {yaml: "providers:\n  google: {clientId: \"x\"}\n", want: "providers.google.clientSecretFile"},
		"secret without id":   {yaml: "providers:\n  google: {clientSecretFile: s}\n", files: map[string]string{"s": "v"}, want: "providers.google.clientId"},
		"tenant without id":   {yaml: "providers:\n  microsoft: {tenant: common}\n", want: "providers.microsoft.clientId"},
		"missing secret file": {yaml: "providers:\n  google: {clientId: \"x\", clientSecretFile: missing}\n", want: "providers.google.clientSecretFile"},
		"empty secret file":   {yaml: "providers:\n  microsoft: {clientId: \"x\", clientSecretFile: s}\n", files: map[string]string{"s": " \n"}, want: "providers.microsoft.clientSecretFile"},
		"tenant with a path":  {yaml: "providers:\n  microsoft: {clientId: \"x\", clientSecretFile: s, tenant: \"common/../x\"}\n", files: map[string]string{"s": "v"}, want: "providers.microsoft.tenant"},
		"tenant on google":    {yaml: "providers:\n  google: {clientId: \"x\", clientSecretFile: s, tenant: common}\n", files: map[string]string{"s": "v"}, want: "tenant"},
		"unknown provider":    {yaml: "providers:\n  yahoo: {clientId: \"x\"}\n", want: "yahoo"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Load(writeProviderConfig(t, tc.yaml, tc.files))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Load: %v, want an error naming %s", err, tc.want)
			}
			if tc.files["s"] == "v" && strings.Contains(err.Error(), ": v") {
				t.Errorf("the error shows the secret: %v", err)
			}
		})
	}
}
