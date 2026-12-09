// Package moxtest is a fake of mox's administration interface for unit tests,
// keeping domains, accounts, addresses and aliases in memory and answering
// with mox's own refusals, as captured from v0.0.15. Real reaches the mox in
// backend/compose.test.yaml for integration tests.
package moxtest

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode"
)

// Password is the fake's administrator password.
const Password = "fake-admin-password-1"

// Server is a running fake.
type Server struct {
	// URL is the administration interface's address, ending in /admin/.
	URL string

	mu         sync.Mutex
	loginToken map[string]bool   // LoginPrep tokens not yet used
	sessions   map[string]string // session cookie to CSRF token
	// people's sessions on the account interface: cookie to CSRF token and account
	people   map[string]personSession
	logins   int
	calls    map[string]int
	down     bool
	domains  map[string]*domain
	accounts map[string]*account
	// addresses maps a canonical address to its account name.
	addresses map[string]string

	queue        []*Queued
	retired      []Retired
	lastQueued   int64
	signIns      []SignIn
	blocklists   map[string]map[string]string
	dmarc        []report
	tls          []report
	lastReport   int64
	holdRules    []HoldRule
	lastHoldRule int64
	// checkGate, while set, holds every domain check until it is closed.
	checkGate     chan struct{}
	checksWaiting int
	// webserver is the web server configuration, as mox's admin API shows it.
	webserver json.RawMessage
	// onAppPasswordAdd, when set, is told each app password the administrator
	// makes, with its value.
	onAppPasswordAdd func(accountName, value string)
	// static is mox.conf as ConfigFiles answers it.
	static string
	// refusals are the user errors the next call to each function answers
	// with instead of doing it.
	refusals map[string]string
	// upstream makes the calls only Eigenpost's build of mox has unknown, as
	// an upstream mox answers them.
	upstream        bool
	lastSendKey     int64
	lastAppPassword int64
	lastFactor      int64
}

type domain struct {
	disabled bool
	aliases  map[string]*alias
	// dmarc and tlsrpt are where the domain's reports go, nil for nowhere.
	// DomainAdd names its account, which then can't be removed while they do.
	dmarc, tlsrpt *reportAddress
	// dkim are the domain's DKIM selectors, sign those it signs with.
	dkim map[string]selector
	sign []string
	// secondFactor is the domain's SecondFactor: "required", "optional" or "".
	secondFactor string
}

type alias struct {
	Addresses    []string
	PostPublic   bool
	ListMembers  bool
	AllowMsgFrom bool
}

type account struct {
	domain        string
	addresses     []string
	password      string
	loginDisabled string
	// ownPassword is whether the account may choose its own password; mox
	// creates every account without.
	ownPassword bool
	fullName    string
	used        int64
	limits      Limits
	// firstTimeSenderDelay is mox's default for a new account.
	firstTimeSenderDelay bool
	rejectsMailbox       string
	keepRejects          bool
	// junk is the junk filter's settings, nil when it is off.
	junk                map[string]any
	keepRetiredMessages int64
	keepRetiredWebhooks int64
	suppressions        []Suppression
	// system refuses every sign-in; the account sends only with a send key.
	system   bool
	sendKeys []sendKey
	// appPasswords are made by the person at the identity service; the
	// administrator only lists and removes them.
	appPasswords []AppPassword
	// factors are the person's second factors, added at the identity service.
	factors []Factor
}

// Factor is one of an account's second factors as mox's admin API answers it.
type Factor struct {
	ID       int64
	Type     string
	Name     string
	Created  time.Time
	LastUsed *time.Time
}

// AppPassword is one of an account's app passwords as mox's admin API answers
// it, without its value.
type AppPassword struct {
	ID          int64
	Name        string
	Scope       string
	Created     time.Time
	LastUsed    time.Time
	LastAddress string
}

// sendKey is one of an account's send keys. mox keeps a hash; the fake keeps
// the key, since nothing reads it but the test.
type sendKey struct {
	ID       int64
	Name     string
	key      string
	Created  time.Time
	LastUsed time.Time
}

// newAccount is an account as mox makes it: refused mail filed in Rejects,
// its junk filter on, new senders waiting the first time.
func newAccount(domainName, address string) *account {
	return &account{
		domain: domainName, addresses: []string{address}, firstTimeSenderDelay: true, rejectsMailbox: "Rejects",
		junk: map[string]any{"Threshold": 0.95, "Onegrams": true, "Twograms": false, "Threegrams": false, "MaxPower": 0.01, "TopWords": 10, "IgnoreWords": 0.1, "RareWords": 2},
	}
}

type personSession struct {
	csrf, account string
}

// New starts a fake with no domains, closed when the test ends.
func New(t *testing.T) *Server {
	t.Helper()
	s := &Server{
		loginToken: map[string]bool{},
		sessions:   map[string]string{},
		people:     map[string]personSession{},
		calls:      map[string]int{},
		refusals:   map[string]string{},
		domains:    map[string]*domain{},
		accounts:   map[string]*account{},
		addresses:  map[string]string{},
		webserver:  json.RawMessage(`{"WebDNSDomainRedirects":[],"WebDomainRedirects":null,"WebHandlers":[]}`),
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /admin/api/{function}", s.serve)
	mux.HandleFunc("POST /account/api/{function}", s.serveAccount)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	s.URL = srv.URL + "/admin/"
	return s
}

// Expire forgets every session, as mox does when it restarts or a session
// times out.
func (s *Server) Expire() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sessions = map[string]string{}
}

// SetDown makes every call answer 503, as a proxy in front of a stopped mox
// would.
func (s *Server) SetDown(down bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.down = down
}

// RefuseNext makes the next call to function refuse with message as a user
// error, as mox does for a change it judges wrong that the fake would take.
func (s *Server) RefuseNext(function, message string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refusals[function] = message
}

// SetUpstream makes the calls only Eigenpost's build of mox has (system
// mailboxes and send keys) unknown, as an upstream mox answers them: 404 with
// sherpa's own error. Accounts then show no System field either.
func (s *Server) SetUpstream(upstream bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.upstream = upstream
}

