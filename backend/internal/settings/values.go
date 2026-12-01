package settings

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/imapio/webmail/backend/internal/config"
)

// The values as the API shows and takes them.

// Lists is the sign-in or add-account lists.
type Lists struct {
	Allow []string `json:"allow"`
	Block []string `json:"block"`
}

// Assistants is the assistants switch and lists.
type Assistants struct {
	Enabled bool     `json:"enabled"`
	Allow   []string `json:"allow"`
	Block   []string `json:"block"`
}

// Endpoint is one server address.
type Endpoint struct {
	Host string `json:"host"`
	Port int    `json:"port"`
	TLS  string `json:"tls"`
}

// Server is a mail server: IMAP, SMTP and, when it has one, ManageSieve.
type Server struct {
	IMAP  Endpoint  `json:"imap"`
	SMTP  Endpoint  `json:"smtp"`
	Sieve *Endpoint `json:"sieve"`
}

// DomainServer is one domain's server.
type DomainServer struct {
	Domain string `json:"domain"`
	Server Server `json:"server"`
}

// MailServers is the default server and one per domain.
type MailServers struct {
	Default *Server        `json:"default"`
	Domains []DomainServer `json:"domains"`
}

// Webmail is the webmail's address; URL is "" when there is none.
type Webmail struct {
	URL string `json:"url"`
}

// SystemMail is the sender of Imapio's own mail. Its password is never
// shown, only whether one is set.
type SystemMail struct {
	Address     string   `json:"address"`
	SMTP        Endpoint `json:"smtp"`
	Username    string   `json:"username"`
	PasswordSet bool     `json:"passwordSet"`
}

// systemMailPut is what PUT takes: the value, and the password when it
// changes. passwordSet is ignored, so the value read can be sent back.
type systemMailPut struct {
	Address     string   `json:"address"`
	SMTP        Endpoint `json:"smtp"`
	Username    string   `json:"username"`
	Password    *string  `json:"password"`
	PasswordSet *bool    `json:"passwordSet"`
}

// check is the sender v names, as config holds it.
func (v systemMailPut) check() (config.SystemMail, error) {
	smtp, err := v.SMTP.check(config.KeySystemMail, "smtp")
	if err != nil {
		return config.SystemMail{}, err
	}
	return config.NewSystemMail(v.Address, smtp, v.Username)
}

// AdminHosts is the admin app's host names.
type AdminHosts struct {
	Hosts []string `json:"hosts"`
}

// decodeStrict reads body into dst, refusing fields dst doesn't have and
// anything after the value.
func decodeStrict(key string, body []byte, dst any) error {
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return &config.SettingError{Key: key, Reason: "not a valid value: " + err.Error()}
	}
	if dec.More() {
		return &config.SettingError{Key: key, Reason: "not a valid value: more than one value"}
	}
	return nil
}

// orEmpty is list, or an empty list for nil, so JSON shows [] not null.
func orEmpty(list []string) []string {
	if list == nil {
		return []string{}
	}
	return list
}

func listsOf(l config.AccessList) Lists {
	return Lists{Allow: orEmpty(l.Allow()), Block: orEmpty(l.Block())}
}

func endpointOf(e config.Endpoint) Endpoint {
	return Endpoint{Host: e.Host, Port: e.Port, TLS: string(e.TLS)}
}

func serverOf(s config.Server) Server {
	out := Server{IMAP: endpointOf(s.IMAP), SMTP: endpointOf(s.SMTP)}
	if s.Sieve != nil {
		sieve := endpointOf(*s.Sieve)
		out.Sieve = &sieve
	}
	return out
}

func mailServersOf(ms config.MailServers) MailServers {
	out := MailServers{Domains: []DomainServer{}}
	if ms.Default != nil {
		d := serverOf(*ms.Default)
		out.Default = &d
	}
	for _, d := range ms.Domains {
		out.Domains = append(out.Domains, DomainServer{Domain: d.Domain, Server: serverOf(d.Server)})
	}
	return out
}

// endpoint checks e; field prefixes the field named in an error.
func (e Endpoint) check(key, field string) (config.Endpoint, error) {
	out, err := config.NewEndpoint(e.Host, e.Port, e.TLS)
	if err != nil {
		se, ok := err.(*config.SettingError)
		if !ok {
			return config.Endpoint{}, err
		}
		return config.Endpoint{}, &config.SettingError{Key: key, Field: field + "." + se.Field, Reason: se.Reason}
	}
	return out, nil
}

