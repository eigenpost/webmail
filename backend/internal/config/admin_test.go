package config

import (
	"reflect"
	"strings"
	"testing"
)

// The contract's vectors: which app a host gets.
func TestAdminHosts(t *testing.T) {
	c, err := Parse([]byte(`admin: {hosts: ["Admin.Example.com.", "manage.example.org", "admin.example.com"]}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := c.AdminHosts(); !reflect.DeepEqual(got, []string{"admin.example.com", "manage.example.org"}) {
		t.Errorf("AdminHosts() = %v", got)
	}
	for host, want := range map[string]bool{
		"admin.example.com":      true,
		"ADMIN.example.com":      true,
		"admin.example.com:8080": true,
		"mail.example.com":       false,
		"example.com":            false,
		"manage.example.org":     true,
		"admin.example.org":      false,
		"":                       false,
	} {
		if got := c.IsAdminHost(host); got != want {
			t.Errorf("IsAdminHost(%q) = %v, want %v", host, got, want)
		}
	}
}

func TestAdminHostsAbsentOrEmpty(t *testing.T) {
	for _, yaml := range []string{"", "admin: {hosts: []}"} {
		c, err := Parse([]byte(yaml))
		if err != nil {
			t.Fatal(err)
		}
		if len(c.AdminHosts()) != 0 || c.IsAdminHost("admin.example.com") || c.IsAdminHost("") {
			t.Errorf("%q: an admin app without hosts", yaml)
		}
	}
	var nilConfig *Config
	if nilConfig.IsAdminHost("admin.example.com") {
		t.Error("a nil config has an admin host")
	}
}

func TestAdminHostsInvalid(t *testing.T) {
	for _, host := range []string{"", "https://admin.example.com", "admin.example.com:8080", "admin example.com", "alice@example.com", ".example.com", "admin..example.com"} {
		_, err := Parse([]byte(`admin: {hosts: ["` + host + `"]}`))
		if err == nil || !strings.Contains(err.Error(), "admin.hosts[0]") {
			t.Errorf("%q: %v, want an error naming admin.hosts[0]", host, err)
		}
	}
	if _, err := Parse([]byte("admin: {host: admin.example.com}")); err == nil {
		t.Error("the old single host key was accepted")
	}
}

// An admin host may be an IP address, matched however a request writes it.
func TestAdminHostsIPAddresses(t *testing.T) {
	c, err := Parse([]byte(`admin: {hosts: ["192.0.2.10", "[2001:DB8:0::5]", "::ffff:192.0.2.20", "admin.example.com"]}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := c.AdminHosts(); !reflect.DeepEqual(got, []string{"192.0.2.10", "2001:db8::5", "192.0.2.20", "admin.example.com"}) {
		t.Errorf("AdminHosts() = %v", got)
	}
	for host, want := range map[string]bool{
		"192.0.2.10":             true,
		"192.0.2.10:8080":        true,
		"192.0.2.11":             false,
		"[2001:db8::5]":          true,
		"[2001:db8:0:0::5]:443":  true,
		"2001:db8::5":            true,
		"[2001:db8::6]":          false,
		"192.0.2.20":             true,
		"[2001:db8::5":           false,
		"[fe80::1%eth0]":         false,
		"admin.example.com:8443": true,
	} {
		if got := c.IsAdminHost(host); got != want {
			t.Errorf("IsAdminHost(%q) = %v, want %v", host, got, want)
		}
	}
	for _, host := range []string{"192.0.2.10:8080", "fe80::1%eth0", "[192.0.2.10]x"} {
		if _, err := Parse([]byte(`admin: {hosts: ["` + host + `"]}`)); err == nil {
			t.Errorf("%q was accepted", host)
		}
	}
	if !IsIPHost("2001:db8::5") || !IsIPHost("192.0.2.10") || IsIPHost("admin.example.com") {
		t.Error("IsIPHost tells addresses from names wrongly")
	}
}