// AddAppPassword gives the account an app password, as the person would make
// one at the identity service, and returns its id; 0 for an unknown account.
func (s *Server) AddAppPassword(accountName, name, scope string, created time.Time) int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	a := s.accounts[accountName]
	if a == nil {
		return 0
	}
	s.lastAppPassword++
	a.appPasswords = append(a.appPasswords, AppPassword{ID: s.lastAppPassword, Name: name, Scope: scope, Created: created.UTC()})
	return s.lastAppPassword
}

// AddFactor gives the account a second factor, as the person would add one at
// the identity service, and returns its id; 0 for an unknown account.
func (s *Server) AddFactor(accountName, typ, name string, created time.Time) int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	a := s.accounts[accountName]
	if a == nil {
		return 0
	}
	s.lastFactor++
	a.factors = append(a.factors, Factor{ID: s.lastFactor, Type: typ, Name: name, Created: created.UTC()})
	return s.lastFactor
}

// FactorCount returns how many second factors the account has.
func (s *Server) FactorCount(accountName string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	a := s.accounts[accountName]
	if a == nil {
		return 0
	}
	return len(a.factors)
}

// SecondFactor returns the domain's SecondFactor setting.
func (s *Server) SecondFactor(domainName string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.domains[domainName]
	if d == nil {
		return ""
	}
	return d.secondFactor
}

func (s *Server) factorList(p params) (any, *refusal) {
	a := s.accounts[p.str(0)]
	if a == nil {
		return nil, noSuchAccount()
	}
	out := slices.Clone(a.factors)
	if out == nil {
		out = []Factor{}
	}
	return out, nil
}

// factorsReset removes every factor, and as mox does, the app passwords.
func (s *Server) factorsReset(p params) (any, *refusal) {
	a := s.accounts[p.str(0)]
	if a == nil {
		return nil, noSuchAccount()
	}
	a.factors, a.appPasswords = nil, nil
	return nil, nil
}

func (s *Server) domainSecondFactorSave(p params) (any, *refusal) {
	d := s.domains[strings.ToLower(p.str(0))]
	if d == nil {
		return nil, userError("saving second factor setting: domain does not exist")
	}
	setting := p.str(1)
	if setting != "required" && setting != "optional" {
		return nil, userError("second factor must be required or optional")
	}
	d.secondFactor = setting
	return nil, nil
}

// AppPasswordCount returns how many app passwords the account has.
func (s *Server) AppPasswordCount(accountName string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	a := s.accounts[accountName]
	if a == nil {
		return 0
	}
	return len(a.appPasswords)
}

// System reports whether the account is a system mailbox.
func (s *Server) System(accountName string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	a := s.accounts[accountName]
	return a != nil && a.system
}

// SendsWith reports whether submission would take key for the account: one
// of its send keys, while it is a system mailbox and not disabled.
func (s *Server) SendsWith(accountName, key string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	a := s.accounts[accountName]
	if a == nil || !a.system || a.loginDisabled != "" {
		return false
	}
	return slices.ContainsFunc(a.sendKeys, func(k sendKey) bool { return k.key == key })
}

// Logins returns how many times the administrator logged in.
func (s *Server) Logins() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.logins
}

// Calls returns how many times function was called, refusals included.
func (s *Server) Calls(function string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls[function]
}

// SignsIn reports whether the account would let password in: it has that
// password and is neither disabled nor a system mailbox.
func (s *Server) SignsIn(accountName, password string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	a := s.accounts[accountName]
	return a != nil && a.password != "" && a.password == password && a.loginDisabled == "" && !a.system
}

type refusal struct {
	code, message string
}

