package discovery

import (
	"context"
	"net"
	"sort"

	"github.com/eigenpost/webmail/backend/internal/config"
)

// DNS is what discovery asks of the resolver: SRV records (RFC 6186) and
// host addresses. *net.Resolver implements it.
type DNS interface {
	HostResolver
	LookupSRV(ctx context.Context, service, proto, name string) (string, []*net.SRV, error)
}

// srvService is one RFC 6186 service and the security it implies. RFC 8314
// prefers implicit TLS, so the TLS service of each pair comes first.
type srvService struct {
	name string
	mode config.TLSMode
}

var (
	imapServices = []srvService{{"imaps", config.TLS}, {"imap", config.StartTLS}}
	smtpServices = []srvService{{"submissions", config.TLS}, {"submission", config.StartTLS}}
)

// srvCandidates looks up services in order and returns their targets, each
// service's records ordered by RFC 2782 (priority, then weighted random).
// A single record with target "." means the service is not offered.
func srvCandidates(ctx context.Context, dns DNS, domain string, services []srvService, intn func(int) int) []candidate {
	var out []candidate
	for _, svc := range services {
		_, recs, err := dns.LookupSRV(ctx, svc.name, "tcp", domain)
		if err != nil || len(recs) == 0 {
			continue
		}
		if len(recs) == 1 && (recs[0].Target == "." || recs[0].Target == "") {
			continue
		}
		for _, r := range orderSRV(recs, intn) {
			host, ok := cleanHost(r.Target)
			if !ok || r.Port == 0 || len(out) >= maxCandidates {
				continue
			}
			out = append(out, candidate{
				endpoint: config.Endpoint{Host: host, Port: int(r.Port), TLS: svc.mode},
				username: config.UsernameEmail,
			})
		}
	}
	return out
}

// orderSRV orders records per RFC 2782: ascending priority; within one
// priority, repeatedly pick a record with probability proportional to its
// weight (zero-weight records get a small chance, and come first among
// equals as the RFC suggests). intn(n) returns a number in [0, n).
func orderSRV(recs []*net.SRV, intn func(int) int) []*net.SRV {
	sorted := append([]*net.SRV(nil), recs...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Priority < sorted[j].Priority })
	out := make([]*net.SRV, 0, len(sorted))
	for i := 0; i < len(sorted); {
		j := i
		for j < len(sorted) && sorted[j].Priority == sorted[i].Priority {
			j++
		}
		group := append([]*net.SRV(nil), sorted[i:j]...)
		sort.SliceStable(group, func(a, b int) bool { return group[a].Weight == 0 && group[b].Weight != 0 })
		for len(group) > 0 {
			total := 0
			for _, r := range group {
				total += int(r.Weight)
			}
			pick := 0
			if total > 0 {
				n := intn(total + 1)
				sum := 0
				for k, r := range group {
					sum += int(r.Weight)
					if sum >= n {
						pick = k
						break
					}
				}
			}
			out = append(out, group[pick])
			group = append(group[:pick], group[pick+1:]...)
		}
		i = j
	}
	return out
}
