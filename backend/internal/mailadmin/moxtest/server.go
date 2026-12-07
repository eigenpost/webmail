package moxtest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
)

// What the fake knows about running the server: sign-ins, the queue,
// blocklists, received reports. Tests put them in with the methods below.

// Limits are an account's limits as mox stores them, 0 for none.
type Limits struct {
	Storage       int64
	Send          int32
	NewRecipients int32
}

// Queued is a message waiting to leave.
type Queued struct {
	ID          int64
	From        string
	To          string
	Subject     string
	Size        int64
	Queued      time.Time
	Attempts    int
	NextAttempt time.Time
	LastError   string
	Held        bool
}

// Retired is a message that left the queue.
type Retired struct {
	ID int64
	// Account is the mox account that sent it.
	Account   string
	From      string
	To        string
	Subject   string
	Finished  time.Time
	Delivered bool
	Attempts  int
	LastError string
}

// SignIn is a group of sign-in attempts as mox keeps them.
type SignIn struct {
	Account   string
	Address   string
	Result    string
	RemoteIP  string
	Protocol  string
	Mechanism string
	Count     int64
	First     time.Time
	Last      time.Time
}

type report struct {
	id               int64
	domain, reporter string
	at               time.Time
	passed, failed   int64
}

// SlowChecks holds every domain check until release is called, as a mox
// waiting on DNS would. Calls other than checks still answer.
func (s *Server) SlowChecks() (release func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	gate := make(chan struct{})
	s.checkGate = gate
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.checkGate == gate {
			s.checkGate = nil
			close(gate)
		}
	}
}

// ChecksWaiting returns how many domain checks SlowChecks is holding.
func (s *Server) ChecksWaiting() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.checksWaiting
}

// waitForChecks holds a domain check while SlowChecks says so, or until its
// caller goes.
func (s *Server) waitForChecks(r *http.Request) {
	s.mu.Lock()
	gate := s.checkGate
	if gate == nil {
		s.mu.Unlock()
		return
	}
	s.checksWaiting++
	s.mu.Unlock()
	select {
	case <-gate:
	case <-r.Context().Done():
	}
	s.mu.Lock()
	s.checksWaiting--
	s.mu.Unlock()
}

// Enqueue puts a message in the queue and returns its id.
func (s *Server) Enqueue(q Queued) int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastQueued++
	q.ID = s.lastQueued
	if q.Queued.IsZero() {
		q.Queued = time.Now()
	}
	if q.NextAttempt.IsZero() {
		q.NextAttempt = time.Now().Add(time.Hour)
	}
	s.queue = append(s.queue, &q)
	return q.ID
}

// Message returns the queued message id, or false when it isn't queued.
func (s *Server) Message(id int64) (Queued, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, q := range s.queue {
		if q.ID == id {
			return *q, true
		}
	}
	return Queued{}, false
}

// Retire records a message that left the queue.
func (s *Server) Retire(r Retired) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastQueued++
	r.ID = s.lastQueued
	s.retired = append(s.retired, r)
}

// RecordSignIn records a group of sign-in attempts.
func (s *Server) RecordSignIn(in SignIn) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if in.First.IsZero() {
		in.First = in.Last
	}
	if in.Count == 0 {
		in.Count = 1
	}
	s.signIns = append(s.signIns, in)
}

// SetBlocklists sets what DNSBLStatus answers: per server address, per list,
// "pass" or the list's failure.
func (s *Server) SetBlocklists(status map[string]map[string]string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.blocklists = status
}

// SetStaticConfig sets the text of mox.conf that ConfigFiles answers.
func (s *Server) SetStaticConfig(text string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.static = text
}

// configFiles answers the paths and texts of mox.conf and domains.conf; the
// fake keeps no domains.conf text.
func (s *Server) configFiles(params) (any, *refusal) {
	return []any{"config/mox.conf", "config/domains.conf", s.static, ""}, nil
}

