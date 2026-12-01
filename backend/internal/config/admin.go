package config

import (
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strings"
)

type rawAdmin struct {
	Hosts []yString `yaml:"hosts"`
}

// buildAdmin reads the admin app's hosts: bare host names on any domain,
// lower-cased, without a trailing dot or repeats, or IP addresses. None means
// no admin app.
func buildAdmin(r *rawAdmin) ([]string, error) {
	if r == nil {
		return nil, nil
	}
	var out []string
	for i, h := range r.Hosts {
		host, ok := adminHost(h.val, "/:@ \t")
		if !ok {
			return nil, fieldErr(fmt.Sprintf("admin.hosts[%d]", i), h.line, "%q must be a host name such as admin.example.com or an IP address", h.val)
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
	if ip, ok := hostIP(h); ok {
		return slices.Contains(hosts, ip.String())
	}
	return slices.Contains(hosts, normalHost(h))
}

// adminHost checks one admin app host: a host name, lower-cased and without
// its trailing dot, with none of refused in it, or an IP address in its
// shortest form, so a request's Host header compares equal however the
// address is written.
func adminHost(raw, refused string) (string, bool) {
	if ip, ok := hostIP(strings.TrimSpace(raw)); ok {
		return ip.String(), true
	}
	host := normalHost(raw)
	if host == "" || strings.ContainsAny(host, refused) || strings.ContainsAny(host, "[]") || strings.HasPrefix(host, ".") || strings.Contains(host, "..") {
		return "", false
	}
	return host, true
}

// hostIP reads a host that is an IP address, an IPv6 one with or without its
// brackets. An address with a zone names one machine's interface, never a
// host others reach, so it isn't one.
func hostIP(host string) (netip.Addr, bool) {
	if inner, ok := strings.CutPrefix(host, "["); ok {
		host, ok = strings.CutSuffix(inner, "]")
		if !ok {
			return netip.Addr{}, false
		}
	}
	ip, err := netip.ParseAddr(host)
	if err != nil || ip.Zone() != "" {
		return netip.Addr{}, false
	}
	return ip.Unmap(), true
}

// IsIPHost reports whether an admin app host is an IP address rather than a
// name.
func IsIPHost(host string) bool {
	_, ok := hostIP(host)
	return ok
}
