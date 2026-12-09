package mailadmin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// What mox knows about running the server: sign-ins, the outgoing queue,
// blocklists, the reports other servers send, and its own version.

// MoxSignIn is a group of sign-in attempts mox keeps as one: the same
// account, address, result, client and way of signing in.
type MoxSignIn struct {
	// Account is mox's account name: "(admin)" for its administrator, "-"
	// when no account matched.
	Account string
	// Address is the address given, "" for the administrator.
	Address string
	// Result is "ok", "factorasked" (the right password, the second factor
	// asked next), or mox's failure: badcreds, badpassword, baduser,
	// badfactor, factorrequired, badprotocol, logindisabled, aborted, error, ...
	Result    string
	First     time.Time
	Last      time.Time
	Count     int64
	RemoteIP  string
	Protocol  string
	Mechanism string
	UserAgent string
}

// SignIns returns up to limit sign-in groups, newest first: of account, or
// of every account when account is "".
func (m *Mox) SignIns(ctx context.Context, account string, limit int) ([]MoxSignIn, error) {
	var answer []struct {
		Last, First  time.Time
		Count        int64
		AccountName  string
		LoginAddress string
		RemoteIP     string
		Protocol     string
		UserAgent    string
		AuthMech     string
		Result       string
	}
	if err := m.call(ctx, "LoginAttempts", []any{account, limit}, &answer); err != nil {
		return nil, err
	}
	out := make([]MoxSignIn, 0, len(answer))
	for _, a := range answer {
		out = append(out, MoxSignIn{
			Account: a.AccountName, Address: a.LoginAddress, Result: a.Result, First: a.First, Last: a.Last,
			Count: a.Count, RemoteIP: a.RemoteIP, Protocol: a.Protocol, Mechanism: a.AuthMech, UserAgent: a.UserAgent,
		})
	}
	slices.SortStableFunc(out, func(a, b MoxSignIn) int { return b.Last.Compare(a.Last) })
	return out, nil
}

// MoxQueued is a message waiting to leave.
type MoxQueued struct {
	ID          int64
	From        string
	To          string
	Subject     string
	Size        int64
	Queued      time.Time
	Attempts    int
	MaxAttempts int
	NextAttempt time.Time
	// LastAttempt is nil before the first.
	LastAttempt *time.Time
	// LastError is the last attempt's failure, one line, "" when it hasn't failed.
	LastError string
	Held      bool
}

// defaultMaxAttempts is how often mox tries a message whose own maximum is 0.
const defaultMaxAttempts = 8

// moxFilter is mox's queue filter; only set fields apply.
type moxFilter struct {
	Max         int32
	IDs         []int64
	Account     string
	From        string
	To          string
	Hold        *bool
	Submitted   string
	NextAttempt string
	Transport   *string
}

type moxSort struct {
	Field  string
	LastID int64
	Last   any
	Asc    bool
}

// moxResult is one delivery attempt.
type moxResult struct {
	Success bool
	Error   string
}

// lastError is the failure of the last attempt, on one line.
func lastError(results []moxResult) string {
	if len(results) == 0 || results[len(results)-1].Success {
		return ""
	}
	line, _, _ := strings.Cut(strings.TrimSpace(results[len(results)-1].Error), "\n")
	return strings.TrimSpace(line)
}

func address(localpart, domain string) string {
	if localpart == "" {
		return domain
	}
	return localpart + "@" + domain
}

// Queue lists the messages waiting to leave, oldest first.
func (m *Mox) Queue(ctx context.Context) ([]MoxQueued, error) {
	var answer []struct {
		ID                 int64
		Queued             time.Time
		Hold               bool
		SenderLocalpart    string
		SenderDomainStr    string
		RecipientLocalpart string
		RecipientDomainStr string
		Attempts           int
		MaxAttempts        int
		NextAttempt        time.Time
		LastAttempt        *time.Time
		Results            []moxResult
		Size               int64
		Subject            string
	}
	if err := m.call(ctx, "QueueList", []any{moxFilter{}, moxSort{Asc: true, Field: "Queued"}}, &answer); err != nil {
		return nil, err
	}
	out := make([]MoxQueued, 0, len(answer))
	for _, q := range answer {
		maxAttempts := q.MaxAttempts
		if maxAttempts == 0 {
			maxAttempts = defaultMaxAttempts
		}
		out = append(out, MoxQueued{
			ID: q.ID, From: address(q.SenderLocalpart, q.SenderDomainStr), To: address(q.RecipientLocalpart, q.RecipientDomainStr),
			Subject: q.Subject, Size: q.Size, Queued: q.Queued, Attempts: q.Attempts, MaxAttempts: maxAttempts,
			NextAttempt: q.NextAttempt, LastAttempt: q.LastAttempt, LastError: lastError(q.Results), Held: q.Hold,
		})
	}
	return out, nil
}

