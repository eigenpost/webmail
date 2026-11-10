package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAccentPairs(t *testing.T) {
	tests := []struct {
		accent, foreground string
		light, dark        bool
	}{
		{"#0a66c2", "#ffffff", true, true},
		{"#001f3f", "#ffffff", true, false},
		{"#ffd500", "#000000", false, true},
		{"#000000", "#ffffff", true, false},
	}
	for _, tt := range tests {
		t.Run(tt.accent, func(t *testing.T) {
			light, dark := accentPair(tt.accent, lightPage), accentPair(tt.accent, darkPage)
			if (light != nil) != tt.light || (dark != nil) != tt.dark {
				t.Fatalf("light %v dark %v, want %v and %v", light, dark, tt.light, tt.dark)
			}
			pair := light
			if pair == nil {
				pair = dark
			}
			if pair.Foreground != tt.foreground {
				t.Errorf("foreground = %s, want %s", pair.Foreground, tt.foreground)
			}
			if got := contrast(pair.Brand, pair.Foreground); got < 4.5 {
				t.Errorf("text contrast = %.2f, want at least 4.5", got)
			}
		})
	}
}

func brandConfig(brand string) string {
	return `
servers:
  - domains: ["example.org"]
    webmail: "https://mail.example.org"
    imap: {host: imap.example.org, port: 993, tls: tls}
    smtp: {host: smtp.example.org, port: 465, tls: tls}
` + brand
}

func TestBrandLookups(t *testing.T) {
	cfg, err := Parse([]byte(brandConfig(`    brand: {name: "Example Co", accent: "#0A66C2"}`)))
	if err != nil {
		t.Fatal(err)
	}
	if b := cfg.BrandFor("example.org"); b == nil || b.Name != "Example Co" || b.Light.Brand != "#0a66c2" {
		t.Fatalf("BrandFor = %+v", b)
	}
	if b := cfg.BrandFor("example.net"); b != nil {
		t.Errorf("BrandFor of another domain = %+v", b)
	}
	if b := cfg.BrandForHost("MAIL.example.org"); b == nil {
		t.Error("BrandForHost found nothing")
	}
	if b := cfg.BrandForHost("mail.example.net"); b != nil {
		t.Errorf("BrandForHost of another host = %+v", b)
	}
}

func TestBrandRefused(t *testing.T) {
	tests := map[string]string{
		"no name":       `    brand: {accent: "#0a66c2"}`,
		"bad color":     `    brand: {name: "Example Co", accent: "blue"}`,
		"long name":     `    brand: {name: "` + strings.Repeat("x", 61) + `"}`,
		"light surface": `    brand: {name: "Example Co", surfaces: {card: "#eeeeee"}}`,
		"bad surface":   `    brand: {name: "Example Co", surfaces: {card: "dark"}}`,
		"bad radius":    `    brand: {name: "Example Co", radius: "6px"}`,
	}
	for name, brand := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := Parse([]byte(brandConfig(brand)))
			if err == nil || !strings.Contains(err.Error(), "example.org") {
				t.Fatalf("err = %v, want one naming the domain", err)
			}
		})
	}
}

func TestBrandLogo(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) string {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return filepath.Join(dir, "imapio.yaml")
	}
	write("logo.svg", `<svg xmlns="http://www.w3.org/2000/svg"></svg>`)
	path := write("imapio.yaml", brandConfig(`    brand: {name: "Example Co", logo: "logo.svg"}`))
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	url := cfg.BrandFor("example.org").LogoURL
	_, hash, _ := strings.Cut(strings.TrimPrefix(url, "/"), "logo/")
	if _, contentType, ok := cfg.BrandLogo(hash); !ok || contentType != "image/svg+xml" {
		t.Errorf("BrandLogo(%q) = %q, %v", hash, contentType, ok)
	}

	write("logo.txt", "not an image")
	path = write("imapio.yaml", brandConfig(`    brand: {name: "Example Co", logo: "logo.txt"}`))
	if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "example.org") {
		t.Errorf("not an image: err = %v, want one naming the domain", err)
	}
	path = write("imapio.yaml", brandConfig(`    brand: {name: "Example Co", logo: "missing.png"}`))
	if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "example.org") {
		t.Errorf("missing: err = %v, want one naming the domain", err)
	}
}

func TestBrandSurfaces(t *testing.T) {
	cfg, err := Parse([]byte(brandConfig(`    brand: {name: "Example Co", accent: "#00796d", radius: "0.375rem", surfaces: {background: "#030303", highlight: "#009D90"}}`)))
	if err != nil {
		t.Fatal(err)
	}
	b := cfg.BrandFor("example.org")
	if b.Radius != "0.375rem" || b.Surfaces.Background != "#030303" || b.Surfaces.Highlight != "#009d90" {
		t.Fatalf("brand = %+v, surfaces %+v", b, b.Surfaces)
	}
	if b.Dark == nil {
		t.Error("accent should be used against this page")
	}
}

func TestBrandText(t *testing.T) {
	tests := []struct {
		accent                   string
		surfaces                 []string
		highlight, neutral, want string
	}{
		{"#0a66c2", []string{lightPage}, "", "#18181b", "#0a66c2"},
		{"#00796d", []string{"#030303"}, "#009d90", lightText, "#009d90"},
		{"#00796d", []string{"#030303"}, "", lightText, lightText},
		{"#008579", []string{"#030303", "#181c1b"}, "#009a8d", lightText, "#009a8d"},
	}
	for _, tt := range tests {
		if got := textColour(tt.accent, tt.surfaces, tt.highlight, tt.neutral); got != tt.want {
			t.Errorf("textColour(%s on %v) = %s, want %s", tt.accent, tt.surfaces, got, tt.want)
		}
	}
}

func TestBrandUnreadableText(t *testing.T) {
	_, err := Parse([]byte(brandConfig(`    brand: {name: "Example Co", surfaces: {muted: "#181c1b", mutedForeground: "#333333"}}`)))
	if err == nil || !strings.Contains(err.Error(), "example.org") {
		t.Fatalf("err = %v, want one naming the domain", err)
	}
}

func TestContactsSource(t *testing.T) {
	cfg, err := Parse([]byte(brandConfig(`    contacts: {type: carddav, url: "https://mail.example.org/dav/card/"}`)))
	if err != nil {
		t.Fatal(err)
	}
	if s, _ := cfg.ServerFor("example.org"); s.Contacts == nil || s.Contacts.URL != "https://mail.example.org/dav/card/" {
		t.Fatalf("Contacts = %+v", s.Contacts)
	}
	for _, bad := range []string{`{type: ldap, url: "https://x.example/"}`, `{type: carddav, url: "ftp://x.example/"}`, `{type: carddav}`} {
		if _, err := Parse([]byte(brandConfig(`    contacts: ` + bad))); err == nil {
			t.Errorf("%s was accepted", bad)
		}
	}
}