func userError(format string, args ...any) *refusal {
	return &refusal{"user:error", fmt.Sprintf(format, args...)}
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	function := r.PathValue("function")
	if function == "CheckDomain" {
		s.waitForChecks(r)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls[function]++
	if s.down {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	var body struct {
		Params []json.RawMessage `json:"params"`
	}
	data, err := io.ReadAll(r.Body)
	if err == nil {
		err = json.Unmarshal(data, &body)
	}
	if err != nil {
		answer(w, nil, &refusal{"sherpa:badRequest", "invalid request body"})
		return
	}
	switch function {
	case "LoginPrep":
		token := randomToken()
		s.loginToken[token] = true
		http.SetCookie(w, &http.Cookie{Name: "webadminlogin", Value: token, Path: "/admin/", MaxAge: 30, HttpOnly: true})
		answer(w, token, nil)
		return
	case "Login":
		s.login(w, r, body.Params)
		return
	}
	if r.Header.Get("x-mox-csrf") == "" {
		answer(w, nil, &refusal{"user:noAuth", "missing required csrf header"})
		return
	}
	cookie, err := r.Cookie("webadminsession")
	csrf, known := "", false
	if err == nil {
		csrf, known = s.sessions[cookie.Value]
	}
	if !known {
		answer(w, nil, &refusal{"user:noAuth", `no session for "admin" web interface`})
		return
	}
	if csrf != r.Header.Get("x-mox-csrf") {
		answer(w, nil, &refusal{"user:badAuth", "mismatch between csrf and session tokens"})
		return
	}
	handler, ok := functions[function]
	if !ok || (s.upstream && forkOnly[function]) {
		unknownFunction(w, function)
		return
	}
	if len(body.Params) != handler.params {
		answer(w, nil, &refusal{"sherpa:badParams", fmt.Sprintf("function %q: bad number of parameters: got %d, want %d", function, len(body.Params), handler.params)})
		return
	}
	if message, ok := s.refusals[function]; ok {
		delete(s.refusals, function)
		answer(w, nil, userError("%s", message))
		return
	}
	result, failed := handler.run(s, params(body.Params))
	answer(w, result, failed)
}

func (s *Server) login(w http.ResponseWriter, r *http.Request, raw []json.RawMessage) {
	if len(raw) != 2 {
		answer(w, nil, &refusal{"sherpa:badParams", fmt.Sprintf(`function "Login": bad number of parameters: got %d, want 2`, len(raw))})
		return
	}
	p := params(raw)
	token, password := p.str(0), p.str(1)
	cookie, err := r.Cookie("webadminlogin")
	if err != nil || cookie.Value != token || !s.loginToken[token] {
		answer(w, nil, userError("missing login token cookie"))
		return
	}
	if password != Password {
		answer(w, nil, &refusal{"user:loginFailed", "invalid credentials"})
		return
	}
	delete(s.loginToken, token)
	session, csrf := randomToken(), randomToken()
	s.sessions[session] = csrf
	s.logins++
	http.SetCookie(w, &http.Cookie{Name: "webadminsession", Value: session, Path: "/admin/", HttpOnly: true})
	http.SetCookie(w, &http.Cookie{Name: "webadminlogin", Value: "", Path: "/admin/", MaxAge: -1, HttpOnly: true})
	answer(w, csrf, nil)
}

func answer(w http.ResponseWriter, result any, failed *refusal) {
	out := map[string]any{"result": result}
	if failed != nil {
		out["error"] = map[string]string{"code": failed.code, "message": failed.message}
	}
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(out); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

// unknownFunction answers as sherpa does for a function the server doesn't
// have: 404, with its own error.
func unknownFunction(w http.ResponseWriter, function string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusNotFound)
	out := map[string]any{"error": map[string]string{"code": "sherpa:badFunction", "message": fmt.Sprintf("function %q does not exist", function)}}
	if err := json.NewEncoder(w).Encode(out); err != nil {
		// The status is out already; the client sees a cut answer.
		slog.Default().Warn("moxtest: writing an answer failed", "function", function, "error", err)
	}
}

func randomToken() string { return rand.Text() }

// params decodes a call's parameters leniently: a fake has no use for type errors.
type params []json.RawMessage

func (p params) str(i int) string {
	var v string
	if err := json.Unmarshal(p[i], &v); err != nil {
		return ""
	}
	return v
}

func (p params) boolean(i int) bool {
	var v bool
	if err := json.Unmarshal(p[i], &v); err != nil {
		return false
	}
	return v
}

func (p params) int64(i int) int64 {
	var v int64
	if err := json.Unmarshal(p[i], &v); err != nil {
		return 0
	}
	return v
}

func (p params) strs(i int) []string {
	var v []string
	if err := json.Unmarshal(p[i], &v); err != nil {
		return nil
	}
	return v
}

type function struct {
	params int
	run    func(*Server, params) (any, *refusal)
}

var functions = map[string]function{
	"Domains":                  {0, (*Server).listDomains},
	"Domain":                   {1, (*Server).getDomain},
	"DomainLocalparts":         {1, (*Server).domainLocalparts},
	"DomainAdd":                {4, (*Server).domainAdd},
	"DomainRemove":             {1, (*Server).domainRemove},
	"DomainRecords":            {1, (*Server).domainRecords},
	"CheckDomain":              {1, (*Server).checkDomain},
	"Accounts":                 {0, (*Server).listAccounts},
	"Account":                  {1, (*Server).getAccount},
	"AccountAdd":               {2, (*Server).accountAdd},
	"AccountRemove":            {1, (*Server).accountRemove},
	"SetPassword":              {2, (*Server).setPassword},
	"AccountLoginDisabledSave": {2, (*Server).loginDisabledSave},
	"AddressAdd":               {2, (*Server).addressAdd},
	"AddressRemove":            {1, (*Server).addressRemove},
	"AliasAdd":                 {3, (*Server).aliasAdd},
	"AliasUpdate":              {5, (*Server).aliasUpdate},
	"AliasRemove":              {2, (*Server).aliasRemove},
	"AliasAddressesAdd":        {3, (*Server).aliasAddressesAdd},
	"AliasAddressesRemove":     {3, (*Server).aliasAddressesRemove},
	"AccountSettingsSave":      {6, (*Server).accountSettingsSave},
	"Logout":                   {0, (*Server).logout},
	"LoginAttempts":            {2, (*Server).loginAttempts},
	"QueueList":                {2, (*Server).queueList},
	"QueueNextAttemptSet":      {2, (*Server).queueNextAttemptSet},
	"QueueHoldSet":             {2, (*Server).queueHoldSet},
	"QueueDrop":                {1, (*Server).queueDrop},
	"QueueSize":                {0, (*Server).queueSize},
	"RetiredList":              {2, (*Server).retiredList},
	"DNSBLStatus":              {0, (*Server).dnsblStatus},
	"DMARCReports":             {3, (*Server).dmarcReports},
	"TLSReports":               {3, (*Server).tlsReports},
	"ClientConfigsDomain":      {1, (*Server).clientConfigsDomain},
	"DomainDisabledSave":       {2, (*Server).domainDisabledSave},
	"Version":                  {0, (*Server).version},
	"DomainConfig":             {1, (*Server).domainConfig},
	"DomainDKIMAdd":            {9, (*Server).domainDKIMAdd},
	"DomainDKIMSave":           {3, (*Server).domainDKIMSave},
	"DomainDKIMRemove":         {2, (*Server).domainDKIMRemove},
	"DomainDMARCAddressSave":   {5, (*Server).domainDMARCAddressSave},
	"DomainTLSRPTAddressSave":  {5, (*Server).domainTLSRPTAddressSave},
	"DMARCReportID":            {2, (*Server).dmarcReportID},
	"TLSReportID":              {2, (*Server).tlsReportID},
	"QueueHoldRuleList":        {0, (*Server).queueHoldRuleList},
	"QueueHoldRuleAdd":         {1, (*Server).queueHoldRuleAdd},
	"QueueHoldRuleRemove":      {1, (*Server).queueHoldRuleRemove},
	// Calls only Eigenpost's fork of mox has.
	"AccountSuppressionList":        {1, (*Server).accountSuppressionList},
	"AccountSuppressionRemove":      {2, (*Server).accountSuppressionRemove},
	"AccountJunkFilterSave":         {2, (*Server).accountJunkFilterSave},
	"AccountRejectsSave":            {3, (*Server).accountRejectsSave},
	"AccountKeepRetiredPeriodsSave": {3, (*Server).accountKeepRetiredPeriodsSave},
	"WebserverConfig":               {0, (*Server).webserverConfig},
	"ConfigFiles":                   {0, (*Server).configFiles},
	"WebserverConfigSave":           {2, (*Server).webserverConfigSave},
	"AccountSystemSave":             {2, (*Server).accountSystemSave},
	"SendKeyCreate":                 {2, (*Server).sendKeyCreate},
	"SendKeys":                      {1, (*Server).sendKeyList},
	"SendKeyRemove":                 {2, (*Server).sendKeyRemove},
	"AppPasswords":                  {1, (*Server).appPasswordList},
	"AppPasswordRemove":             {2, (*Server).appPasswordRemove},
	"AppPasswordAdd":                {3, (*Server).appPasswordAdd},
	"Factors":                       {1, (*Server).factorList},
	"FactorsReset":                  {1, (*Server).factorsReset},
	"DomainSecondFactorSave":        {2, (*Server).domainSecondFactorSave},
}

// forkOnly are the calls SetUpstream makes unknown.
var forkOnly = map[string]bool{
	"AccountSystemSave": true, "SendKeyCreate": true, "SendKeys": true, "SendKeyRemove": true,
	"AppPasswords": true, "AppPasswordRemove": true, "AppPasswordAdd": true,
	"Factors": true, "FactorsReset": true, "DomainSecondFactorSave": true,
}

// noSuchAccount is how the fork's system and send key calls refuse an
// account that isn't configured.
func noSuchAccount() *refusal { return userError("looking up account: no such account") }

func (s *Server) accountSystemSave(p params) (any, *refusal) {
	a := s.accounts[p.str(0)]
	if a == nil {
		return nil, noSuchAccount()
	}
	a.system = p.boolean(1)
	return nil, nil
}

// sendKeyName is the fork's rule for a send key's name.
func sendKeyName(name string) bool {
	n := 0
	for _, r := range name {
		if unicode.IsControl(r) {
			return false
		}
		n++
	}
	return n >= 1 && n <= 64
}

func (s *Server) sendKeyCreate(p params) (any, *refusal) {
	a := s.accounts[p.str(0)]
	if a == nil {
		return nil, noSuchAccount()
	}
	name := p.str(1)
	if !sendKeyName(name) {
		return nil, userError("creating send key: send key name must be 1 to 64 characters, without control characters")
	}
	if slices.ContainsFunc(a.sendKeys, func(k sendKey) bool { return k.Name == name }) {
		return nil, userError("creating send key: send key with this name already exists")
	}
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return nil, &refusal{"server:error", err.Error()}
	}
	s.lastSendKey++
	k := sendKey{ID: s.lastSendKey, Name: name, key: "epsk_" + base64.RawURLEncoding.EncodeToString(buf), Created: time.Now().UTC()}
	a.sendKeys = append(a.sendKeys, k)
	return []any{k.key, k}, nil
}

// sendKeyList lists by name, as mox does.
func (s *Server) sendKeyList(p params) (any, *refusal) {
	a := s.accounts[p.str(0)]
	if a == nil {
		return nil, noSuchAccount()
	}
	out := slices.Clone(a.sendKeys)
	slices.SortFunc(out, func(x, y sendKey) int { return strings.Compare(x.Name, y.Name) })
	return out, nil
}

func (s *Server) sendKeyRemove(p params) (any, *refusal) {
	a := s.accounts[p.str(0)]
	if a == nil {
		return nil, noSuchAccount()
	}
	id := p.int64(1)
	i := slices.IndexFunc(a.sendKeys, func(k sendKey) bool { return k.ID == id })
	if i < 0 {
		return nil, userError("removing send key: unknown send key")
	}
	a.sendKeys = slices.Delete(a.sendKeys, i, i+1)
	return nil, nil
}

// appPasswordList lists by name, as mox lists send keys.
func (s *Server) appPasswordList(p params) (any, *refusal) {
	a := s.accounts[p.str(0)]
	if a == nil {
		return nil, noSuchAccount()
	}
	out := slices.Clone(a.appPasswords)
	slices.SortFunc(out, func(x, y AppPassword) int { return strings.Compare(x.Name, y.Name) })
	return out, nil
}

// OnAppPasswordAdd has fn told each app password the administrator makes,
// with its value, while the call is answered: a test makes a fake mail server
// take it.
func (s *Server) OnAppPasswordAdd(fn func(accountName, value string)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.onAppPasswordAdd = fn
}

// AppPasswordNames returns the names of the account's app passwords.
func (s *Server) AppPasswordNames(accountName string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	a := s.accounts[accountName]
	if a == nil {
		return nil
	}
	names := make([]string, 0, len(a.appPasswords))
	for _, p := range a.appPasswords {
		names = append(names, p.Name)
	}
	return names
}

// appPasswordAdd makes an app password as the fork's admin API does: a name
// unique in the account and a scope, answered with its value once.
func (s *Server) appPasswordAdd(p params) (any, *refusal) {
	name, scope := strings.TrimSpace(p.str(1)), p.str(2)
	a := s.accounts[p.str(0)]
	switch {
	case a == nil:
		return nil, noSuchAccount()
	case name == "":
		return nil, userError("app password name required")
	case scope != "mail" && scope != "calendar" && scope != "both":
		return nil, userError("scope must be mail, calendar or both")
	case slices.ContainsFunc(a.appPasswords, func(k AppPassword) bool { return k.Name == name }):
		return nil, userError("app password with this name already present")
	}
	s.lastAppPassword++
	a.appPasswords = append(a.appPasswords, AppPassword{ID: s.lastAppPassword, Name: name, Scope: scope, Created: time.Now().UTC()})
	value := "epap_" + rand.Text()
	if s.onAppPasswordAdd != nil {
		s.onAppPasswordAdd(p.str(0), value)
	}
	return map[string]any{"ID": s.lastAppPassword, "Value": value}, nil
}

func (s *Server) appPasswordRemove(p params) (any, *refusal) {
	a := s.accounts[p.str(0)]
	if a == nil {
		return nil, noSuchAccount()
	}
	id := p.int64(1)
	i := slices.IndexFunc(a.appPasswords, func(k AppPassword) bool { return k.ID == id })
	if i < 0 {
		return nil, userError("removing app password: unknown app password")
	}
	a.appPasswords = slices.Delete(a.appPasswords, i, i+1)
	return nil, nil
}

// SetWebserver replaces the web server configuration, given as mox's admin
// API shows it.
func (s *Server) SetWebserver(conf string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.webserver = json.RawMessage(conf)
}

// Webserver returns the web server configuration as mox's admin API shows it.
func (s *Server) Webserver() json.RawMessage {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append(json.RawMessage(nil), s.webserver...)
}

// webserverConfig answers as mox does: the whole-domain redirects only as
// WebDNSDomainRedirects, with WebDomainRedirects, the form a save takes them
// in, always null.
func (s *Server) webserverConfig(params) (any, *refusal) {
	return s.webserver, nil
}

// webserverConfigSave saves the new configuration only when the old one's
// redirects and handlers are what the server has, as mox does. Like mox it
// takes the redirects from the new configuration's WebDomainRedirects alone,
// so a save that leaves them out removes them.
func (s *Server) webserverConfigSave(p params) (any, *refusal) {
	var oldConf, current, newConf map[string]json.RawMessage
	if err := json.Unmarshal(p[0], &oldConf); err != nil {
		return nil, &refusal{"sherpa:badParams", "bad oldConf"}
	}
	if err := json.Unmarshal(s.webserver, &current); err != nil {
		return nil, &refusal{"server:error", "bad stored config"}
	}
	for _, key := range []string{"WebDNSDomainRedirects", "WebHandlers"} {
		same, err := sameJSON(orNull(oldConf[key]), orNull(current[key]))
		if err != nil {
			return nil, &refusal{"sherpa:badParams", "bad oldConf"}
		}
		if !same {
			return nil, userError("config has changed")
		}
	}
	if err := json.Unmarshal(p[1], &newConf); err != nil {
		return nil, &refusal{"sherpa:badParams", "bad newConf"}
	}
	var names [][2]string
	if raw := newConf["WebDomainRedirects"]; len(raw) > 0 {
		if err := json.Unmarshal(raw, &names); err != nil {
			return nil, &refusal{"sherpa:badParams", "bad newConf"}
		}
	}
	type domain struct{ ASCII, Unicode string }
	redirects := [][2]domain{}
	seen := map[string]bool{}
	for _, r := range names {
		from := strings.ToLower(r[0])
		if seen[from] {
			return nil, userError("checking redirect %s: already present", r[0])
		}
		seen[from] = true
		redirects = append(redirects, [2]domain{{ASCII: from}, {ASCII: strings.ToLower(r[1])}})
	}
	slices.SortFunc(redirects, func(a, b [2]domain) int { return strings.Compare(a[0].ASCII, b[0].ASCII) })
	handlers := orNull(newConf["WebHandlers"])
	saved, err := json.Marshal(map[string]any{
		"WebDNSDomainRedirects": redirects,
		"WebDomainRedirects":    nil,
		"WebHandlers":           handlers,
	})
	if err != nil {
		return nil, &refusal{"server:error", err.Error()}
	}
	s.webserver = saved
	return s.webserver, nil
}

// orNull is raw, or JSON null when it is missing.
func orNull(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return json.RawMessage("null")
	}
	return raw
}