// Check checks s as the server for setting key, field naming where it is.
func (s Server) Check(key, field string) (config.Server, error) {
	imap, err := s.IMAP.check(key, field+"imap")
	if err != nil {
		return config.Server{}, err
	}
	smtp, err := s.SMTP.check(key, field+"smtp")
	if err != nil {
		return config.Server{}, err
	}
	out := config.Server{IMAP: imap, SMTP: smtp, Username: config.UsernameEmail}
	if s.Sieve != nil {
		sieve, err := s.Sieve.check(key, field+"sieve")
		if err != nil {
			return config.Server{}, err
		}
		out.Sieve = &sieve
	}
	return out, nil
}

// parsed is one setting read from a row or a request: its value as shown,
// and what it puts in force.
type parsed struct {
	value any
	apply func(o *config.Overrides)
}

// parse reads key's value from its stored or sent JSON.
func parse(key string, body []byte) (parsed, error) {
	switch key {
	case config.KeySignIn, config.KeyAddAccount:
		var v Lists
		if err := decodeStrict(key, body, &v); err != nil {
			return parsed{}, err
		}
		l, err := config.NewAccessList(key, v.Allow, v.Block)
		if err != nil {
			return parsed{}, err
		}
		return parsed{value: listsOf(l), apply: func(o *config.Overrides) {
			if key == config.KeySignIn {
				o.SignIn = &l
			} else {
				o.AddAccount = &l
			}
		}}, nil
	case config.KeyAssistants:
		var v struct {
			Enabled *bool    `json:"enabled"`
			Allow   []string `json:"allow"`
			Block   []string `json:"block"`
		}
		if err := decodeStrict(key, body, &v); err != nil {
			return parsed{}, err
		}
		if v.Enabled == nil {
			return parsed{}, &config.SettingError{Key: key, Field: "enabled", Reason: "required"}
		}
		l, err := config.NewAccessList(key, v.Allow, v.Block)
		if err != nil {
			return parsed{}, err
		}
		access := config.AssistantAccess{Enabled: *v.Enabled, List: l}
		return parsed{value: Assistants{Enabled: access.Enabled, Allow: orEmpty(l.Allow()), Block: orEmpty(l.Block())},
			apply: func(o *config.Overrides) { o.Assistants = &access }}, nil
	case config.KeyMailServers:
		var v MailServers
		if err := decodeStrict(key, body, &v); err != nil {
			return parsed{}, err
		}
		var ms config.MailServers
		if v.Default != nil {
			s, err := v.Default.Check(key, "default.")
			if err != nil {
				return parsed{}, err
			}
			s.IsDefault = true
			ms.Default = &s
		}
		var seen []string
		for i, d := range v.Domains {
			field := fmt.Sprintf("domains[%d].", i)
			domain, err := config.NewMailDomain(d.Domain)
			if err != nil {
				return parsed{}, &config.SettingError{Key: key, Field: field + "domain", Reason: err.Error()}
			}
			if slices.Contains(seen, domain) {
				return parsed{}, &config.SettingError{Key: key, Field: field + "domain", Reason: "named twice"}
			}
			seen = append(seen, domain)
			s, err := d.Server.Check(key, field+"server.")
			if err != nil {
				return parsed{}, err
			}
			ms.Domains = append(ms.Domains, config.DomainServer{Domain: domain, Server: s})
		}
		return parsed{value: mailServersOf(ms), apply: func(o *config.Overrides) { o.MailServers = &ms }}, nil
	case config.KeyWebmail:
		var v struct {
			URL string `json:"url"`
		}
		if err := decodeStrict(key, body, &v); err != nil {
			return parsed{}, err
		}
		address, err := config.NewWebmailAddress(v.URL)
		if err != nil {
			return parsed{}, &config.SettingError{Key: key, Field: "url", Reason: err.Error()}
		}
		return parsed{value: Webmail{URL: address}, apply: func(o *config.Overrides) { o.Webmail = &address }}, nil
	case config.KeySystemMail:
		var v systemMailPut
		if err := decodeStrict(key, body, &v); err != nil {
			return parsed{}, err
		}
		mailbox, err := v.check()
		if err != nil {
			return parsed{}, err
		}
		return parsed{value: SystemMail{Address: mailbox.From, SMTP: endpointOf(mailbox.Server), Username: mailbox.Username},
			apply: func(o *config.Overrides) { o.SystemMail = &mailbox }}, nil
	case config.KeyAdminHosts:
		var v AdminHosts
		if err := decodeStrict(key, body, &v); err != nil {
			return parsed{}, err
		}
		hosts, err := config.NewAdminHosts(v.Hosts)
		if err != nil {
			return parsed{}, err
		}
		return parsed{value: AdminHosts{Hosts: hosts}, apply: func(o *config.Overrides) { o.AdminHosts = &hosts }}, nil
	}
	return parsed{}, ErrUnknownKey
}
