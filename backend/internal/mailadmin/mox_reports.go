package mailadmin

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"
)

// The reports other servers send about mail from the server's domains, one
// by one: DMARC reports on how mail claiming a domain fared, TLS reports on
// connections to it.

// MoxReport is one received report, in brief.
type MoxReport struct {
	// ID is mox's number for it, which with Domain finds it again.
	ID       int64
	Domain   string
	Reporter string
	Start    time.Time
	End      time.Time
	// Passed and Failed count messages for a DMARC report, connections for
	// a TLS one.
	Passed int64
	Failed int64
}

// MoxDMARCReport is one DMARC report in full.
type MoxDMARCReport struct {
	Reporter string
	Start    time.Time
	End      time.Time
	Policy   MoxDMARCPolicy
	Rows     []MoxDMARCRow
}

// MoxDMARCPolicy is the domain's DMARC policy as the reporter found it
// published.
type MoxDMARCPolicy struct {
	Domain string
	// P and SP are the policy for the domain and its subdomains: none,
	// quarantine or reject; SP "" when unset.
	P   string
	SP  string
	Pct int
}

// MoxDMARCRow is what the reporter saw from one sending address.
type MoxDMARCRow struct {
	SourceIP string
	Count    int64
	// Disposition is what the reporter did with the mail: none, quarantine
	// or reject.
	Disposition string
	DKIM        []MoxDKIMResult
	SPF         []MoxSPFResult
}

// MoxDKIMResult is one DKIM signature's check; Result is the report's own word.
type MoxDKIMResult struct {
	Domain   string
	Selector string
	Result   string
}

// MoxSPFResult is one SPF check; Result is the report's own word.
type MoxSPFResult struct {
	Domain string
	Result string
}

// MoxTLSReport is one TLS report in full.
type MoxTLSReport struct {
	Reporter string
	Start    time.Time
	End      time.Time
	Policies []MoxTLSPolicy
}

// MoxTLSPolicy is the connections made under one policy of the domain.
type MoxTLSPolicy struct {
	// Type is the policy's kind: sts, tlsa or no-policy-found.
	Type string
	// Domain is the domain the policy is for.
	Domain    string
	Successes int64
	Failures  []MoxTLSFailure
}

// MoxTLSFailure is a kind of failed connection and how often it happened.
type MoxTLSFailure struct {
	// Type is the report's result type, such as certificate-expired.
	Type          string
	SendingMTA    string
	ReceivingHost string
	Count         int64
	// Reason is the reporter's failure code, or its free text when it gave
	// no code.
	Reason string
}

// moxDMARCReport is a DMARC report as mox stores it.
type moxDMARCReport struct {
	ID             int64
	Domain         string
	ReportMetadata struct {
		OrgName   string
		DateRange struct{ Begin, End int64 }
	}
	PolicyPublished struct {
		Domain          string
		Policy          string
		SubdomainPolicy string
		Percentage      int
	}
	Records []struct {
		Row struct {
			SourceIP        string
			Count           int64
			PolicyEvaluated struct{ Disposition, DKIM, SPF string }
		}
		AuthResults struct {
			DKIM []struct{ Domain, Selector, Result string }
			SPF  []struct{ Domain, Result string }
		}
	}
}

// counts is how many messages passed DMARC, through DKIM or SPF, and how many
// didn't.
func (r moxDMARCReport) counts() (passed, failed int64) {
	for _, record := range r.Records {
		if record.Row.PolicyEvaluated.DKIM == "pass" || record.Row.PolicyEvaluated.SPF == "pass" {
			passed += record.Row.Count
		} else {
			failed += record.Row.Count
		}
	}
	return passed, failed
}

// moxTLSReport is a TLS report as mox stores it.
type moxTLSReport struct {
	ID     int64
	Domain string
	Report struct {
		OrganizationName string
		DateRange        struct{ Start, End time.Time }
		Policies         []struct {
			Policy  struct{ Type, Domain string }
			Summary struct {
				TotalSuccessfulSessionCount int64
				TotalFailureSessionCount    int64
			}
			FailureDetails []struct {
				ResultType            string
				SendingMTAIP          string
				ReceivingMXHostname   string
				FailedSessionCount    int64
				AdditionalInformation string
				FailureReasonCode     string
			}
		}
	}
}

func (r moxTLSReport) counts() (succeeded, failed int64) {
	for _, p := range r.Report.Policies {
		succeeded += p.Summary.TotalSuccessfulSessionCount
		failed += p.Summary.TotalFailureSessionCount
	}
	return succeeded, failed
}

// newestFirst sorts reports by the end of the period they cover, the latest
// first, and by domain and number among equals, so the order holds between
// calls.
func newestFirst(reports []MoxReport) {
	slices.SortStableFunc(reports, func(a, b MoxReport) int {
		if c := b.End.Compare(a.End); c != 0 {
			return c
		}
		if c := strings.Compare(a.Domain, b.Domain); c != 0 {
			return c
		}
		return cmp.Compare(b.ID, a.ID)
	})
}