// sameJSON reports whether a and b hold the same value.
func sameJSON(a, b json.RawMessage) (bool, error) {
	var x, y any
	if err := json.Unmarshal(a, &x); err != nil {
		return false, err
	}
	if err := json.Unmarshal(b, &y); err != nil {
		return false, err
	}
	return reflect.DeepEqual(x, y), nil
}

// canonical is an address as mox compares it: local part and domain without case.
func canonical(address string) string { return strings.ToLower(address) }

// split splits an address; "@domain", with no local part, is mox's catch-all
// for the domain.
func split(address string) (localpart, domainName string, ok bool) {
	i := strings.LastIndex(address, "@")
	if i < 0 || i == len(address)-1 {
		return "", "", false
	}
	return address[:i], strings.ToLower(address[i+1:]), true
}

func (s *Server) listDomains(params) (any, *refusal) {
	names := make([]string, 0, len(s.domains))
	for name := range s.domains {
		names = append(names, name)
	}
	slices.Sort(names)
	out := []map[string]any{}
	for _, name := range names {
		d := s.domains[name]
		out = append(out, map[string]any{"Disabled": d.disabled, "Domain": map[string]string{"ASCII": name, "Unicode": ""}, "DMARC": d.dmarc, "TLSRPT": d.tlsrpt})
	}
	return out, nil
}

