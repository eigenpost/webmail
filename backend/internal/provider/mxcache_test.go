package provider

import (
	"context"
	"net"
	"sync"
	"testing"
	"time"
)

// scriptedMX answers from a table, fails the names in fail, and counts the
// questions per name.
type scriptedMX struct {
	mu      sync.Mutex
	records map[string][]*net.MX
	fail    map[string]bool
	asked   map[string]int
}

func (s *scriptedMX) LookupMX(ctx context.Context, name string) ([]*net.MX, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.asked[name]++
	if err := ctx.Err(); err != nil {
		return nil, &net.DNSError{Err: err.Error(), Name: name, IsTimeout: true}
	}
	if s.fail[name] {
		return nil, &net.DNSError{Err: "server misbehaving", Name: name, IsTemporary: true}
	}
	if r, ok := s.records[name]; ok {
		return r, nil
	}
	return nil, &net.DNSError{Err: "no such host", Name: name, IsNotFound: true}
}

func TestMXCache(t *testing.T) {
	dns := &scriptedMX{
		records: map[string][]*net.MX{"example.org": {{Host: "aspmx.l.google.com.", Pref: 1}}},
		fail:    map[string]bool{"example.net": true},
		asked:   map[string]int{},
	}
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	c := NewMXCache(dns)
	c.now = func() time.Time { return now }
	ctx := context.Background()
	for range 3 {
		if r, err := c.LookupMX(ctx, "example.org"); err != nil || len(r) != 1 {
			t.Fatalf("example.org: %v %v", r, err)
		}
		if _, err := c.LookupMX(ctx, "example.com"); err == nil {
			t.Fatal("example.com answered")
		}
		if _, err := c.LookupMX(ctx, "example.net"); err == nil {
			t.Fatal("example.net answered")
		}
	}
	if dns.asked["example.org"] != 1 || dns.asked["example.com"] != 1 || dns.asked["example.net"] != 1 {
		t.Errorf("asked %v, want each once", dns.asked)
	}

	// A failure is kept a minute, an answer and "no such domain" an hour.
	now = now.Add(2 * time.Minute)
	for name, ok := range map[string]bool{"example.org": true, "example.com": false, "example.net": false} {
		if _, err := c.LookupMX(ctx, name); (err == nil) != ok {
			t.Errorf("%s after two minutes: %v", name, err)
		}
	}
	if dns.asked["example.org"] != 1 || dns.asked["example.com"] != 1 || dns.asked["example.net"] != 2 {
		t.Errorf("after two minutes asked %v", dns.asked)
	}
	now = now.Add(2 * time.Hour)
	if _, err := c.LookupMX(ctx, "example.org"); err != nil || dns.asked["example.org"] != 2 {
		t.Errorf("after the hour: %v, asked %d", err, dns.asked["example.org"])
	}

	// A lookup the caller cut short isn't kept.
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := c.LookupMX(cancelled, "example.edu"); err == nil {
		t.Fatal("cancelled lookup answered")
	}
	if _, err := c.LookupMX(ctx, "example.edu"); err == nil || dns.asked["example.edu"] != 2 {
		t.Errorf("after a cancelled lookup: %v, asked %d", err, dns.asked["example.edu"])
	}
}