// DMARCReportList lists the DMARC reports received about domain ("" for
// every domain) for periods overlapping start to end, newest first.
func (m *Mox) DMARCReportList(ctx context.Context, domain string, start, end time.Time) ([]MoxReport, error) {
	var answer []moxDMARCReport
	if err := m.call(ctx, "DMARCReports", []any{start.UTC(), end.UTC(), domain}, &answer); err != nil {
		return nil, err
	}
	out := make([]MoxReport, 0, len(answer))
	for _, r := range answer {
		passed, failed := r.counts()
		out = append(out, MoxReport{
			ID: r.ID, Domain: r.Domain, Reporter: r.ReportMetadata.OrgName,
			Start: time.Unix(r.ReportMetadata.DateRange.Begin, 0).UTC(), End: time.Unix(r.ReportMetadata.DateRange.End, 0).UTC(),
			Passed: passed, Failed: failed,
		})
	}
	newestFirst(out)
	return out, nil
}

// DMARCReport returns the DMARC report id about domain, or ErrNotFound,
// also when the report is about another domain.
func (m *Mox) DMARCReport(ctx context.Context, domain string, id int64) (MoxDMARCReport, error) {
	var r moxDMARCReport
	if err := m.call(ctx, "DMARCReportID", []any{domain, id}, &r); err != nil {
		return MoxDMARCReport{}, err
	}
	out := MoxDMARCReport{
		Reporter: r.ReportMetadata.OrgName,
		Start:    time.Unix(r.ReportMetadata.DateRange.Begin, 0).UTC(),
		End:      time.Unix(r.ReportMetadata.DateRange.End, 0).UTC(),
		Policy: MoxDMARCPolicy{
			Domain: r.PolicyPublished.Domain, P: r.PolicyPublished.Policy, SP: r.PolicyPublished.SubdomainPolicy,
			Pct: r.PolicyPublished.Percentage,
		},
		Rows: make([]MoxDMARCRow, 0, len(r.Records)),
	}
	for _, record := range r.Records {
		row := MoxDMARCRow{
			SourceIP: record.Row.SourceIP, Count: record.Row.Count, Disposition: record.Row.PolicyEvaluated.Disposition,
			DKIM: make([]MoxDKIMResult, 0, len(record.AuthResults.DKIM)),
			SPF:  make([]MoxSPFResult, 0, len(record.AuthResults.SPF)),
		}
		for _, d := range record.AuthResults.DKIM {
			row.DKIM = append(row.DKIM, MoxDKIMResult{Domain: d.Domain, Selector: d.Selector, Result: d.Result})
		}
		for _, s := range record.AuthResults.SPF {
			row.SPF = append(row.SPF, MoxSPFResult{Domain: s.Domain, Result: s.Result})
		}
		out.Rows = append(out.Rows, row)
	}
	return out, nil
}

// TLSReportList lists the TLS reports received about domain ("" for every
// domain) for periods overlapping start to end, newest first.
func (m *Mox) TLSReportList(ctx context.Context, domain string, start, end time.Time) ([]MoxReport, error) {
	var answer []moxTLSReport
	if err := m.call(ctx, "TLSReports", []any{start.UTC(), end.UTC(), domain}, &answer); err != nil {
		return nil, err
	}
	out := make([]MoxReport, 0, len(answer))
	for _, r := range answer {
		succeeded, failed := r.counts()
		out = append(out, MoxReport{
			ID: r.ID, Domain: r.Domain, Reporter: r.Report.OrganizationName,
			Start: r.Report.DateRange.Start.UTC(), End: r.Report.DateRange.End.UTC(),
			Passed: succeeded, Failed: failed,
		})
	}
	newestFirst(out)
	return out, nil
}

// TLSReport returns the TLS report id about domain, or ErrNotFound, also
// when the report is about another domain.
func (m *Mox) TLSReport(ctx context.Context, domain string, id int64) (MoxTLSReport, error) {
	var r moxTLSReport
	if err := m.call(ctx, "TLSReportID", []any{domain, id}, &r); err != nil {
		return MoxTLSReport{}, err
	}
	out := MoxTLSReport{
		Reporter: r.Report.OrganizationName, Start: r.Report.DateRange.Start.UTC(), End: r.Report.DateRange.End.UTC(),
		Policies: make([]MoxTLSPolicy, 0, len(r.Report.Policies)),
	}
	for _, p := range r.Report.Policies {
		policy := MoxTLSPolicy{
			Type: p.Policy.Type, Domain: p.Policy.Domain, Successes: p.Summary.TotalSuccessfulSessionCount,
			Failures: make([]MoxTLSFailure, 0, len(p.FailureDetails)),
		}
		for _, f := range p.FailureDetails {
			reason := f.FailureReasonCode
			if reason == "" {
				reason = f.AdditionalInformation
			}
			policy.Failures = append(policy.Failures, MoxTLSFailure{
				Type: f.ResultType, SendingMTA: f.SendingMTAIP, ReceivingHost: f.ReceivingMXHostname,
				Count: f.FailedSessionCount, Reason: reason,
			})
		}
		out.Policies = append(out.Policies, policy)
	}
	return out, nil
}
