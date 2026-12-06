package discovery

import (
	"context"
	"net"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/config"
)

func targets(recs []*net.SRV) []string {
	out := make([]string, len(recs))
	for i, r := range recs {
		out[i] = r.Target
	}
	return out
}

func TestOrderSRV(t *testing.T) {
	cases := []struct {
		name string
		recs []*net.SRV
		// intn always returns this value (clamped to n-1).
		pick int
		want []string
	}{
		{
			name: "priority ascending",
			recs: []*net.SRV{{Target: "c", Priority: 30}, {Target: "a", Priority: 10}, {Target: "b", Priority: 20}},
			want: []string{"a", "b", "c"},
		},
		{
			name: "low draw takes the zero weight first",
			recs: []*net.SRV{{Target: "heavy", Priority: 10, Weight: 60}, {Target: "zero", Priority: 10, Weight: 0}},
			pick: 0,
			want: []string{"zero", "heavy"},
		},
		{
			name: "high draw takes the heavy record",
			recs: []*net.SRV{{Target: "light", Priority: 10, Weight: 10}, {Target: "heavy", Priority: 10, Weight: 90}},
			pick: 1 << 20,
			want: []string{"heavy", "light"},
		},
		{
			name: "draw inside the first weight",
			recs: []*net.SRV{{Target: "light", Priority: 10, Weight: 10}, {Target: "heavy", Priority: 10, Weight: 90}},
			pick: 5,
			want: []string{"light", "heavy"},
		},
		{
			name: "weights never cross priorities",
			recs: []*net.SRV{{Target: "backup", Priority: 20, Weight: 1000}, {Target: "main", Priority: 10, Weight: 1}},
			pick: 1 << 20,
			want: []string{"main", "backup"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			intn := func(n int) int { return min(tc.pick, n-1) }
			got := targets(orderSRV(tc.recs, intn))
			if len(got) != len(tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("got %v, want %v", got, tc.want)
				}
			}
		})
	}
}

func TestSRVCandidates(t *testing.T) {
	dns := newFakeDNS()
	dns.srv["_imaps._tcp.example.com"] = []*net.SRV{
		{Target: "imap-b.example.com.", Port: 993, Priority: 20},
		{Target: "imap-a.example.com.", Port: 993, Priority: 10},
	}
	dns.srv["_imap._tcp.example.com"] = []*net.SRV{{Target: "imap-c.example.com.", Port: 143, Priority: 0}}
	dns.srv["_submissions._tcp.example.com"] = []*net.SRV{{Target: ".", Port: 0}}
	dns.srv["_submission._tcp.example.com"] = []*net.SRV{
		{Target: "smtp.example.com.", Port: 587, Priority: 10},
		{Target: "bad host.example.com.", Port: 587, Priority: 10},
		{Target: "smtp2.example.com.", Port: 0, Priority: 10},
	}
	first := func(n int) int { return 0 }

	imapC := srvCandidates(context.Background(), dns, "example.com", imapServices, first)
	wantIMAP := []candidate{
		{endpoint: ep("imap-a.example.com", 993, config.TLS), username: config.UsernameEmail},
		{endpoint: ep("imap-b.example.com", 993, config.TLS), username: config.UsernameEmail},
		{endpoint: ep("imap-c.example.com", 143, config.StartTLS), username: config.UsernameEmail},
	}
	if !equalCands(imapC, wantIMAP) {
		t.Errorf("imap = %+v, want %+v", imapC, wantIMAP)
	}

	// "_submissions" says "." (not offered), so only "_submission" counts;
	// an invalid target and a zero port are skipped.
	smtpC := srvCandidates(context.Background(), dns, "example.com", smtpServices, first)
	wantSMTP := []candidate{{endpoint: ep("smtp.example.com", 587, config.StartTLS), username: config.UsernameEmail}}
	if !equalCands(smtpC, wantSMTP) {
		t.Errorf("smtp = %+v, want %+v", smtpC, wantSMTP)
	}
}

func TestSRVCandidatesCapped(t *testing.T) {
	dns := newFakeDNS()
	var recs []*net.SRV
	for range 50 {
		recs = append(recs, &net.SRV{Target: "imap.example.com.", Port: 993})
	}
	dns.srv["_imaps._tcp.example.com"] = recs
	got := srvCandidates(context.Background(), dns, "example.com", imapServices, func(int) int { return 0 })
	if len(got) != maxCandidates {
		t.Fatalf("got %d candidates, want %d", len(got), maxCandidates)
	}
}
