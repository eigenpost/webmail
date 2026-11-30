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