// queueChange runs a queue function on the one message id, which takes the
// filter and then args; ErrNotFound when no message has that id.
func (m *Mox) queueChange(ctx context.Context, function string, id int64, args ...any) error {
	var affected int
	if err := m.call(ctx, function, append([]any{moxFilter{IDs: []int64{id}}}, args...), &affected); err != nil {
		return err
	}
	if affected == 0 {
		return fmt.Errorf("%w: no queued message %d", ErrNotFound, id)
	}
	return nil
}

// QueueRetry tries the message again now.
func (m *Mox) QueueRetry(ctx context.Context, id int64) error {
	return m.queueChange(ctx, "QueueNextAttemptSet", id, 0)
}

// QueueHold stops the message being tried until it is released.
func (m *Mox) QueueHold(ctx context.Context, id int64, held bool) error {
	return m.queueChange(ctx, "QueueHoldSet", id, held)
}

// QueueDrop removes the message from the queue without telling its sender.
func (m *Mox) QueueDrop(ctx context.Context, id int64) error {
	return m.queueChange(ctx, "QueueDrop", id)
}

// QueueAction is a change made to many queued messages at once.
type QueueAction string

const (
	// QueueRetryNow tries the messages again now.
	QueueRetryNow QueueAction = "retry"
	// QueueHoldBack stops the messages being tried until they are released.
	QueueHoldBack QueueAction = "hold"
	// QueueRelease lets held messages be tried again.
	QueueRelease QueueAction = "release"
	// QueueRemove removes the messages without telling their senders.
	QueueRemove QueueAction = "remove"
)

// QueueApply makes action to those of ids still queued, in one call to mox,
// and returns them. mox reads a filter without ids as every message, so the
// ids are first narrowed to those queued and nothing is changed when none are.
// A message that leaves the queue between the two calls is still returned.
func (m *Mox) QueueApply(ctx context.Context, action QueueAction, ids []int64) ([]int64, error) {
	var function string
	var args []any
	switch action {
	case QueueRetryNow:
		function, args = "QueueNextAttemptSet", []any{0}
	case QueueHoldBack:
		function, args = "QueueHoldSet", []any{true}
	case QueueRelease:
		function, args = "QueueHoldSet", []any{false}
	case QueueRemove:
		function = "QueueDrop"
	default:
		return nil, fmt.Errorf("mailadmin: no queue action %q", action)
	}
	if len(ids) == 0 {
		return []int64{}, nil
	}
	var answer []struct{ ID int64 }
	if err := m.call(ctx, "QueueList", []any{moxFilter{IDs: ids}, moxSort{Asc: true, Field: "Queued"}}, &answer); err != nil {
		return nil, err
	}
	queued := make([]int64, 0, len(answer))
	for _, q := range answer {
		if slices.Contains(ids, q.ID) {
			queued = append(queued, q.ID)
		}
	}
	if len(queued) == 0 {
		return queued, nil
	}
	var affected int
	if err := m.call(ctx, function, append([]any{moxFilter{IDs: queued}}, args...), &affected); err != nil {
		return nil, err
	}
	return queued, nil
}

// MoxRetired is a message that left the queue, delivered or not.
type MoxRetired struct {
	ID        int64
	From      string
	To        string
	Subject   string
	Finished  time.Time
	Delivered bool
	Attempts  int
	LastError string
}

// retiredLimit bounds how many finished messages one listing reads.
const retiredLimit = 1000

// MoxRetiredFilter narrows a listing of finished messages; its zero value
// lists them all.
type MoxRetiredFilter struct {
	// Account is the mox account that sent them, "" for any.
	Account string
	// Delivered, when set, keeps only the delivered (true) or the failed.
	Delivered *bool
}

// Retired lists the messages that left the queue since, newest first, at
// most retiredLimit. mox keeps them only as long as each account's setting
// says.
func (m *Mox) Retired(ctx context.Context, since time.Time) ([]MoxRetired, error) {
	return m.RetiredMatching(ctx, since, MoxRetiredFilter{})
}