func (s *Server) getDomain(p params) (any, *refusal) {
	name := strings.ToLower(p.str(0))
	if s.domains[name] == nil {
		return nil, userError("looking up domain: no such domain")
	}
	return map[string]string{"ASCII": name, "Unicode": ""}, nil
}

func (s *Server) domainLocalparts(p params) (any, *refusal) {
	name := strings.ToLower(p.str(0))
	d := s.domains[name]
	if d == nil {
		return nil, userError("looking up domain: no such domain")
	}
	localparts := map[string]string{}
	for address, accountName := range s.addresses {
		if lp, dn, _ := split(address); dn == name {
			localparts[lp] = accountName
		}
	}
	return []any{localparts, d.aliases}, nil
}

func (s *Server) domainAdd(p params) (any, *refusal) {
	name, accountName, localpart := strings.ToLower(p.str(1)), p.str(2), p.str(3)
	if name == "" || strings.ContainsAny(name, " @/") {
		return nil, userError("parsing domain: idna: to ascii: idna: disallowed rune U+0020")
	}
	if s.domains[name] != nil {
		return nil, userError("adding domain: bad request: domain already present")
	}
	existing := s.accounts[accountName]
	if existing != nil && localpart != "" {
		return nil, userError("adding domain: bad request: account already exists (leave localpart empty when using an existing account)")
	}
	if existing == nil && localpart == "" {
		return nil, userError("adding domain: bad request: account does not yet exist (specify a localpart)")
	}
	s.domains[name] = newDomain(name, accountName)
	if existing != nil {
		// mox gives an existing account the domain's postmaster address.
		address := "postmaster@" + name
		existing.addresses = append(existing.addresses, address)
		s.addresses[canonical(address)] = accountName
		return nil, nil
	}
	address := localpart + "@" + name
	s.accounts[accountName] = newAccount(name, address)
	s.addresses[canonical(address)] = accountName
	return nil, nil
}

