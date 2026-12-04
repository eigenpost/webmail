package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/imapio/webmail/backend/internal/mailadmin"
)

// The reports other servers send about mail from the bundled server's
// domains, one by one, and where each domain asks for them.

// reportKinds are the kinds of report the routes take, as the path names
// them.
const (
	reportDMARC = "dmarc"
	reportTLS   = "tls"
)

// reportListDays is how far back a report list looks when not asked, and
// the most it looks.
const (
	reportListDays    = 30
	reportListMaxDays = 90
)

type reportJSON struct {
	ID       string `json:"id"`
	Domain   string `json:"domain"`
	Reporter string `json:"reporter"`
	Start    string `json:"start"`
	End      string `json:"end"`
	Passed   int64  `json:"passed"`
	Failed   int64  `json:"failed"`
}

// listReports lists the DMARC or TLS reports received about the domain (all
// domains when none is asked for) in the last days, newest first.
func (h *mailAdminHandlers) listReports(w http.ResponseWriter, r *http.Request, _ string) {
	kind := r.PathValue("kind")
	if kind != reportDMARC && kind != reportTLS {
		writeMailAdminError(w, r, mailadmin.ErrNotFound)
		return
	}
	n, ok := days(w, r, reportListDays, reportListMaxDays)
	if !ok {
		return
	}
	domain := normalDomain(r.URL.Query().Get("domain"))
	end := h.now()
	start := end.AddDate(0, 0, -n)
	var reports []mailadmin.MoxReport
	var err error
	if kind == reportDMARC {
		reports, err = h.Server.DMARCReportList(r.Context(), domain, start, end)
	} else {
		reports, err = h.Server.TLSReportList(r.Context(), domain, start, end)
	}
	if err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	out := make([]reportJSON, 0, len(reports))
	for _, rep := range reports {
		out = append(out, reportJSON{
			ID: strconv.FormatInt(rep.ID, 10), Domain: rep.Domain, Reporter: rep.Reporter,
			Start: rfc3339(rep.Start), End: rfc3339(rep.End), Passed: rep.Passed, Failed: rep.Failed,
		})
	}
	writeJSON(w, http.StatusOK, out)
}

type dmarcReportJSON struct {
	Reporter string          `json:"reporter"`
	Start    string          `json:"start"`
	End      string          `json:"end"`
	Policy   dmarcPolicyJSON `json:"policy"`
	Rows     []dmarcRowJSON  `json:"rows"`
}

type dmarcPolicyJSON struct {
	Domain string `json:"domain"`
	P      string `json:"p"`
	SP     string `json:"sp"`
	Pct    int    `json:"pct"`
}

type dmarcRowJSON struct {
	SourceIP    string           `json:"sourceIp"`
	Count       int64            `json:"count"`
	Disposition string           `json:"disposition"`
	DKIM        []dkimResultJSON `json:"dkim"`
	SPF         []spfResultJSON  `json:"spf"`
}

type dkimResultJSON struct {
	Domain   string `json:"domain"`
	Selector string `json:"selector"`
	Result   string `json:"result"`
}

type spfResultJSON struct {
	Domain string `json:"domain"`
	Result string `json:"result"`
}

type tlsReportJSON struct {
	Reporter string          `json:"reporter"`
	Start    string          `json:"start"`
	End      string          `json:"end"`
	Policies []tlsPolicyJSON `json:"policies"`
}

type tlsPolicyJSON struct {
	// Policy is the policy's kind: sts, tlsa or no-policy-found.
	Policy    string           `json:"policy"`
	Successes int64            `json:"successes"`
	Failures  []tlsFailureJSON `json:"failures"`
}

type tlsFailureJSON struct {
	Type          string `json:"type"`
	SendingMTA    string `json:"sendingMta"`
	ReceivingHost string `json:"receivingHost"`
	Count         int64  `json:"count"`
	Reason        string `json:"reason"`
}

// getReport answers one DMARC or TLS report about the domain. A report about
// another domain is not found, so a path can't reach past its domain.
func (h *mailAdminHandlers) getReport(w http.ResponseWriter, r *http.Request, _ string) {
	kind := r.PathValue("kind")
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if (kind != reportDMARC && kind != reportTLS) || err != nil || id <= 0 {
		writeMailAdminError(w, r, mailadmin.ErrNotFound)
		return
	}
	domain := normalDomain(r.PathValue("domain"))
	if kind == reportDMARC {
		rep, err := h.Server.DMARCReport(r.Context(), domain, id)
		if err != nil {
			writeMailAdminError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, dmarcReportOut(rep))
		return
	}
	rep, err := h.Server.TLSReport(r.Context(), domain, id)
	if err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, tlsReportOut(rep))
}