// RetiredMatching lists as Retired does those messages filter keeps. mox
// filters them itself, so the limit counts only those.
func (m *Mox) RetiredMatching(ctx context.Context, since time.Time, filter MoxRetiredFilter) ([]MoxRetired, error) {
	type retiredFilter struct {
		Max          int32
		IDs          []int64
		Account      string
		From         string
		To           string
		Submitted    string
		LastActivity string
		Transport    *string
		Success      *bool
	}
	var answer []struct {
		ID                 int64
		SenderLocalpart    string
		SenderDomainStr    string
		RecipientLocalpart string
		RecipientDomainStr string
		Attempts           int
		Results            []moxResult
		Subject            string
		LastActivity       time.Time
		Success            bool
	}
	if err := m.call(ctx, "RetiredList", []any{retiredFilter{Max: retiredLimit, Account: filter.Account, Success: filter.Delivered}, moxSort{Field: "LastActivity"}}, &answer); err != nil {
		return nil, err
	}
	out := []MoxRetired{}
	for _, r := range answer {
		if r.LastActivity.Before(since) {
			continue
		}
		failure := ""
		if !r.Success {
			failure = lastError(r.Results)
		}
		out = append(out, MoxRetired{
			ID: r.ID, From: address(r.SenderLocalpart, r.SenderDomainStr), To: address(r.RecipientLocalpart, r.RecipientDomainStr),
			Subject: r.Subject, Finished: r.LastActivity, Delivered: r.Success, Attempts: r.Attempts, LastError: failure,
		})
	}
	return out, nil
}

// MoxBlocklist is one of the server's addresses on one blocklist.
type MoxBlocklist struct {
	IP     string
	List   string
	Listed bool
	// Detail is the list's answer when it isn't a plain pass.
	Detail string
}

// Blocklists checks the server's outgoing addresses against the blocklists
// it is set to watch, sorted by address and list; none when it watches none.
// mox looks each one up as it is asked, so this waits on DNS.
func (m *Mox) Blocklists(ctx context.Context) ([]MoxBlocklist, error) {
	// The other two results are the lists used and watched, which the
	// statuses already name.
	var answer [3]json.RawMessage
	var results map[string]map[string]string
	if err := m.call(ctx, "DNSBLStatus", nil, &answer); err != nil {
		return nil, err
	}
	if err := decodeNullable(answer[0], &results); err != nil {
		return nil, err
	}
	out := []MoxBlocklist{}
	for ip, lists := range results {
		for list, status := range lists {
			b := MoxBlocklist{IP: ip, List: list, Listed: strings.HasPrefix(status, "fail")}
			if status != "pass" {
				b.Detail = status
			}
			out = append(out, b)
		}
	}
	slices.SortFunc(out, func(a, b MoxBlocklist) int {
		if c := strings.Compare(a.IP, b.IP); c != 0 {
			return c
		}
		return strings.Compare(a.List, b.List)
	})
	return out, nil
}

// MoxDMARCReporter is what one server reported about mail from a domain:
// how many messages, and how many passed DMARC.
type MoxDMARCReporter struct {
	Reporter string
	Messages int64
	Passed   int64
	Failed   int64
}

// MoxTLSReporter is what one server reported about connections to a domain.
type MoxTLSReporter struct {
	Reporter  string
	Succeeded int64
	Failed    int64
}

// DMARCReports sums the DMARC reports received about domain ("" for every
// domain) for periods overlapping start to end, per reporting organisation,
// sorted by it. A message passed when DKIM or SPF passed for it.
func (m *Mox) DMARCReports(ctx context.Context, domain string, start, end time.Time) ([]MoxDMARCReporter, error) {
	var answer []struct {
		ReportMetadata struct{ OrgName string }
		Records        []struct {
			Row struct {
				Count           int64
				PolicyEvaluated struct{ DKIM, SPF string }
			}
		}
	}
	if err := m.call(ctx, "DMARCReports", []any{start.UTC(), end.UTC(), domain}, &answer); err != nil {
		return nil, err
	}
	by := map[string]*MoxDMARCReporter{}
	for _, report := range answer {
		r := by[report.ReportMetadata.OrgName]
		if r == nil {
			r = &MoxDMARCReporter{Reporter: report.ReportMetadata.OrgName}
			by[r.Reporter] = r
		}
		for _, record := range report.Records {
			r.Messages += record.Row.Count
			if record.Row.PolicyEvaluated.DKIM == "pass" || record.Row.PolicyEvaluated.SPF == "pass" {
				r.Passed += record.Row.Count
			} else {
				r.Failed += record.Row.Count
			}
		}
	}
	out := make([]MoxDMARCReporter, 0, len(by))
	for _, r := range by {
		out = append(out, *r)
	}
	slices.SortFunc(out, func(a, b MoxDMARCReporter) int { return strings.Compare(a.Reporter, b.Reporter) })
	return out, nil
}

