package external

import (
	"context"
	"slices"
	"strings"
	"sync"

	"github.com/imapio/webmail/backend/internal/config"
)

// listLookups is how many MX lookups ListsRuleOut runs at once.
const listLookups = 8

// ListsRuleOut reports, of services, those whose every address the sign-in
// lists refuse, and those whose every address the add-account lists refuse:
// a list ruling a service out leaves its rule nothing to decide. MX is asked
// only for the distinct domains of allow lists that could rule a service
// out, and only when Google or Microsoft is among services; all lookups
// together take at most mxTimeout, and a failed one counts as no service.
func (p Policy) ListsRuleOut(ctx context.Context, services []string) (signIn, addAccount map[string]bool) {
	lists := []listShape{readList(p.Config.SignIn()), readList(p.Config.AddAccount())}
	var domains []string
	for _, l := range lists {
		for _, d := range l.domains {
			if !slices.Contains(domains, d) {
				domains = append(domains, d)
			}
		}
	}
	byMX := slices.Contains(services, Google) || slices.Contains(services, Microsoft)
	of := p.domainServices(ctx, domains, byMX)
	signIn, addAccount = map[string]bool{}, map[string]bool{}
	for _, s := range services {
		signIn[s] = lists[0].rulesOut(s, of)
		addAccount[s] = lists[1].rulesOut(s, of)
	}
	return signIn, addAccount
}

// domainServices is the service each of domains belongs to, "" for none.
func (p Policy) domainServices(ctx context.Context, domains []string, byMX bool) map[string]string {
	out := make(map[string]string, len(domains))
	if len(domains) == 0 {
		return out
	}
	ctx, cancel := context.WithTimeout(ctx, mxTimeout)
	defer cancel()
	var (
		mu  sync.Mutex
		wg  sync.WaitGroup
		sem = make(chan struct{}, listLookups)
	)
	for _, d := range domains {
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			name := p.domainService(ctx, d, func() bool { return byMX })
			mu.Lock()
			out[d] = name
			mu.Unlock()
		})
	}
	wg.Wait()
	return out
}

// listShape is what an access list says about whole services.
type listShape struct {
	// refusesAll: a block entry matches every address.
	refusesAll bool
	// narrow: the allow list is not empty and names only plain domains and
	// addresses, whose domains are domains.
	narrow  bool
	domains []string
}

func readList(l config.AccessList) listShape {
	for _, b := range l.Block() {
		local, domain, ok := strings.Cut(b, "@")
		if !ok {
			local, domain = "*", b
		}
		if strings.Trim(local, "*") == "" && strings.Trim(domain, "*") == "" {
			return listShape{refusesAll: true}
		}
	}
	allow := l.Allow()
	if len(allow) == 0 {
		return listShape{}
	}
	shape := listShape{narrow: true}
	for _, a := range allow {
		if strings.Contains(a, "*") {
			return listShape{}
		}
		domain := a
		if _, d, ok := strings.Cut(a, "@"); ok {
			domain = d
		}
		domain = strings.TrimSuffix(domain, ".")
		if !slices.Contains(shape.domains, domain) {
			shape.domains = append(shape.domains, domain)
		}
	}
	return shape
}

// rulesOut reports whether the list admits none of service's addresses,
// given the service each of its domains belongs to.
func (l listShape) rulesOut(service string, of map[string]string) bool {
	if l.refusesAll {
		return true
	}
	if !l.narrow {
		return false
	}
	for _, d := range l.domains {
		if of[d] == service {
			return false
		}
	}
	return true
}
