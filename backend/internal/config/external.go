package config

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// KeyExternalAccounts is the setting for mail services outside this install
// whose accounts may sign in or be added.
const KeyExternalAccounts = "externalAccounts"

// ExternalServices names the outside mail services, in the order the admin
// app and the API list them.
var ExternalServices = []string{"google", "microsoft", "yahoo", "icloud", "fastmail", "zoho", "aol", "gmx"}

// ExternalService is what one outside mail service's accounts may do here.
type ExternalService struct {
	// SignIn says its addresses may sign in to the webmail.
	SignIn bool
	// AddAccount says its addresses may be added as another account.
	AddAccount bool
}

// DefaultExternalService is a service no one set: it may do both.
func DefaultExternalService() ExternalService {
	return ExternalService{SignIn: true, AddAccount: true}
}

// ExternalAccounts are the services someone set, by name; the others have
// the defaults.
type ExternalAccounts map[string]ExternalService

func (e ExternalAccounts) clone() ExternalAccounts { return maps.Clone(e) }

// IsExternalService reports whether name is one of ExternalServices.
func IsExternalService(name string) bool { return slices.Contains(ExternalServices, name) }

// NewExternalService checks one service's rule as the file and the admin app
// take it. A field left nil is true. The error is a *SettingError whose field
// is "services.<name>".
func NewExternalService(name string, signIn, addAccount *bool) (ExternalService, error) {
	if !IsExternalService(name) {
		return ExternalService{}, &SettingError{Key: KeyExternalAccounts, Field: "services." + name, Reason: fmt.Sprintf("%q is not a known service", name)}
	}
	s := DefaultExternalService()
	if signIn != nil {
		s.SignIn = *signIn
	}
	if addAccount != nil {
		s.AddAccount = *addAccount
	}
	return s, nil
}

// OldExternalService reads a rule kept in the earlier shape, {enabled,
// signIn: {mode, domains}, addAccount}: it signs in when enabled and mode is
// not none (the web addresses mode some named are no longer told apart), and
// may be added when enabled and addAccount. A field left nil has its old
// default: enabled, mode all, addAccount. The domains are not read. The error
// names "services.<name>.signIn.mode" for a mode that was never valid.
func OldExternalService(name string, enabled *bool, mode *string, addAccount *bool) (ExternalService, error) {
	on := enabled == nil || *enabled
	signIn := on
	if mode != nil {
		switch m := strings.TrimSpace(*mode); m {
		case "all", "some":
		case "none":
			signIn = false
		default:
			return ExternalService{}, &SettingError{Key: KeyExternalAccounts, Field: "services." + name + ".signIn.mode", Reason: "must be all, some or none"}
		}
	}
	add := on && (addAccount == nil || *addAccount)
	return NewExternalService(name, &signIn, &add)
}

// ExternalService is the rule in force for the outside service name: the
// admin app's, else the file's, else the default.
func (c *Config) ExternalService(name string) ExternalService {
	if c != nil {
		if s, ok := c.overrides().ExternalAccounts[name]; ok {
			return s
		}
		if s, ok := c.externalAccounts[name]; ok {
			return s
		}
	}
	return DefaultExternalService()
}

// FileExternalAccounts is the services the operator file sets.
func (c *Config) FileExternalAccounts() ExternalAccounts { return c.externalAccounts.clone() }

type rawExternalAccounts struct {
	Services map[string]*rawExternalService `yaml:"services"`
}

// rawExternalService is one service's rule as the file has it: signIn is
// true or false, or, in the earlier shape, {mode, domains} beside enabled.
// The fields stay nodes so a wrong one is named by its path.
type rawExternalService struct {
	Enabled    yaml.Node `yaml:"enabled"`
	SignIn     yaml.Node `yaml:"signIn"`
	AddAccount yaml.Node `yaml:"addAccount"`
}

// buildExternalAccounts reads the file's externalAccounts, checked as the
// admin app's are.
func buildExternalAccounts(r *rawExternalAccounts) (ExternalAccounts, error) {
	if r == nil {
		return nil, nil
	}
	out := ExternalAccounts{}
	for _, name := range slices.Sorted(maps.Keys(r.Services)) {
		rs := r.Services[name]
		if rs == nil {
			rs = &rawExternalService{}
		}
		s, err := rs.build(name)
		if err != nil {
			return nil, err
		}
		out[name] = s
	}
	return out, nil
}

// build checks the rule, in either shape.
func (rs *rawExternalService) build(name string) (ExternalService, error) {
	field := "externalAccounts.services." + name
	if !IsExternalService(name) {
		return ExternalService{}, fieldErr(field, 0, "%q is not a known service", name)
	}
	addAccount, err := nodeBool(&rs.AddAccount, field+".addAccount")
	if err != nil {
		return ExternalService{}, err
	}
	if rs.Enabled.Kind == 0 && rs.SignIn.Kind != yaml.MappingNode {
		signIn, err := nodeBool(&rs.SignIn, field+".signIn")
		if err != nil {
			return ExternalService{}, err
		}
		return NewExternalService(name, signIn, addAccount)
	}
	// The earlier shape.
	enabled, err := nodeBool(&rs.Enabled, field+".enabled")
	if err != nil {
		return ExternalService{}, err
	}
	var mode *string
	line := rs.SignIn.Line
	switch rs.SignIn.Kind {
	case 0:
	case yaml.MappingNode:
		for i := 0; i+1 < len(rs.SignIn.Content); i += 2 {
			k, v := rs.SignIn.Content[i], rs.SignIn.Content[i+1]
			switch k.Value {
			case "mode":
				if v.Kind != yaml.ScalarNode || v.ShortTag() != "!!str" {
					return ExternalService{}, fieldErr(field+".signIn.mode", v.Line, "must be all, some or none")
				}
				mode, line = &v.Value, v.Line
			case "domains":
				// No longer read: the web addresses aren't told apart.
			default:
				return ExternalService{}, fieldErr(field+".signIn", k.Line, "field %s not found", k.Value)
			}
		}
	default:
		return ExternalService{}, fieldErr(field+".signIn", rs.SignIn.Line, "true or false, without enabled")
	}
	s, err := OldExternalService(name, enabled, mode, addAccount)
	if err != nil {
		se, ok := err.(*SettingError)
		if !ok {
			return ExternalService{}, err
		}
		return ExternalService{}, fieldErr("externalAccounts."+se.Field, line, "%s", se.Reason)
	}
	return s, nil
}

// nodeBool is n's true or false, nil when n is absent; anything else is an
// error naming field and n's line.
func nodeBool(n *yaml.Node, field string) (*bool, error) {
	if n.Kind == 0 {
		return nil, nil
	}
	var v bool
	if n.Kind != yaml.ScalarNode || n.ShortTag() != "!!bool" || n.Decode(&v) != nil {
		return nil, fieldErr(field, n.Line, "expected true or false")
	}
	return &v, nil
}
