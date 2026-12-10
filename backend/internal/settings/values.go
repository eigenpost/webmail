package settings

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/mail"
	"slices"
	"strings"

	"github.com/eigenpost/webmail/backend/internal/config"
)

// The values as the API shows and takes them.

// Lists is the sign-in or add-account lists.
type Lists struct {
	Allow []string `json:"allow"`
	Block []string `json:"block"`
}

// Assistants is the assistants switch, for everyone who can sign in.
type Assistants struct {
	Enabled bool `json:"enabled"`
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

// SystemMail is the sender of Eigenpost's own mail. Its password is never
// shown, only whether one is set.
type SystemMail struct {
	Address string `json:"address"`
	// Name is the display name in Address, "" without one.
	Name string `json:"name"`
	// Mailbox is the system mailbox of the bundled server mail is sent
	// from, "" when it goes out through another server. Only the admin
	// routes, which can ask the bundled server, fill it in.
	Mailbox     string   `json:"mailbox"`
	SMTP        Endpoint `json:"smtp"`
	Username    string   `json:"username"`
	PasswordSet bool     `json:"passwordSet"`
	// Invitations is the sender of invitation mail on the same server, its
	// Address "" when invitations come from Address.
	Invitations InvitationMail `json:"invitations"`
}

// InvitationMail is the sender of invitation mail. Its password is never
// shown, only whether one is set.
type InvitationMail struct {
	Address string `json:"address"`
	// Mailbox is as SystemMail's, for the invitation sender.
	Mailbox     string `json:"mailbox"`
	Username    string `json:"username"`
	PasswordSet bool   `json:"passwordSet"`
}

// systemMailPut is what PUT takes: the value, and the passwords when they
// change. passwordSet, name and mailbox are ignored, so the value read can be
// sent back: a sender on a system mailbox of the bundled server is made into
// this shape before it reaches the store.
type systemMailPut struct {
	Address     string            `json:"address"`
	Name        *string           `json:"name"`
	Mailbox     *string           `json:"mailbox"`
	SMTP        Endpoint          `json:"smtp"`
	Username    string            `json:"username"`
	Password    *string           `json:"password"`
	PasswordSet *bool             `json:"passwordSet"`
	Invitations invitationMailPut `json:"invitations"`
}

// invitationMailPut is the invitation sender as PUT takes it.
type invitationMailPut struct {
	Address     string  `json:"address"`
	Mailbox     *string `json:"mailbox"`
	Username    string  `json:"username"`
	Password    *string `json:"password"`
	PasswordSet *bool   `json:"passwordSet"`
}

// DisplayName is the name in address, "" without one or for an address
// that doesn't parse.
func DisplayName(address string) string {
	a, err := mail.ParseAddress(address)
	if err != nil {
		return ""
	}
	return a.Name
}

// check is the sender v names, as config holds it.
func (v systemMailPut) check() (config.SystemMail, error) {
	invitations := strings.TrimSpace(v.Invitations.Address) != ""
	if invitations && strings.TrimSpace(v.Address) == "" {
		return config.SystemMail{}, &config.SettingError{Key: config.KeySystemMail, Field: "invitations.address", Reason: "needs the system mail address set"}
	}
	smtp, err := v.SMTP.check(config.KeySystemMail, "smtp")
	if err != nil {
		return config.SystemMail{}, err
	}
	mailbox, err := config.NewSystemMail(v.Address, smtp, v.Username)
	if err != nil {
		return config.SystemMail{}, err
	}
	if invitations {
		if mailbox.Invitations, err = config.NewInvitationMail(v.Invitations.Address, v.Invitations.Username); err != nil {
			return config.SystemMail{}, err
		}
	}
	return mailbox, nil
}

// systemMailOf is mailbox as the API shows it, without whether its passwords
// are set.
func systemMailOf(mailbox config.SystemMail) SystemMail {
	return SystemMail{Address: mailbox.From, SMTP: endpointOf(mailbox.Server), Username: mailbox.Username,
		Invitations: InvitationMail{Address: mailbox.Invitations.From, Username: mailbox.Invitations.Username}}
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

// parse reads key's value from its stored (stored true) or sent JSON.
func (s *Store) parse(key string, body []byte, stored bool) (parsed, error) {
	switch key {
	case config.KeyAccess:
		v, err := parseAccess(s.file, body, stored)
		if err != nil {
			return parsed{}, err
		}
		return parsed{value: accessOf(v.rules, v.domains, v.blocklist), apply: func(o *config.Overrides) {
			o.Access, o.AccessDomains, o.AccessBlocklist = &v.rules, v.domains, v.blocklist
		}}, nil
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
			Enabled *bool `json:"enabled"`
		}
		if err := decodeStrict(key, body, &v); err != nil {
			return parsed{}, err
		}
		if v.Enabled == nil {
			return parsed{}, &config.SettingError{Key: key, Field: "enabled", Reason: "required"}
		}
		access := config.AssistantAccess{Enabled: *v.Enabled}
		return parsed{value: Assistants{Enabled: access.Enabled},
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
		return parsed{value: systemMailOf(mailbox),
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
	case config.KeyExternalAccounts:
		return parseExternalAccounts(body)
	}
	return parsed{}, ErrUnknownKey
}

// ExternalAccounts is what each outside mail service's accounts may do here,
// every service listed.
type ExternalAccounts struct {
	Services ExternalServices `json:"services"`
}

// ExternalServices are the services by name. They are written in the order
// config.ExternalServices lists them, not sorted by name.
type ExternalServices map[string]ExternalService

// MarshalJSON writes the services in their listed order.
func (e ExternalServices) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	first := true
	for _, name := range config.ExternalServices {
		s, ok := e[name]
		if !ok {
			continue
		}
		if !first {
			b.WriteByte(',')
		}
		first = false
		k, err := json.Marshal(name)
		if err != nil {
			return nil, err
		}
		v, err := json.Marshal(s)
		if err != nil {
			return nil, err
		}
		b.Write(k)
		b.WriteByte(':')
		b.Write(v)
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

// ExternalService is one service's rule.
type ExternalService struct {
	SignIn     bool `json:"signIn"`
	AddAccount bool `json:"addAccount"`
}

func externalServiceOf(s config.ExternalService) ExternalService {
	return ExternalService{SignIn: s.SignIn, AddAccount: s.AddAccount}
}

// externalAccountsOf is every service as cfg has it in force.
func externalAccountsOf(cfg *config.Config) ExternalAccounts {
	out := ExternalAccounts{Services: ExternalServices{}}
	for _, name := range config.ExternalServices {
		out.Services[name] = externalServiceOf(cfg.ExternalService(name))
	}
	return out
}

// externalAccounts is the services the admin app set, as kept: only those.
type externalAccounts struct {
	Services ExternalServices `json:"services"`
	set      config.ExternalAccounts
}

// MarshalJSON keeps the services set.
func (e externalAccounts) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Services ExternalServices `json:"services"`
	}{e.Services})
}

func newExternalAccounts(set config.ExternalAccounts) externalAccounts {
	out := externalAccounts{Services: ExternalServices{}, set: set}
	for name, s := range set {
		out.Services[name] = externalServiceOf(s)
	}
	return out
}

// mergeExternalAccounts is kept with sent's services over it.
func mergeExternalAccounts(kept, sent externalAccounts) parsed {
	set := config.ExternalAccounts{}
	for name, s := range kept.set {
		set[name] = s
	}
	for name, s := range sent.set {
		set[name] = s
	}
	return parsedExternalAccounts(set)
}

func parsedExternalAccounts(set config.ExternalAccounts) parsed {
	return parsed{value: newExternalAccounts(set), apply: func(o *config.Overrides) { o.ExternalAccounts = set }}
}

// parseExternalAccounts reads {services: {name: {signIn, addAccount}}}: any
// subset of the services, each field left out true. A service in the
// earlier shape, {enabled, signIn: {mode, domains}, addAccount}, as a row
// kept before may hold, is read as config.OldExternalService says.
func parseExternalAccounts(body []byte) (parsed, error) {
	key := config.KeyExternalAccounts
	var v struct {
		Services map[string]json.RawMessage `json:"services"`
	}
	if err := decodeStrict(key, body, &v); err != nil {
		return parsed{}, err
	}
	set := config.ExternalAccounts{}
	for _, name := range slices.Sorted(maps.Keys(v.Services)) {
		rule, err := parseExternalService(name, v.Services[name])
		if err != nil {
			return parsed{}, err
		}
		set[name] = rule
	}
	return parsedExternalAccounts(set), nil
}

// parseExternalService reads one service's rule, in either shape. An error
// names the service, or the field that isn't true or false.
func parseExternalService(name string, body json.RawMessage) (config.ExternalService, error) {
	key, field := config.KeyExternalAccounts, "services."+name
	if !config.IsExternalService(name) {
		return config.ExternalService{}, &config.SettingError{Key: key, Field: field, Reason: "not a known service"}
	}
	var s struct {
		Enabled    json.RawMessage `json:"enabled"`
		SignIn     json.RawMessage `json:"signIn"`
		AddAccount json.RawMessage `json:"addAccount"`
	}
	if err := decodeStrict(key, body, &s); err != nil {
		reason := err.Error()
		var se *config.SettingError
		if errors.As(err, &se) {
			reason = se.Reason
		}
		return config.ExternalService{}, &config.SettingError{Key: key, Field: field, Reason: reason}
	}
	addAccount, err := jsonBool(s.AddAccount, field+".addAccount")
	if err != nil {
		return config.ExternalService{}, err
	}
	oldSignIn := bytes.HasPrefix(bytes.TrimSpace(s.SignIn), []byte("{"))
	if s.Enabled == nil && !oldSignIn {
		signIn, err := jsonBool(s.SignIn, field+".signIn")
		if err != nil {
			return config.ExternalService{}, err
		}
		return config.NewExternalService(name, signIn, addAccount)
	}
	enabled, err := jsonBool(s.Enabled, field+".enabled")
	if err != nil {
		return config.ExternalService{}, err
	}
	var mode *string
	if s.SignIn != nil && !isJSONNull(s.SignIn) {
		var old struct {
			Mode    *string         `json:"mode"`
			Domains json.RawMessage `json:"domains"`
		}
		if !oldSignIn {
			return config.ExternalService{}, &config.SettingError{Key: key, Field: field + ".signIn", Reason: "true or false, without enabled"}
		}
		if err := decodeStrict(key, s.SignIn, &old); err != nil {
			reason := err.Error()
			var se *config.SettingError
			if errors.As(err, &se) {
				reason = se.Reason
			}
			return config.ExternalService{}, &config.SettingError{Key: key, Field: field + ".signIn", Reason: reason}
		}
		mode = old.Mode
	}
	return config.OldExternalService(name, enabled, mode, addAccount)
}

// jsonBool is raw's true or false, nil when it is left out or null; anything
// else is an error naming field.
func jsonBool(raw json.RawMessage, field string) (*bool, error) {
	if raw == nil || isJSONNull(raw) {
		return nil, nil
	}
	var v bool
	if json.Unmarshal(raw, &v) != nil {
		return nil, &config.SettingError{Key: config.KeyExternalAccounts, Field: field, Reason: "must be true or false"}
	}
	return &v, nil
}

func isJSONNull(raw json.RawMessage) bool { return bytes.Equal(bytes.TrimSpace(raw), []byte("null")) }

// Access is the access rules as the API shows them, with the domains' own
// lists ([] for none).
type Access struct {
	Rules   []AccessRule   `json:"rules"`
	Domains []AccessDomain `json:"domains"`
	// Blocklist is what may neither sign in nor be added, over the rules.
	Blocklist []string `json:"blocklist"`
}

// AccessRule is one rule as the API shows it.
type AccessRule struct {
	Match      string `json:"match"`
	SignIn     bool   `json:"signIn"`
	AddAccount bool   `json:"addAccount"`
}

// AccessDomain is one domain's own lists as the API shows them. Add is null
// when the rules decide what its people may add.
type AccessDomain struct {
	Domain    string          `json:"domain"`
	SignInAt  []string        `json:"signInAt"`
	Add       []AccessAddRule `json:"add"`
	Blocklist []string        `json:"blocklist"`
}

// AccessAddRule is one entry of a domain's add list.
type AccessAddRule struct {
	Match      string `json:"match"`
	AddAccount bool   `json:"addAccount"`
}

func accessOf(rules config.AccessRules, domains []config.AccessDomain, blocklist config.AccessRules) Access {
	out := Access{Rules: make([]AccessRule, 0, len(rules)), Domains: make([]AccessDomain, 0, len(domains)), Blocklist: make([]string, 0, len(blocklist))}
	for _, r := range blocklist {
		out.Blocklist = append(out.Blocklist, r.Match)
	}
	for _, r := range rules {
		out.Rules = append(out.Rules, AccessRule{Match: r.Match, SignIn: r.SignIn, AddAccount: r.AddAccount})
	}
	for _, d := range domains {
		v := AccessDomain{Domain: d.Domain, SignInAt: orEmpty(d.SignInAt), Blocklist: make([]string, 0, len(d.Blocklist))}
		for _, r := range d.Blocklist {
			v.Blocklist = append(v.Blocklist, r.Match)
		}
		if d.Add != nil {
			v.Add = make([]AccessAddRule, 0, len(d.Add))
			for _, r := range d.Add {
				v.Add = append(v.Add, AccessAddRule{Match: r.Match, AddAccount: r.AddAccount})
			}
		}
		out.Domains = append(out.Domains, v)
	}
	return out
}

// accessValue is the access setting as read: the rules and the domains'
// lists.
type accessValue struct {
	rules     config.AccessRules
	domains   []config.AccessDomain
	blocklist config.AccessRules
}

// parseAccess reads {rules: [{match, signIn, addAccount}], domains?: [{domain,
// signInAt?, add?}], blocklist?: [match]}, every field of a rule required. Stored rules keep
// working when the bundled server has gone: their own rules are left out, as
// they cover nothing.
func parseAccess(file *config.Config, body []byte, stored bool) (accessValue, error) {
	key := config.KeyAccess
	var v struct {
		Rules     []json.RawMessage `json:"rules"`
		Domains   []json.RawMessage `json:"domains"`
		Blocklist []string          `json:"blocklist"`
	}
	if err := decodeStrict(key, body, &v); err != nil {
		return accessValue{}, err
	}
	if v.Rules == nil {
		return accessValue{}, &config.SettingError{Key: key, Field: "rules", Reason: "required"}
	}
	_, bundled := file.Bundled()
	in, err := accessRuleInputs(v.Rules, "rules", stored && !bundled, true)
	if err != nil {
		return accessValue{}, err
	}
	rules, err := config.NewAccessRules(in, bundled)
	if err != nil {
		return accessValue{}, err
	}
	domains := make([]config.AccessDomainInput, 0, len(v.Domains))
	for i, raw := range v.Domains {
		field := fmt.Sprintf("domains[%d]", i)
		var d struct {
			Domain    *string           `json:"domain"`
			SignInAt  []string          `json:"signInAt"`
			Add       []json.RawMessage `json:"add"`
			Blocklist []string          `json:"blocklist"`
		}
		if err := decodeStrict(key, raw, &d); err != nil {
			return accessValue{}, fieldError(field, err)
		}
		if d.Domain == nil {
			return accessValue{}, &config.SettingError{Key: key, Field: field + ".domain", Reason: "required"}
		}
		one := config.AccessDomainInput{Domain: *d.Domain, SignInAt: d.SignInAt, Blocklist: d.Blocklist}
		// A null or missing add leaves d.Add nil: the rules decide.
		if d.Add != nil {
			add, err := accessRuleInputs(d.Add, field+".add", stored && !bundled, false)
			if err != nil {
				return accessValue{}, err
			}
			one.Add = &add
		}
		domains = append(domains, one)
	}
	checked, err := config.NewAccessDomains(domains, rules, bundled)
	if err != nil {
		return accessValue{}, err
	}
	blocklist, err := config.NewAccessBlocklist(v.Blocklist)
	if err != nil {
		return accessValue{}, err
	}
	return accessValue{rules: rules, domains: checked, blocklist: blocklist}, nil
}

// accessRuleInputs reads rules as sent under field ("rules", or a domain's
// "domains[i].add"): {match, signIn, addAccount} with signIn true, else
// {match, addAccount}, every field required. dropOwn leaves out "own", for
// stored rules whose bundled server has gone.
func accessRuleInputs(raws []json.RawMessage, field string, dropOwn, signIn bool) ([]config.AccessRuleInput, error) {
	in := make([]config.AccessRuleInput, 0, len(raws))
	for i, raw := range raws {
		f := fmt.Sprintf("%s[%d]", field, i)
		var r struct {
			Match      *string `json:"match"`
			SignIn     *bool   `json:"signIn"`
			AddAccount *bool   `json:"addAccount"`
		}
		if err := decodeStrict(config.KeyAccess, raw, &r); err != nil {
			return nil, fieldError(f, err)
		}
		switch {
		case signIn && (r.Match == nil || r.SignIn == nil || r.AddAccount == nil):
			return nil, &config.SettingError{Key: config.KeyAccess, Field: f, Reason: "match, signIn and addAccount are required"}
		case !signIn && r.SignIn != nil:
			return nil, &config.SettingError{Key: config.KeyAccess, Field: f, Reason: "takes only match and addAccount"}
		case !signIn && (r.Match == nil || r.AddAccount == nil):
			return nil, &config.SettingError{Key: config.KeyAccess, Field: f, Reason: "match and addAccount are required"}
		}
		if dropOwn && *r.Match == config.AccessOwn {
			continue
		}
		rule := config.AccessRuleInput{Match: *r.Match, AddAccount: *r.AddAccount}
		if r.SignIn != nil {
			rule.SignIn = *r.SignIn
		}
		in = append(in, rule)
	}
	return in, nil
}

// fieldError is err from decoding one part of the access value, naming
// field.
func fieldError(field string, err error) error {
	reason := err.Error()
	var se *config.SettingError
	if errors.As(err, &se) {
		reason = se.Reason
	}
	return &config.SettingError{Key: config.KeyAccess, Field: field, Reason: reason}
}