func (s *Server) domainRemove(p params) (any, *refusal) {
	name := strings.ToLower(p.str(0))
	if s.domains[name] == nil {
		return nil, userError("removing domain: bad request: domain does not exist")
	}
	var remaining []string
	for address, accountName := range s.addresses {
		if _, dn, _ := split(address); dn == name {
			remaining = append(remaining, fmt.Sprintf("account %q: destination %q: unknown domain for address", accountName, address))
		}
	}
	if len(remaining) > 0 {
		slices.Sort(remaining)
		return nil, userError("removing domain: writing domains.conf: config error: %s", strings.Join(remaining, "; "))
	}
	delete(s.domains, name)
	return nil, nil
}

func (s *Server) domainRecords(p params) (any, *refusal) {
	name := strings.ToLower(p.str(0))
	d := s.domains[name]
	if d == nil {
		return nil, userError("lookup domain: unknown domain")
	}
	return append([]string{
		"; Deliver email for the domain to this host.",
		name + ".                    MX 10 mail.example.net.",
		name + ".                    TXT \"v=spf1 mx ~all\"",
		"_dmarc." + name + ".             TXT \"v=DMARC1;p=reject\"",
	}, d.dkimRecords(name)...), nil
}

func (s *Server) checkDomain(p params) (any, *refusal) {
	name := strings.ToLower(p.str(0))
	if s.domains[name] == nil {
		return nil, &refusal{"user:notFound", "domain not found"}
	}
	empty := map[string]any{"Errors": nil, "Warnings": nil, "Instructions": nil}
	return map[string]any{
		"Domain": "",
		"DNSSEC": empty, "IPRev": empty, "TLS": empty, "DANE": empty, "DKIM": empty,
		"DMARC": empty, "HostTLSRPT": empty, "DomainTLSRPT": empty, "MTASTS": empty,
		"SRVConf": empty, "Autoconf": empty, "Autodiscover": empty,
		"MX": map[string]any{
			"Errors":       []string{"No MX records found for the domain."},
			"Warnings":     nil,
			"Instructions": []string{"Add an MX record for " + name + "."},
		},
		"SPF": map[string]any{"Errors": nil, "Warnings": []string{"No SPF record for the domain."}, "Instructions": nil},
	}, nil
}

func (s *Server) listAccounts(params) (any, *refusal) {
	var all, disabled []string
	for name, a := range s.accounts {
		all = append(all, name)
		if a.loginDisabled != "" {
			disabled = append(disabled, name)
		}
	}
	slices.Sort(all)
	slices.Sort(disabled)
	return []any{all, disabled}, nil
}

func (s *Server) getAccount(p params) (any, *refusal) {
	a := s.accounts[p.str(0)]
	if a == nil {
		return nil, userError("looking up account: no such account")
	}
	destinations := map[string]any{}
	for _, address := range a.addresses {
		destinations[address] = map[string]any{"Mailbox": ""}
	}
	conf := map[string]any{
		"Domain": a.domain, "LoginDisabled": a.loginDisabled, "Destinations": destinations, "FullName": a.fullName,
		"MaxOutgoingMessagesPerDay": a.limits.Send, "MaxFirstTimeRecipientsPerDay": a.limits.NewRecipients,
		"QuotaMessageSize": a.limits.Storage, "NoFirstTimeSenderDelay": !a.firstTimeSenderDelay, "NoCustomPassword": !a.ownPassword,
		"RejectsMailbox": a.rejectsMailbox, "KeepRejects": a.keepRejects, "JunkFilter": a.junk,
		"KeepRetiredMessagePeriod": a.keepRetiredMessages, "KeepRetiredWebhookPeriod": a.keepRetiredWebhooks,
	}
	if !s.upstream {
		conf["System"] = a.system
	}
	return []any{conf, a.used}, nil
}

// addressAvailable is mox's check before an address is given to an account.
func (s *Server) addressAvailable(address string) (string, *refusal) {
	localpart, name, ok := split(address)
	if !ok {
		return "", &refusal{"user:error", "parsing email address: invalid email address: expected @"}
	}
	d := s.domains[name]
	if d == nil {
		return "", &refusal{"user:error", "address not available: domain does not exist"}
	}
	if _, taken := s.addresses[canonical(address)]; taken {
		return "", &refusal{"user:error", fmt.Sprintf("address not available: canonicalized address %s already configured", canonical(address))}
	}
	if d.aliases[strings.ToLower(localpart)] != nil {
		return "", &refusal{"user:error", "address not available: address in use as alias"}
	}
	return localpart + "@" + name, nil
}

func (s *Server) accountAdd(p params) (any, *refusal) {
	name, address := p.str(0), p.str(1)
	if s.accounts[name] != nil {
		return nil, userError("adding account: bad request: account already present")
	}
	address, failed := s.addressAvailable(address)
	if failed != nil {
		return nil, userError("adding account: bad request: %s", failed.message)
	}
	_, domainName, _ := split(address)
	s.accounts[name] = newAccount(domainName, address)
	s.addresses[canonical(address)] = name
	return nil, nil
}

func (s *Server) accountRemove(p params) (any, *refusal) {
	name := p.str(0)
	a := s.accounts[name]
	if a == nil {
		return nil, userError("removing account: bad request: open account: no such account")
	}
	var reporting []string
	for dn, d := range s.domains {
		var parts []string
		if d.dmarc != nil && d.dmarc.Account == name {
			parts = append(parts, fmt.Sprintf("domain %s: DMARC account %q does not exist", dn, name))
		}
		if d.tlsrpt != nil && d.tlsrpt.Account == name {
			parts = append(parts, fmt.Sprintf("domain %s: TLSRPT account %q does not exist", dn, name))
		}
		if len(parts) > 0 {
			reporting = append(reporting, strings.Join(parts, "; "))
		}
	}
	if len(reporting) > 0 {
		slices.Sort(reporting)
		return nil, userError("removing account: writing domains.conf: config error: %s", strings.Join(reporting, "; "))
	}
	for _, address := range a.addresses {
		if lp, dn, member := s.aliasOf(address); member {
			return nil, userError("removing account: writing domains.conf: config error: domain %s: alias %s: references non-existent address %q", dn, lp, address)
		}
	}
	for _, address := range a.addresses {
		delete(s.addresses, canonical(address))
	}
	delete(s.accounts, name)
	return nil, nil
}

