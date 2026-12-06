package config

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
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
		"long name":     `    brand: {name: "` + strings.Repeat("x", 65) + `"}`,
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
		return filepath.Join(dir, "eigenpost.yaml")
	}
	write("logo.svg", `<svg xmlns="http://www.w3.org/2000/svg"></svg>`)
	path := write("eigenpost.yaml", brandConfig(`    brand: {name: "Example Co", logo: "logo.svg"}`))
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
	path = write("eigenpost.yaml", brandConfig(`    brand: {name: "Example Co", logo: "logo.txt"}`))
	if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "example.org") {
		t.Errorf("not an image: err = %v, want one naming the domain", err)
	}
	path = write("eigenpost.yaml", brandConfig(`    brand: {name: "Example Co", logo: "missing.png"}`))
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

// testPNG is a w by h PNG.
func testPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewNRGBA(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestBrandIcon(t *testing.T) {
	valid := testPNG(t, 512, 512)
	tests := []struct {
		name string
		data []byte // nil leaves the file missing
		want string // part of the error, "" for none
	}{
		{"valid", valid, ""},
		{"not a PNG", []byte("not an image"), "must be a PNG"},
		{"not square", testPNG(t, 1024, 512), "must be square"},
		{"too small", testPNG(t, 256, 256), "at least 512x512"},
		{"too large", append(append([]byte{}, valid...), make([]byte, 512<<10)...), "larger than 512 KB"},
		{"missing", nil, "icon.png"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			if tt.data != nil {
				if err := os.WriteFile(filepath.Join(dir, "icon.png"), tt.data, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			path := filepath.Join(dir, "eigenpost.yaml")
			yaml := brandConfig(`    brand: {name: "Example Co", icon: "icon.png"}`)
			if err := os.WriteFile(path, []byte(yaml), 0o600); err != nil {
				t.Fatal(err)
			}
			cfg, err := Load(path)
			if tt.want != "" {
				if err == nil {
					t.Fatal("loaded")
				}
				for _, part := range []string{"servers[0].brand.icon", "(line 7)", "example.org", tt.want} {
					if !strings.Contains(err.Error(), part) {
						t.Errorf("err = %v, want it to say %q", err, part)
					}
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			b := cfg.BrandFor("example.org")
			hash, ok := strings.CutPrefix(b.IconURL(), "/brand/icon/")
			if !ok {
				t.Fatalf("IconURL = %q", b.IconURL())
			}
			if data, ok := cfg.BrandIcon(hash); !ok || !bytes.Equal(data, valid) {
				t.Errorf("BrandIcon(%q) = %d bytes, %v", hash, len(data), ok)
			}
			if _, ok := cfg.BrandIcon("0000"); ok {
				t.Error("an unknown hash has an icon")
			}
			page, err := json.Marshal(b)
			if err != nil {
				t.Fatal(err)
			}
			// The app shows the icon where a logo has no room, so the page's brand carries it.
			if !bytes.Contains(page, []byte(`"iconUrl":"`+b.IconURL()+`"`)) {
				t.Errorf("the page's brand lacks the icon: %s", page)
			}
		})
	}
}

// TestDashboardBrandPairs: the dark pair comes from accentDark when set, else
// from the accent; the light pair is judged against the light background when
// one is set, else #ffffff.
func TestDashboardBrandPairs(t *testing.T) {
	pair := func(p *BrandPair) string {
		if p == nil {
			return "default"
		}
		return p.Brand + " on " + p.Foreground
	}
	for _, tc := range []struct {
		name        string
		f           DashboardFields
		light, dark string
	}{
		// #001f3f vanishes on the dark page (the accent pair vectors); its dark accent is used there instead.
		{"dark accent", DashboardFields{Accent: "#001f3f", AccentDark: "#FFD500"}, "#001f3f on #ffffff", "#ffd500 on #000000"},
		{"accent alone", DashboardFields{Accent: "#001f3f"}, "#001f3f on #ffffff", "default"},
		// #ffd500 vanishes on #ffffff but reads on a dark light-mode background.
		{"light background", DashboardFields{Accent: "#ffd500", SurfacesLight: &BrandSurfaces{Background: "#3f3f46", Foreground: "#fafafa"}}, "#ffd500 on #000000", "#ffd500 on #000000"},
		{"white background", DashboardFields{Accent: "#ffd500"}, "default", "#ffd500 on #000000"},
	} {
		tc.f.Name = "Example Co"
		b, err := DashboardBrand("example.com", tc.f)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if got := pair(b.Light); got != tc.light {
			t.Errorf("%s: light %s, want %s", tc.name, got, tc.light)
		}
		if got := pair(b.Dark); got != tc.dark {
			t.Errorf("%s: dark %s, want %s", tc.name, got, tc.dark)
		}
	}
}