// DMARCReport records a DMARC report reporter sent about domain, covering
// the day up to at, and returns its id.
func (s *Server) DMARCReport(domain, reporter string, at time.Time, passed, failed int64) int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastReport++
	s.dmarc = append(s.dmarc, report{id: s.lastReport, domain: domain, reporter: reporter, at: at, passed: passed, failed: failed})
	return s.lastReport
}

// TLSReport records a TLS report reporter sent about domain, covering the
// day up to at, and returns its id.
func (s *Server) TLSReport(domain, reporter string, at time.Time, succeeded, failed int64) int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastReport++
	s.tls = append(s.tls, report{id: s.lastReport, domain: domain, reporter: reporter, at: at, passed: succeeded, failed: failed})
	return s.lastReport
}

// SetUsage sets how much mail the account holds.
func (s *Server) SetUsage(accountName string, bytes int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if a := s.accounts[accountName]; a != nil {
		a.used = bytes
	}
}

// AccountLimits returns the account's limits and whether new senders still
// wait the first time, as last saved.
func (s *Server) AccountLimits(accountName string) (Limits, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a := s.accounts[accountName]
	if a == nil {
		return Limits{}, false
	}
	return a.limits, a.firstTimeSenderDelay
}

// DomainDisabled reports whether the domain is turned off.
func (s *Server) DomainDisabled(name string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.domains[name]
	return d != nil && d.disabled
}

func (s *Server) loginAttempts(p params) (any, *refusal) {
	account := p.str(0)
	var limit int
	if err := json.Unmarshal(p[1], &limit); err != nil {
		return nil, &refusal{"sherpa:badParams", "bad limit"}
	}
	matching := []SignIn{}
	for _, in := range s.signIns {
		if account == "" || in.Account == account {
			matching = append(matching, in)
		}
	}
	slices.SortStableFunc(matching, func(a, b SignIn) int { return b.Last.Compare(a.Last) })
	if limit > 0 && len(matching) > limit {
		matching = matching[:limit]
	}
	out := []map[string]any{}
	for _, in := range matching {
		out = append(out, map[string]any{
			"Last": in.Last, "First": in.First, "Count": in.Count, "AccountName": in.Account, "LoginAddress": in.Address,
			"RemoteIP": in.RemoteIP, "Protocol": in.Protocol, "AuthMech": in.Mechanism, "Result": in.Result, "UserAgent": "",
		})
	}
	return out, nil
}

// queueIDs is the IDs of a queue filter, which is all the fake filters on.
func queueIDs(p params) []int64 {
	var filter struct{ IDs []int64 }
	if err := json.Unmarshal(p[0], &filter); err != nil {
		return nil
	}
	return filter.IDs
}

func (s *Server) matching(p params) []*Queued {
	ids := queueIDs(p)
	var out []*Queued
	for _, q := range s.queue {
		if len(ids) == 0 || slices.Contains(ids, q.ID) {
			out = append(out, q)
		}
	}
	return out
}

func localpartDomain(address string) (string, string) {
	lp, d, _ := strings.Cut(address, "@")
	return lp, d
}

func results(lastError string, attempts int) []map[string]any {
	if attempts == 0 {
		return nil
	}
	return []map[string]any{{"Success": lastError == "", "Error": lastError}}
}

func (s *Server) queueList(p params) (any, *refusal) {
	out := []map[string]any{}
	for _, q := range s.matching(p) {
		senderLP, senderDomain := localpartDomain(q.From)
		rcptLP, rcptDomain := localpartDomain(q.To)
		var last any
		if q.Attempts > 0 {
			last = q.Queued
		}
		out = append(out, map[string]any{
			"ID": q.ID, "Queued": q.Queued, "Hold": q.Held, "SenderLocalpart": senderLP, "SenderDomainStr": senderDomain,
			"RecipientLocalpart": rcptLP, "RecipientDomainStr": rcptDomain, "Attempts": q.Attempts, "MaxAttempts": 0,
			"NextAttempt": q.NextAttempt, "LastAttempt": last, "Results": results(q.LastError, q.Attempts),
			"Size": q.Size, "Subject": q.Subject,
		})
	}
	return out, nil
}