// aliasOf returns an alias address is a member of.
func (s *Server) aliasOf(address string) (localpart, domainName string, ok bool) {
	for dn, d := range s.domains {
		for lp, a := range d.aliases {
			if slices.Contains(a.Addresses, address) {
				return lp, dn, true
			}
		}
	}
	return "", "", false
}

func (s *Server) setPassword(p params) (any, *refusal) {
	name, password := p.str(0), p.str(1)
	if len(password) < 8 {
		return nil, userError("message must be at least 8 characters")
	}
	if strings.HasPrefix(password, "epsk_") {
		return nil, userError(`password must not start with "epsk_"`)
	}
	a := s.accounts[name]
	if a == nil {
		return nil, &refusal{"server:error", "open account: no such account"}
	}
	if len(password) > 72 {
		return nil, &refusal{"server:error", "setting password: generating password hash: bcrypt: password length exceeds 72 bytes"}
	}
	a.password = password
	// A stolen password could have made them, so they go with it.
	a.appPasswords = nil
	return nil, nil
}

func (s *Server) loginDisabledSave(p params) (any, *refusal) {
	a := s.accounts[p.str(0)]
	if a == nil {
		return nil, &refusal{"server:error", "open account: no such account"}
	}
	a.loginDisabled = p.str(1)
	return nil, nil
}

func (s *Server) addressAdd(p params) (any, *refusal) {
	address, name := p.str(0), p.str(1)
	a := s.accounts[name]
	if a == nil {
		return nil, userError("adding address: bad request: account does not exist")
	}
	address, failed := s.addressAvailable(address)
	if failed != nil {
		return nil, userError("adding address: bad request: %s", failed.message)
	}
	a.addresses = append(a.addresses, address)
	s.addresses[canonical(address)] = name
	return nil, nil
}

func (s *Server) addressRemove(p params) (any, *refusal) {
	address := p.str(0)
	name, ok := s.addresses[canonical(address)]
	if !ok {
		return nil, userError("removing address: bad request: address does not exists")
	}
	a := s.accounts[name]
	i := slices.IndexFunc(a.addresses, func(x string) bool { return canonical(x) == canonical(address) })
	stored := a.addresses[i]
	for dn, d := range s.domains {
		for lp, al := range d.aliases {
			if slices.Contains(al.Addresses, stored) && len(al.Addresses) == 1 {
				return nil, &refusal{"server:error", fmt.Sprintf("removing address: address is last member of alias %s@%s, add new members or remove alias first", lp, dn)}
			}
		}
	}
	for _, d := range s.domains {
		for _, al := range d.aliases {
			al.Addresses = slices.DeleteFunc(al.Addresses, func(x string) bool { return x == stored })
		}
	}
	a.addresses = slices.Delete(a.addresses, i, i+1)
	delete(s.addresses, canonical(address))
	return nil, nil
}

// checkMembers is mox's configuration check of an alias's members.
func (s *Server) checkMembers(prefix, localpart, domainName string, members []string) *refusal {
	if len(members) == 0 {
		return userError("%s: writing domains.conf: config error: domain %s: alias %s: alias \"%s@%s\" needs at least one destination address", prefix, domainName, localpart, localpart, domainName)
	}
	seen := map[string]bool{}
	for _, m := range members {
		if seen[m] {
			return userError("%s: writing domains.conf: config error: domain %s: alias %s: duplicate address %q", prefix, domainName, localpart, m)
		}
		seen[m] = true
		name, ok := s.addresses[canonical(m)]
		if !ok || !slices.Contains(s.accounts[name].addresses, m) {
			return userError("%s: writing domains.conf: config error: domain %s: alias %s: references non-existent address %q", prefix, domainName, localpart, m)
		}
	}
	return nil
}

func (s *Server) aliasAdd(p params) (any, *refusal) {
	localpart, domainName := strings.ToLower(p.str(0)), strings.ToLower(p.str(1))
	var a alias
	if err := json.Unmarshal(p[2], &a); err != nil {
		return nil, &refusal{"sherpa:badParams", "bad alias"}
	}
	d := s.domains[domainName]
	if d == nil {
		return nil, userError("adding alias: bad request: domain not present")
	}
	if d.aliases[localpart] != nil {
		return nil, userError("adding alias: bad request: alias already present")
	}
	if _, isAddress := s.addresses[canonical(localpart+"@"+domainName)]; isAddress {
		return nil, userError("adding alias: writing domains.conf: config error: domain %s: alias %s: alias \"%s@%s\" already present as regular address", domainName, localpart, localpart, domainName)
	}
	if failed := s.checkMembers("adding alias", localpart, domainName, a.Addresses); failed != nil {
		return nil, failed
	}
	d.aliases[localpart] = &a
	return nil, nil
}

// findAlias looks the alias up as mox does: the domain first.
func (s *Server) findAlias(prefix, missing string, p params) (*alias, string, string, *refusal) {
	localpart, domainName := strings.ToLower(p.str(0)), strings.ToLower(p.str(1))
	d := s.domains[domainName]
	if d == nil {
		return nil, "", "", userError("%s: bad request: domain not present", prefix)
	}
	a := d.aliases[localpart]
	if a == nil {
		return nil, "", "", userError("%s: bad request: %s", prefix, missing)
	}
	return a, localpart, domainName, nil
}

func (s *Server) aliasUpdate(p params) (any, *refusal) {
	a, _, _, failed := s.findAlias("saving alias", "alias does not exist", p)
	if failed != nil {
		return nil, failed
	}
	a.PostPublic, a.ListMembers, a.AllowMsgFrom = p.boolean(2), p.boolean(3), p.boolean(4)
	return nil, nil
}