// TLSReports sums the TLS reports received about domain ("" for every
// domain) for periods overlapping start to end, per reporting organisation,
// sorted by it.
func (m *Mox) TLSReports(ctx context.Context, domain string, start, end time.Time) ([]MoxTLSReporter, error) {
	var answer []struct {
		Report struct {
			OrganizationName string
			Policies         []struct {
				Summary struct {
					TotalSuccessfulSessionCount int64
					TotalFailureSessionCount    int64
				}
			}
		}
	}
	if err := m.call(ctx, "TLSReports", []any{start.UTC(), end.UTC(), domain}, &answer); err != nil {
		return nil, err
	}
	by := map[string]*MoxTLSReporter{}
	for _, record := range answer {
		r := by[record.Report.OrganizationName]
		if r == nil {
			r = &MoxTLSReporter{Reporter: record.Report.OrganizationName}
			by[r.Reporter] = r
		}
		for _, p := range record.Report.Policies {
			r.Succeeded += p.Summary.TotalSuccessfulSessionCount
			r.Failed += p.Summary.TotalFailureSessionCount
		}
	}
	out := make([]MoxTLSReporter, 0, len(by))
	for _, r := range by {
		out = append(out, *r)
	}
	slices.SortFunc(out, func(a, b MoxTLSReporter) int { return strings.Compare(a.Reporter, b.Reporter) })
	return out, nil
}

// MoxClientConfig is one way a mail app reaches the server for a domain.
type MoxClientConfig struct {
	// Protocol is mox's name for it: "IMAP" or "Submission (SMTP)".
	Protocol string
	Host     string
	Port     int
	// Note is mox's word on its security: "with TLS", "STARTTLS optional", ...
	Note string
}

// ClientConfigs returns the settings mail apps use for domain, in mox's order.
func (m *Mox) ClientConfigs(ctx context.Context, domain string) ([]MoxClientConfig, error) {
	var answer struct {
		Entries []struct {
			Protocol string
			Host     struct{ ASCII string }
			Port     int
			Note     string
		}
	}
	if err := m.call(ctx, "ClientConfigsDomain", []any{domain}, &answer); err != nil {
		return nil, err
	}
	out := make([]MoxClientConfig, 0, len(answer.Entries))
	for _, e := range answer.Entries {
		out = append(out, MoxClientConfig{Protocol: e.Protocol, Host: e.Host.ASCII, Port: e.Port, Note: e.Note})
	}
	return out, nil
}

// SetDomainDisabled turns the domain off, so mox refuses mail to and from it,
// or on again.
func (m *Mox) SetDomainDisabled(ctx context.Context, domain string, disabled bool) error {
	return m.call(ctx, "DomainDisabledSave", []any{domain, disabled}, nil)
}

// Version returns mox's version, such as v0.0.15.
func (m *Mox) Version(ctx context.Context) (string, error) {
	var answer []string
	if err := m.call(ctx, "Version", nil, &answer); err != nil {
		return "", err
	}
	if len(answer) == 0 {
		return "", &ErrUnavailable{Err: errors.New("Version gave no version")}
	}
	// mox adds the Go release it was built with.
	version, _, _ := strings.Cut(answer[0], "-go")
	return version, nil
}

// MoxHoldRule holds new outgoing mail that matches it in the queue until it
// is released. An empty field matches anything.
type MoxHoldRule struct {
	ID int64
	// Account is the mox account sending.
	Account         string
	SenderDomain    string
	RecipientDomain string
}

// moxHoldRule is a hold rule as mox takes and gives it. mox fills in the
// parsed domains itself from the Str fields; the others are sent empty, as
// its own page does.
type moxHoldRule struct {
	ID                 int64
	Account            string
	SenderDomain       dnsDomain
	RecipientDomain    dnsDomain
	SenderDomainStr    string
	RecipientDomainStr string
}

func (r moxHoldRule) rule() MoxHoldRule {
	return MoxHoldRule{ID: r.ID, Account: r.Account, SenderDomain: r.SenderDomainStr, RecipientDomain: r.RecipientDomainStr}
}

// HoldRules lists the hold rules, in mox's order.
func (m *Mox) HoldRules(ctx context.Context) ([]MoxHoldRule, error) {
	var answer []moxHoldRule
	if err := m.call(ctx, "QueueHoldRuleList", nil, &answer); err != nil {
		return nil, err
	}
	out := make([]MoxHoldRule, 0, len(answer))
	for _, r := range answer {
		out = append(out, r.rule())
	}
	return out, nil
}

// HoldRuleAdd adds rule, whose ID is ignored, and returns it as saved. mox
// also holds the mail already queued that matches it.
func (m *Mox) HoldRuleAdd(ctx context.Context, rule MoxHoldRule) (MoxHoldRule, error) {
	var saved moxHoldRule
	add := moxHoldRule{Account: rule.Account, SenderDomainStr: rule.SenderDomain, RecipientDomainStr: rule.RecipientDomain}
	if err := m.call(ctx, "QueueHoldRuleAdd", []any{add}, &saved); err != nil {
		return MoxHoldRule{}, err
	}
	return saved.rule(), nil
}

// HoldRuleRemove removes the hold rule id, or returns ErrNotFound. The
// messages it held stay held.
func (m *Mox) HoldRuleRemove(ctx context.Context, id int64) error {
	return m.call(ctx, "QueueHoldRuleRemove", []any{id}, nil)
}