func (s *Server) queueNextAttemptSet(p params) (any, *refusal) {
	var minutes int
	if err := json.Unmarshal(p[1], &minutes); err != nil {
		return nil, &refusal{"sherpa:badParams", "bad minutes"}
	}
	found := s.matching(p)
	for _, q := range found {
		q.NextAttempt = time.Now().Add(time.Duration(minutes) * time.Minute)
	}
	return len(found), nil
}

func (s *Server) queueHoldSet(p params) (any, *refusal) {
	found := s.matching(p)
	for _, q := range found {
		q.Held = p.boolean(1)
	}
	return len(found), nil
}

func (s *Server) queueDrop(p params) (any, *refusal) {
	found := s.matching(p)
	s.queue = slices.DeleteFunc(s.queue, func(q *Queued) bool { return slices.Contains(found, q) })
	return len(found), nil
}

func (s *Server) queueSize(params) (any, *refusal) { return len(s.queue), nil }

// retiredList filters on the sending account and the result, the parts of
// mox's filter Eigenpost uses.
func (s *Server) retiredList(p params) (any, *refusal) {
	var filter struct {
		Account string
		Success *bool
	}
	if err := json.Unmarshal(p[0], &filter); err != nil {
		return nil, &refusal{"sherpa:badParams", "bad filter"}
	}
	sorted := slices.Clone(s.retired)
	slices.SortStableFunc(sorted, func(a, b Retired) int { return b.Finished.Compare(a.Finished) })
	out := []map[string]any{}
	for _, r := range sorted {
		if filter.Account != "" && r.Account != filter.Account || filter.Success != nil && r.Delivered != *filter.Success {
			continue
		}
		senderLP, senderDomain := localpartDomain(r.From)
		rcptLP, rcptDomain := localpartDomain(r.To)
		out = append(out, map[string]any{
			"ID": r.ID, "SenderAccount": r.Account, "SenderLocalpart": senderLP, "SenderDomainStr": senderDomain, "RecipientLocalpart": rcptLP,
			"RecipientDomainStr": rcptDomain, "Attempts": r.Attempts, "Results": results(r.LastError, r.Attempts),
			"Subject": r.Subject, "LastActivity": r.Finished, "Success": r.Delivered,
		})
	}
	return out, nil
}

func (s *Server) dnsblStatus(params) (any, *refusal) {
	status := s.blocklists
	if status == nil {
		status = map[string]map[string]string{}
	}
	return []any{status, nil, nil}, nil
}

// reportsIn returns the reports about the domain in p[2] ("" for all) from
// between p[0] and p[1].
func reportsIn(all []report, p params) ([]report, *refusal) {
	var start, end time.Time
	if err := json.Unmarshal(p[0], &start); err != nil {
		return nil, &refusal{"sherpa:badParams", "bad start"}
	}
	if err := json.Unmarshal(p[1], &end); err != nil {
		return nil, &refusal{"sherpa:badParams", "bad end"}
	}
	var out []report
	for _, r := range all {
		if (p.str(2) == "" || r.domain == p.str(2)) && !r.at.Before(start) && !r.at.After(end) {
			out = append(out, r)
		}
	}
	return out, nil
}

func (s *Server) dmarcReports(p params) (any, *refusal) {
	found, failed := reportsIn(s.dmarc, p)
	if failed != nil {
		return nil, failed
	}
	out := []any{}
	for _, r := range found {
		out = append(out, r.dmarcReport())
	}
	return out, nil
}

