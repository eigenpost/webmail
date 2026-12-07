package config

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// The sign-in providers Eigenpost knows, in the order they are offered.
const (
	ProviderGoogle    = "google"
	ProviderMicrosoft = "microsoft"
)

var providerNames = []string{ProviderGoogle, ProviderMicrosoft}

// Provider is the operator's registration of Eigenpost with one sign-in
// provider.
type Provider struct {
	// Name is ProviderGoogle or ProviderMicrosoft.
	Name     string
	ClientID string
	// ClientSecret is read from ClientSecretFile when the file is loaded
	// (Load). Never logged or shown. Empty in a configuration from Parse,
	// which reads no files.
	ClientSecret     string
	ClientSecretFile string
	// Tenant is the Microsoft directory people sign in from: common,
	// organizations, consumers or one tenant's id or domain. Empty for Google.
	Tenant string
}

// DefaultMicrosoftTenant lets any work, school or personal Microsoft
// account sign in.
const DefaultMicrosoftTenant = "common"

// Providers returns the names of the configured sign-in providers, Google
// first.
func (c *Config) Providers() []string {
	out := []string{}
	for _, name := range providerNames {
		if c.providers[name] != nil {
			out = append(out, name)
		}
	}
	return out
}

// ProviderConfigured reports whether the operator configured the named
// provider.
func (c *Config) ProviderConfigured(name string) bool {
	return c != nil && c.providers[name] != nil
}

// Provider returns the named provider's registration, or false.
func (c *Config) Provider(name string) (Provider, bool) {
	if c == nil || c.providers[name] == nil {
		return Provider{}, false
	}
	return *c.providers[name], true
}

type rawProviders struct {
	Google    *rawGoogle    `yaml:"google"`
	Microsoft *rawMicrosoft `yaml:"microsoft"`
}

type rawGoogle struct {
	ClientID         yString `yaml:"clientId"`
	ClientSecretFile yString `yaml:"clientSecretFile"`
}

type rawMicrosoft struct {
	ClientID         yString `yaml:"clientId"`
	ClientSecretFile yString `yaml:"clientSecretFile"`
	Tenant           yString `yaml:"tenant"`
}

// tenantPattern is a tenant id (a GUID) or name (a domain such as
// example.onmicrosoft.com): it goes into the sign-in URL's path, so nothing
// else is let through.
var tenantPattern = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9.-]{0,251}[A-Za-z0-9])?$`)

func buildProviders(r *rawProviders) (map[string]*Provider, error) {
	out := map[string]*Provider{}
	if r == nil {
		return out, nil
	}
	if r.Google != nil {
		p, err := buildProvider(ProviderGoogle, r.Google.ClientID, r.Google.ClientSecretFile)
		if err != nil {
			return nil, err
		}
		if p != nil {
			out[ProviderGoogle] = p
		}
	}
	if r.Microsoft != nil {
		p, err := buildProvider(ProviderMicrosoft, r.Microsoft.ClientID, r.Microsoft.ClientSecretFile)
		if err != nil {
			return nil, err
		}
		tenant := strings.TrimSpace(r.Microsoft.Tenant.val)
		switch {
		case !r.Microsoft.Tenant.set || tenant == "":
			tenant = DefaultMicrosoftTenant
		case !tenantPattern.MatchString(tenant):
			return nil, fieldErr("providers.microsoft.tenant", r.Microsoft.Tenant.line, "%q must be common, organizations, consumers, or a tenant id or domain", tenant)
		}
		if p != nil {
			p.Tenant = strings.ToLower(tenant)
			out[ProviderMicrosoft] = p
		} else if r.Microsoft.Tenant.set {
			return nil, fieldErr("providers.microsoft.clientId", 0, "required with tenant")
		}
	}
	return out, nil
}

// buildProvider reads one provider's client id and secret file: both or
// neither, since a provider with half its registration can only fail later,
// at someone's sign-in. Neither is nil, the provider off.
func buildProvider(name string, id, secretFile yString) (*Provider, error) {
	key := "providers." + name
	clientID := strings.TrimSpace(id.val)
	file := strings.TrimSpace(secretFile.val)
	switch {
	case clientID == "" && file == "":
		return nil, nil
	case clientID == "":
		return nil, fieldErr(key+".clientId", id.line, "required with clientSecretFile")
	case file == "":
		return nil, fieldErr(key+".clientSecretFile", secretFile.line, "required with clientId")
	}
	return &Provider{Name: name, ClientID: clientID, ClientSecretFile: file}, nil
}

// loadProviderSecrets reads each provider's client secret, relative to dir,
// so a missing or empty file stops the start rather than a sign-in. Errors
// name the setting and the file, never what is in it.
func (c *Config) loadProviderSecrets(dir string) error {
	for _, name := range providerNames {
		p := c.providers[name]
		if p == nil {
			continue
		}
		path := p.ClientSecretFile
		if !filepath.IsAbs(path) {
			path = filepath.Join(dir, path)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return fieldErr("providers."+name+".clientSecretFile", 0, "can't be read: %v", err)
		}
		secret := string(bytes.TrimSpace(data))
		if secret == "" {
			return fieldErr("providers."+name+".clientSecretFile", 0, "%s is empty", path)
		}
		p.ClientSecret = secret
	}
	return nil
}

// TenantValid reports whether tenant can name a Microsoft directory: common, organizations,
// consumers, or one tenant's id or domain.
func TenantValid(tenant string) bool { return tenantPattern.MatchString(tenant) }
