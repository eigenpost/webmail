package config

import (
	"fmt"
	"net"
	"slices"
	"strings"
)

type rawAdmin struct {
	Hosts []yString `yaml:"hosts"`
}

// buildAdmin reads the admin app's hosts: bare host names on any domain,
// lower-cased, without a trailing dot or repeats. None means no admin app.
func buildAdmin(r *rawAdmin) ([]string, error) {
	if r == nil {
		return nil, nil
	}
	var out []string
	for i, h := range r.Hosts {
		host := normalHost(h.val)
		if host == "" || strings.ContainsAny(host, "/:@ \t") || strings.HasPrefix(host, ".") || strings.Contains(host, "..") {
			return nil, fieldErr(fmt.Sprintf("admin.hosts[%d]", i), h.line, "%q must be a host name such as admin.example.com", h.val)
		}
		if !slices.Contains(out, host) {
			out = append(out, host)
		}
	}
	return out, nil
}

// AdminHosts returns the admin app's hosts, none when there is no admin app.
func (c *Config) AdminHosts() []string {
	if c == nil {
		return nil
	}
	if o := c.overrides(); o.AdminHosts != nil {
		return slices.Clone(*o.AdminHosts)
	}
	return slices.Clone(c.adminHosts)
}

// IsAdminHost reports whether a request's host (its Host header, which may
// carry a port) is one of the admin app's, ignoring case and port.
func (c *Config) IsAdminHost(host string) bool {
	hosts := c.AdminHosts()
	if len(hosts) == 0 {
		return false
	}
	h := strings.TrimSpace(host)
	if name, _, err := net.SplitHostPort(h); err == nil {
		h = name
	}
	return slices.Contains(hosts, normalHost(h))
}