func dmarcReportOut(rep mailadmin.MoxDMARCReport) dmarcReportJSON {
	out := dmarcReportJSON{
		Reporter: rep.Reporter, Start: rfc3339(rep.Start), End: rfc3339(rep.End),
		Policy: dmarcPolicyJSON{Domain: rep.Policy.Domain, P: rep.Policy.P, SP: rep.Policy.SP, Pct: rep.Policy.Pct},
		Rows:   make([]dmarcRowJSON, 0, len(rep.Rows)),
	}
	for _, row := range rep.Rows {
		o := dmarcRowJSON{
			SourceIP: row.SourceIP, Count: row.Count, Disposition: row.Disposition,
			DKIM: make([]dkimResultJSON, 0, len(row.DKIM)), SPF: make([]spfResultJSON, 0, len(row.SPF)),
		}
		for _, d := range row.DKIM {
			o.DKIM = append(o.DKIM, dkimResultJSON{Domain: d.Domain, Selector: d.Selector, Result: d.Result})
		}
		for _, s := range row.SPF {
			o.SPF = append(o.SPF, spfResultJSON{Domain: s.Domain, Result: s.Result})
		}
		out.Rows = append(out.Rows, o)
	}
	return out
}

func tlsReportOut(rep mailadmin.MoxTLSReport) tlsReportJSON {
	out := tlsReportJSON{
		Reporter: rep.Reporter, Start: rfc3339(rep.Start), End: rfc3339(rep.End),
		Policies: make([]tlsPolicyJSON, 0, len(rep.Policies)),
	}
	for _, p := range rep.Policies {
		o := tlsPolicyJSON{Policy: p.Type, Successes: p.Successes, Failures: make([]tlsFailureJSON, 0, len(p.Failures))}
		for _, f := range p.Failures {
			o.Failures = append(o.Failures, tlsFailureJSON{
				Type: f.Type, SendingMTA: f.SendingMTA, ReceivingHost: f.ReceivingHost, Count: f.Count, Reason: f.Reason,
			})
		}
		out.Policies = append(out.Policies, o)
	}
	return out
}

// reportAddressJSON is where one kind of report goes: the address that
// receives them and the mailbox that keeps them, both "" when the domain asks
// for none.
type reportAddressJSON struct {
	Address string `json:"address"`
	Mailbox string `json:"mailbox"`
}

// Report folders are where mox's own setup files each kind, used when a
// domain had no report address before.
const (
	dmarcReportFolder = "DMARC"
	tlsReportFolder   = "TLSRPT"
)

func (h *mailAdminHandlers) getReportAddresses(w http.ResponseWriter, r *http.Request, _ string) {
	ctx := r.Context()
	domain := normalDomain(r.PathValue("domain"))
	conf, err := h.Server.DomainConfig(ctx, domain)
	if err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	dmarc, err := h.reportAddressOut(ctx, domain, conf.DMARCReports)
	if err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	tls, err := h.reportAddressOut(ctx, domain, conf.TLSReports)
	if err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]reportAddressJSON{reportDMARC: dmarc, reportTLS: tls})
}

// reportAddressOut shows a report address as the contract does: the full
// address, and the mailbox by its address rather than mox's account name.
func (h *mailAdminHandlers) reportAddressOut(ctx context.Context, domain string, to *mailadmin.MoxReportAddress) (reportAddressJSON, error) {
	if to == nil || to.Localpart == "" {
		return reportAddressJSON{}, nil
	}
	at := to.Domain
	if at == "" {
		at = domain
	}
	mailbox, err := h.mailboxAddress(ctx, to.Account)
	if err != nil {
		return reportAddressJSON{}, err
	}
	return reportAddressJSON{Address: strings.ToLower(to.Localpart + "@" + at), Mailbox: mailbox}, nil
}

// mailboxAddress is the address an account is known by. The dashboard names
// accounts by their address; one made outside it, such as at install, is
// shown by its first address.
func (h *mailAdminHandlers) mailboxAddress(ctx context.Context, account string) (string, error) {
	if strings.Contains(account, "@") {
		return account, nil
	}
	a, err := h.Server.Account(ctx, account)
	if err != nil {
		return "", err
	}
	for _, address := range a.Addresses {
		// A catch-all destination is "@domain", not an address to show.
		if !strings.HasPrefix(address, "@") {
			return address, nil
		}
	}
	return account, nil
}