// dmarcReport is the report as mox stores it: a row that passed and one
// that failed, from documentation addresses.
func (r report) dmarcReport() map[string]any {
	row := func(ip string, count int64, verdict, disposition string) map[string]any {
		return map[string]any{
			"Row": map[string]any{"SourceIP": ip, "Count": count, "PolicyEvaluated": map[string]any{
				"Disposition": disposition, "DKIM": verdict, "SPF": verdict,
			}},
			"AuthResults": map[string]any{
				"DKIM": []any{map[string]any{"Domain": r.domain, "Selector": "fake", "Result": verdict}},
				"SPF":  []any{map[string]any{"Domain": r.domain, "Scope": "mfrom", "Result": verdict}},
			},
		}
	}
	return map[string]any{
		"ID": r.id, "Domain": r.domain, "FromDomain": r.domain,
		"ReportMetadata": map[string]any{
			"OrgName": r.reporter, "ReportID": fmt.Sprint(r.id),
			"DateRange": map[string]any{"Begin": r.at.Add(-24 * time.Hour).Unix(), "End": r.at.Unix()},
		},
		"PolicyPublished": map[string]any{"Domain": r.domain, "Policy": "reject", "SubdomainPolicy": "", "Percentage": 100},
		"Records":         []any{row("192.0.2.1", r.passed, "pass", "none"), row("198.51.100.7", r.failed, "fail", "reject")},
	}
}

// tlsReport is the report as mox stores it: one policy, with one kind of
// failure when any failed.
func (r report) tlsReport() map[string]any {
	failures := []any{}
	if r.failed > 0 {
		failures = append(failures, map[string]any{
			"ResultType": "certificate-expired", "SendingMTAIP": "192.0.2.1", "ReceivingMXHostname": "mail." + r.domain,
			"FailedSessionCount": r.failed, "FailureReasonCode": "", "AdditionalInformation": "certificate expired",
		})
	}
	return map[string]any{
		"ID": r.id, "Domain": r.domain, "FromDomain": r.reporter,
		"Report": map[string]any{
			"OrganizationName": r.reporter,
			"DateRange":        map[string]any{"Start": r.at.Add(-24 * time.Hour), "End": r.at},
			"Policies": []any{map[string]any{
				"Policy": map[string]any{"Type": "sts", "Domain": r.domain},
				"Summary": map[string]any{
					"TotalSuccessfulSessionCount": r.passed, "TotalFailureSessionCount": r.failed,
				},
				"FailureDetails": failures,
			}},
		},
	}
}

// reportID finds report p[1] among all when it is about domain p[0], as mox
// does; otherwise mox's refusal.
func reportID(all []report, p params, kind string) (report, *refusal) {
	var id int64
	if err := json.Unmarshal(p[1], &id); err != nil {
		return report{}, &refusal{"sherpa:badParams", "bad reportID"}
	}
	for _, r := range all {
		if r.id == id && r.domain == p.str(0) {
			return r, nil
		}
	}
	return report{}, userError("fetching %s from database: absent", kind)
}

func (s *Server) dmarcReportID(p params) (any, *refusal) {
	r, failed := reportID(s.dmarc, p, "dmarc aggregate report")
	if failed != nil {
		return nil, failed
	}
	return r.dmarcReport(), nil
}

func (s *Server) tlsReportID(p params) (any, *refusal) {
	r, failed := reportID(s.tls, p, "tls report")
	if failed != nil {
		return nil, failed
	}
	return r.tlsReport(), nil
}

func (s *Server) tlsReports(p params) (any, *refusal) {
	found, failed := reportsIn(s.tls, p)
	if failed != nil {
		return nil, failed
	}
	out := []any{}
	for _, r := range found {
		out = append(out, r.tlsReport())
	}
	return out, nil
}