func (s *Server) aliasRemove(p params) (any, *refusal) {
	_, localpart, domainName, failed := s.findAlias("removing alias", "alias does not exist", p)
	if failed != nil {
		return nil, failed
	}
	delete(s.domains[domainName].aliases, localpart)
	return nil, nil
}

func (s *Server) aliasAddressesAdd(p params) (any, *refusal) {
	a, localpart, domainName, failed := s.findAlias("adding address to alias", "no such alias", p)
	if failed != nil {
		return nil, failed
	}
	members := append(slices.Clone(a.Addresses), p.strs(2)...)
	if failed := s.checkMembers("adding address to alias", localpart, domainName, members); failed != nil {
		return nil, failed
	}
	a.Addresses = members
	return nil, nil
}

func (s *Server) aliasAddressesRemove(p params) (any, *refusal) {
	a, localpart, domainName, failed := s.findAlias("removing address from alias", "no such alias", p)
	if failed != nil {
		return nil, failed
	}
	members := slices.Clone(a.Addresses)
	for _, m := range p.strs(2) {
		i := slices.Index(members, m)
		if i < 0 {
			return nil, userError("removing address from alias: bad request: address not found: %s", m)
		}
		members = slices.Delete(members, i, i+1)
	}
	if failed := s.checkMembers("removing address from alias", localpart, domainName, members); failed != nil {
		return nil, failed
	}
	a.Addresses = members
	return nil, nil
}

func (s *Server) logout(params) (any, *refusal) {
	s.sessions = map[string]string{}
	return nil, nil
}

// Unique returns name with a suffix no other test run uses, since the real mox
// is shared by every test in the run.
func Unique(name string) string { return name + strings.ToLower(rand.Text()[:8]) }

func (s *Server) accountSettingsSave(p params) (any, *refusal) {
	a := s.accounts[p.str(0)]
	if a == nil {
		return nil, &refusal{"server:error", "open account: no such account"}
	}
	var limits Limits
	if err := json.Unmarshal(p[1], &limits.Send); err != nil {
		return nil, &refusal{"sherpa:badParams", "bad maxOutgoingMessagesPerDay"}
	}
	if err := json.Unmarshal(p[2], &limits.NewRecipients); err != nil {
		return nil, &refusal{"sherpa:badParams", "bad maxFirstTimeRecipientsPerDay"}
	}
	if err := json.Unmarshal(p[3], &limits.Storage); err != nil {
		return nil, &refusal{"sherpa:badParams", "bad maxMsgSize"}
	}
	a.limits = limits
	a.firstTimeSenderDelay = p.boolean(4)
	a.ownPassword = !p.boolean(5)
	return nil, nil
}

// OwnPassword reports whether the account may choose its own password.
func (s *Server) OwnPassword(accountName string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	a := s.accounts[accountName]
	return a != nil && a.ownPassword
}

// accountByLogin is the account a person signs in to with address, as mox
// matches it: any of the account's addresses, without case.
func (s *Server) accountByLogin(address string) (string, *account) {
	name, ok := s.addresses[canonical(address)]
	if !ok {
		return "", nil
	}
	return name, s.accounts[name]
}

// serveAccount is mox's account interface: a person's own session and
// password.
func (s *Server) serveAccount(w http.ResponseWriter, r *http.Request) {
	function := r.PathValue("function")
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls["account."+function]++
	if s.down {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	var body struct {
		Params []json.RawMessage `json:"params"`
	}
	data, err := io.ReadAll(r.Body)
	if err == nil {
		err = json.Unmarshal(data, &body)
	}
	if err != nil {
		answer(w, nil, &refusal{"sherpa:badRequest", "invalid request body"})
		return
	}
	p := params(body.Params)
	switch function {
	case "LoginPrep":
		token := randomToken()
		s.loginToken[token] = true
		http.SetCookie(w, &http.Cookie{Name: "webaccountlogin", Value: token, Path: "/account/", MaxAge: 30, HttpOnly: true})
		answer(w, token, nil)
	case "Login":
		if len(p) != 3 {
			answer(w, nil, &refusal{"sherpa:badParams", fmt.Sprintf(`function "Login": bad number of parameters: got %d, want 3`, len(p))})
			return
		}
		cookie, err := r.Cookie("webaccountlogin")
		if err != nil || cookie.Value != p.str(0) || !s.loginToken[p.str(0)] {
			answer(w, nil, userError("missing login token cookie"))
			return
		}
		name, a := s.accountByLogin(p.str(1))
		if a == nil || a.password == "" || a.password != p.str(2) || a.loginDisabled != "" {
			answer(w, nil, &refusal{"user:loginFailed", "invalid credentials"})
			return
		}
		delete(s.loginToken, p.str(0))
		session, csrf := randomToken(), randomToken()
		s.people[session] = personSession{csrf: csrf, account: name}
		http.SetCookie(w, &http.Cookie{Name: "webaccountsession", Value: session, Path: "/account/", HttpOnly: true})
		answer(w, csrf, nil)
	case "SetPassword":
		cookie, err := r.Cookie("webaccountsession")
		var person personSession
		known := false
		if err == nil {
			person, known = s.people[cookie.Value]
		}
		if r.Header.Get("x-mox-csrf") == "" || !known {
			answer(w, nil, &refusal{"user:noAuth", "missing required csrf header"})
			return
		}
		if person.csrf != r.Header.Get("x-mox-csrf") {
			answer(w, nil, &refusal{"user:badAuth", "mismatch between csrf and session tokens"})
			return
		}
		if len(p) != 1 {
			answer(w, nil, &refusal{"sherpa:badParams", fmt.Sprintf(`function "SetPassword": bad number of parameters: got %d, want 1`, len(p))})
			return
		}
		password := p.str(0)
		a := s.accounts[person.account]
		switch {
		case len(password) < 8:
			answer(w, nil, userError("password must be at least 8 characters"))
		case !a.ownPassword:
			answer(w, nil, userError("setting password: custom password not allowed"))
		case len(password) > 72:
			answer(w, nil, &refusal{"server:error", "setting password: generating password hash: bcrypt: password length exceeds 72 bytes"})
		default:
			a.password = password
			answer(w, nil, nil)
		}
	default:
		unknownFunction(w, function)
	}
}