// setReportAddresses sets where the domain's DMARC and TLS reports go. Both
// are checked before either is saved, so a refused body changes nothing.
func (h *mailAdminHandlers) setReportAddresses(w http.ResponseWriter, r *http.Request, adminID string) {
	var body struct {
		DMARC *reportAddressJSON `json:"dmarc"`
		TLS   *reportAddressJSON `json:"tls"`
	}
	if !decodeJSON(w, r, &body, invalidRequestBody) {
		return
	}
	if body.DMARC == nil {
		writeInvalid(w, reportDMARC, "dmarc is required")
		return
	}
	if body.TLS == nil {
		writeInvalid(w, reportTLS, "tls is required")
		return
	}
	ctx := r.Context()
	domain := normalDomain(r.PathValue("domain"))
	conf, err := h.Server.DomainConfig(ctx, domain)
	if err != nil {
		writeMailAdminError(w, r, err)
		return
	}
	type change struct {
		kind    string
		current *mailadmin.MoxReportAddress
		next    mailadmin.MoxReportAddress
		set     func(context.Context, string, mailadmin.MoxReportAddress) error
	}
	changes := []change{
		{kind: reportDMARC, current: conf.DMARCReports, set: h.Server.SetDMARCReportAddress},
		{kind: reportTLS, current: conf.TLSReports, set: h.Server.SetTLSReportAddress},
	}
	wanted := map[string]reportAddressJSON{reportDMARC: *body.DMARC, reportTLS: *body.TLS}
	for i := range changes {
		c := &changes[i]
		folder := dmarcReportFolder
		if c.kind == reportTLS {
			folder = tlsReportFolder
		}
		// A domain that already files reports keeps its folder.
		if c.current != nil && c.current.Mailbox != "" {
			folder = c.current.Mailbox
		}
		next, field, message, err := h.reportAddressIn(ctx, domain, wanted[c.kind], folder)
		if err != nil {
			writeMailAdminError(w, r, err)
			return
		}
		if field != "" {
			writeInvalid(w, c.kind+"."+field, message)
			return
		}
		c.next = next
	}
	changed := false
	for _, c := range changes {
		if sameReportAddress(c.current, c.next, domain) {
			continue
		}
		if err := c.set(ctx, domain, c.next); err != nil {
			var rejected *mailadmin.ErrRejected
			if errors.As(err, &rejected) {
				// The mailbox was found just now, so mox objects to the
				// address, such as one already in use.
				writeInvalid(w, c.kind+".address", rejected.Reason)
				return
			}
			writeMailAdminError(w, r, err)
			return
		}
		changed = true
	}
	if changed {
		audit(r, h.Activity, adminID, "domain.report_addresses", domain,
			"dmarc", strings.ToLower(strings.TrimSpace(body.DMARC.Address)), "tls", strings.ToLower(strings.TrimSpace(body.TLS.Address)))
	}
	w.WriteHeader(http.StatusNoContent)
}

// reportAddressIn turns one kind's body into mox's report address. A refused
// body names the field ("address" or "mailbox") and why; err is the mail
// server's failure.
func (h *mailAdminHandlers) reportAddressIn(ctx context.Context, domain string, in reportAddressJSON, folder string) (out mailadmin.MoxReportAddress, field, message string, err error) {
	address, mailbox := strings.TrimSpace(in.Address), strings.TrimSpace(in.Mailbox)
	if address == "" && mailbox == "" {
		return mailadmin.MoxReportAddress{}, "", "", nil
	}
	localpart, at, ok := splitAddress(address)
	if !ok {
		return out, "address", "Not an address.", nil
	}
	if at != domain {
		return out, "address", "The address must be on " + domain + ".", nil
	}
	if mailbox == "" {
		return out, "mailbox", "A mailbox is required.", nil
	}
	account, err := h.reportAccount(ctx, mailbox)
	if errors.Is(err, mailadmin.ErrNotFound) {
		return out, "mailbox", "No mailbox has that address.", nil
	}
	if err != nil {
		return out, "", "", err
	}
	return mailadmin.MoxReportAddress{Localpart: localpart, Account: account, Mailbox: folder}, "", "", nil
}

// reportAccount returns the account of the mailbox address delivers to, or
// mailadmin.ErrNotFound. Unlike accountOf it takes a domain's postmaster,
// which is where mox sends a new domain's reports.
func (h *mailAdminHandlers) reportAccount(ctx context.Context, address string) (string, error) {
	localPart, domain, ok := splitAddress(address)
	if !ok {
		return "", mailadmin.ErrNotFound
	}
	localparts, _, err := h.Server.DomainLocalparts(ctx, domain)
	if err != nil {
		return "", err
	}
	for lp, account := range localparts {
		if lp != "" && strings.EqualFold(lp, localPart) {
			return account, nil
		}
	}
	return "", mailadmin.ErrNotFound
}

// sameReportAddress reports whether saving next would change nothing, so an
// unchanged form isn't written to mox's configuration or the activity log.
func sameReportAddress(current *mailadmin.MoxReportAddress, next mailadmin.MoxReportAddress, domain string) bool {
	if current == nil || current.Localpart == "" {
		return next.Localpart == ""
	}
	currentDomain := current.Domain
	if strings.EqualFold(currentDomain, domain) {
		currentDomain = ""
	}
	return strings.EqualFold(current.Localpart, next.Localpart) && currentDomain == next.Domain &&
		current.Account == next.Account && current.Mailbox == next.Mailbox
}