func (s *Server) clientConfigsDomain(p params) (any, *refusal) {
	if s.domains[strings.ToLower(p.str(0))] == nil {
		return nil, userError("finding client configs: unknown domain")
	}
	host := map[string]string{"ASCII": "mail.example.net", "Unicode": ""}
	return map[string]any{"Entries": []any{
		map[string]any{"Protocol": "Submission (SMTP)", "Host": host, "Port": 465, "Listener": "public", "Note": "with TLS"},
		map[string]any{"Protocol": "IMAP", "Host": host, "Port": 993, "Listener": "public", "Note": "with TLS"},
		map[string]any{"Protocol": "Submission (SMTP)", "Host": host, "Port": 587, "Listener": "public", "Note": "STARTTLS optional"},
	}}, nil
}

func (s *Server) domainDisabledSave(p params) (any, *refusal) {
	d := s.domains[strings.ToLower(p.str(0))]
	if d == nil {
		return nil, userError("saving disabled setting for domain: bad request: domain not present")
	}
	d.disabled = p.boolean(1)
	return nil, nil
}

func (s *Server) version(params) (any, *refusal) {
	return []string{"v0.0.15-go1.24.2", "linux", "amd64"}, nil
}

// HoldRule is a hold rule as mox keeps it.
type HoldRule struct {
	ID              int64
	Account         string
	SenderDomain    string
	RecipientDomain string
}

func (r HoldRule) answer() map[string]any {
	domain := func(name string) map[string]string { return map[string]string{"ASCII": name, "Unicode": ""} }
	return map[string]any{
		"ID": r.ID, "Account": r.Account, "SenderDomain": domain(r.SenderDomain), "RecipientDomain": domain(r.RecipientDomain),
		"SenderDomainStr": r.SenderDomain, "RecipientDomainStr": r.RecipientDomain,
	}
}

// HoldRules returns the hold rules, oldest first.
func (s *Server) HoldRules() []HoldRule {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.holdRules)
}

func (s *Server) queueHoldRuleList(params) (any, *refusal) {
	out := []any{}
	for _, r := range s.holdRules {
		out = append(out, r.answer())
	}
	return out, nil
}

// queueHoldRuleAdd adds the rule and holds the queued mail it matches, as
// mox does. The fake's queue knows no accounts, so a rule naming one holds
// nothing already queued.
func (s *Server) queueHoldRuleAdd(p params) (any, *refusal) {
	var hr struct {
		Account            string
		SenderDomainStr    string
		RecipientDomainStr string
	}
	if err := json.Unmarshal(p[0], &hr); err != nil {
		return nil, &refusal{"sherpa:badParams", "bad hold rule"}
	}
	for _, d := range []string{hr.SenderDomainStr, hr.RecipientDomainStr} {
		if strings.ContainsAny(d, " @/") {
			return nil, userError("parsing domain %q: idna: disallowed rune", d)
		}
	}
	s.lastHoldRule++
	rule := HoldRule{
		ID: s.lastHoldRule, Account: hr.Account,
		SenderDomain: strings.ToLower(hr.SenderDomainStr), RecipientDomain: strings.ToLower(hr.RecipientDomainStr),
	}
	s.holdRules = append(s.holdRules, rule)
	for _, q := range s.queue {
		_, from := localpartDomain(q.From)
		_, to := localpartDomain(q.To)
		if rule.Account == "" && (rule.SenderDomain == "" || strings.EqualFold(from, rule.SenderDomain)) &&
			(rule.RecipientDomain == "" || strings.EqualFold(to, rule.RecipientDomain)) {
			q.Held = true
		}
	}
	return rule.answer(), nil
}

func (s *Server) queueHoldRuleRemove(p params) (any, *refusal) {
	var id int64
	if err := json.Unmarshal(p[0], &id); err != nil {
		return nil, &refusal{"sherpa:badParams", "bad holdRuleID"}
	}
	before := len(s.holdRules)
	s.holdRules = slices.DeleteFunc(s.holdRules, func(r HoldRule) bool { return r.ID == id })
	if len(s.holdRules) == before {
		return nil, &refusal{"server:error", "removing queue hold rule: absent"}
	}
	return nil, nil
}
