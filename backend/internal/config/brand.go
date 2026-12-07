package config

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/eigenpost/webmail/backend/internal/i18n"
)

const (
	maxBrandName = 64
	maxBrandLogo = 512 << 10
	maxBrandIcon = 512 << 10
	// Home screens and install dialogs want a square icon of at least this many pixels a side.
	minBrandIcon = 512

	lightPage       = "#ffffff"
	darkPage        = "#0a0a0a"
	lightText       = "#fafafa"
	minTextContrast = 4.5
	// The least an accent may contrast with the page and still be visible as a control.
	minAccentContrast = 3.0
)

var (
	accentPattern = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
	radiusPattern = regexp.MustCompile(`^(0|[01](\.[0-9]{1,3})?|2)rem$`)
)

// Brand is a client's name, logo and colours. Its JSON is what the page receives.
type Brand struct {
	Name    string `json:"name"`
	LogoURL string `json:"logoUrl,omitempty"`
	// LogoDarkURL is the logo shown in dark mode, "" to show LogoURL there too.
	LogoDarkURL string `json:"logoDarkUrl,omitempty"`
	// IconHref is where the brand's square app icon is served, "" without one.
	IconHref string `json:"iconUrl,omitempty"`
	// FaviconURL is the browser tab's mark, "" for none.
	FaviconURL string         `json:"faviconUrl,omitempty"`
	Light      *BrandPair     `json:"light"`
	Dark       *BrandPair     `json:"dark"`
	Radius     string         `json:"radius,omitempty"`
	Surfaces   *BrandSurfaces `json:"surfaces,omitempty"`
	// SurfacesLight are light mode's colours; only dashboard brands set them.
	SurfacesLight *BrandSurfaces `json:"surfacesLight,omitempty"`
	// LogoHeight is the logo's height in CSS pixels, 0 for the default.
	LogoHeight int `json:"logoHeight,omitempty"`
	// Language is the shipped language the brand suggests to someone who hasn't chosen one,
	// or "".
	Language string `json:"language,omitempty"`
	logo     *brandLogo
	icon     *brandIcon
	// accent and accentDark are the colours the brand was given, before any
	// was found not to read; "" for none.
	accent, accentDark string
}

// IconURL is where the brand's app icon is served, or "" without one.
func (b *Brand) IconURL() string {
	if b == nil {
		return ""
	}
	return b.IconHref
}

// BrandPair is an accent and the text colour that reads on it. A nil pair means the
// default colours apply in that mode.
type BrandPair struct {
	Brand      string `json:"brand"`
	Foreground string `json:"foreground"`
	// Text is the brand colour for use as text, readable on the page.
	Text string `json:"text"`
}

// BrandSurfaces are a brand's colours for one mode: Surfaces for dark,
// SurfacesLight for light.
type BrandSurfaces struct {
	Background        string `json:"background,omitempty"`
	Card              string `json:"card,omitempty"`
	Sidebar           string `json:"sidebar,omitempty"`
	Muted             string `json:"muted,omitempty"`
	Highlight         string `json:"highlight,omitempty"`
	Foreground        string `json:"foreground,omitempty"`
	MutedForeground   string `json:"mutedForeground,omitempty"`
	SidebarForeground string `json:"sidebarForeground,omitempty"`
	Border            string `json:"border,omitempty"`
	Input             string `json:"input,omitempty"`
	// LogoBackground is a plate behind the logo and the compact mark, for a logo that doesn't
	// show on the page's own background. Nothing is drawn on it, so it has no contrast rule.
	LogoBackground string `json:"logoBackground,omitempty"`
}

type brandLogo struct {
	path        string
	domain      string
	contentType string
	data        []byte
}

// brandIcon is a brand's square PNG for home screens. Unlike the logo it carries its field and
// line, so a bad file is reported where the operator wrote it.
type brandIcon struct {
	path   string
	field  string
	line   int
	domain string
	url    string
	data   []byte
}

type rawBrand struct {
	Name     yString      `yaml:"name"`
	Logo     yString      `yaml:"logo"`
	Icon     yString      `yaml:"icon"`
	Accent   yString      `yaml:"accent"`
	Radius   yString      `yaml:"radius"`
	Surfaces *rawSurfaces `yaml:"surfaces"`
	Language yString      `yaml:"language"`
}

type rawSurfaces struct {
	Background        yString `yaml:"background"`
	Card              yString `yaml:"card"`
	Sidebar           yString `yaml:"sidebar"`
	Muted             yString `yaml:"muted"`
	Highlight         yString `yaml:"highlight"`
	Foreground        yString `yaml:"foreground"`
	MutedForeground   yString `yaml:"mutedForeground"`
	SidebarForeground yString `yaml:"sidebarForeground"`
	Border            yString `yaml:"border"`
	Input             yString `yaml:"input"`
}

func buildBrand(key, domain string, r *rawBrand) (*Brand, error) {
	if r == nil {
		return nil, nil
	}
	name := strings.TrimSpace(r.Name.val)
	if name == "" {
		return nil, fieldErr(key+".name", r.Name.line, "required for %s", domain)
	}
	if utf8.RuneCountInString(name) > maxBrandName || strings.ContainsAny(name, "\r\n") {
		return nil, fieldErr(key+".name", r.Name.line, "for %s must be one line of at most %d characters", domain, maxBrandName)
	}
	b := &Brand{Name: name}
	if r.Radius.set {
		if !radiusPattern.MatchString(r.Radius.val) {
			return nil, fieldErr(key+".radius", r.Radius.line, "for %s must look like 0.375rem, not %q", domain, r.Radius.val)
		}
		b.Radius = r.Radius.val
	}
	var err error
	if b.Surfaces, err = buildSurfaces(key+".surfaces", domain, r.Surfaces); err != nil {
		return nil, err
	}
	if r.Accent.set {
		if !accentPattern.MatchString(r.Accent.val) {
			return nil, fieldErr(key+".accent", r.Accent.line, "for %s must look like #0a66c2, not %q", domain, r.Accent.val)
		}
		accent := strings.ToLower(r.Accent.val)
		b.accent = accent
		b.Light = accentPair(accent, lightPage)
		if b.Light != nil {
			b.Light.Text = textColour(accent, []string{lightPage}, "", "#18181b")
		} else {
			slog.Default().Warn("config: brand colour too close to the page, using the default", "domain", domain, "mode", "light")
		}
		b.setDark(domain, accent)
	}
	// A language that isn't shipped is ignored rather than refused, so that removing one
	// doesn't stop a server whose configuration names it; the caller warns.
	if code, ok := i18n.Match(r.Language.val); ok {
		b.Language = code
	}
	if r.Logo.set && r.Logo.val != "" {
		b.logo = &brandLogo{path: r.Logo.val, domain: domain}
	}
	if r.Icon.set && r.Icon.val != "" {
		b.icon = &brandIcon{path: r.Icon.val, field: key + ".icon", line: r.Icon.line, domain: domain}
	}
	return b, nil
}

// setDark derives the dark-mode pair from accent, judged against the brand's
// dark page and surfaces; nil, the default, where it wouldn't read.
func (b *Brand) setDark(domain, accent string) {
	page := darkPage
	highlight := ""
	surfaces := []string{page}
	if b.Surfaces != nil {
		if b.Surfaces.Background != "" {
			page = b.Surfaces.Background
			surfaces[0] = page
		}
		highlight = b.Surfaces.Highlight
		surfaces = append(surfaces, b.Surfaces.Card, b.Surfaces.Sidebar, b.Surfaces.Muted)
	}
	b.Dark = accentPair(accent, page)
	if b.Dark == nil {
		slog.Default().Warn("config: brand colour too close to the page, using the default", "domain", domain, "mode", "dark")
		return
	}
	b.Dark.Text = textColour(accent, surfaces, highlight, lightText)
}

// buildSurfaces reads a brand's dark-mode colours and checks that its text can be read on them.
func buildSurfaces(key, domain string, r *rawSurfaces) (*BrandSurfaces, error) {
	if r == nil {
		return nil, nil
	}
	s := &BrandSurfaces{}
	for _, f := range []struct {
		name string
		raw  yString
		to   *string
	}{
		{"background", r.Background, &s.Background},
		{"card", r.Card, &s.Card},
		{"sidebar", r.Sidebar, &s.Sidebar},
		{"muted", r.Muted, &s.Muted},
		{"highlight", r.Highlight, &s.Highlight},
		{"foreground", r.Foreground, &s.Foreground},
		{"mutedForeground", r.MutedForeground, &s.MutedForeground},
		{"sidebarForeground", r.SidebarForeground, &s.SidebarForeground},
		{"border", r.Border, &s.Border},
		{"input", r.Input, &s.Input},
	} {
		if !f.raw.set {
			continue
		}
		if !accentPattern.MatchString(f.raw.val) {
			return nil, fieldErr(key+"."+f.name, f.raw.line, "for %s must look like #0a66c2, not %q", domain, f.raw.val)
		}
		*f.to = strings.ToLower(f.raw.val)
	}
	text := func(colour string) string {
		if colour != "" {
			return colour
		}
		return lightText
	}
	content := []string{s.Background, s.Card, s.Muted}
	for _, check := range []struct {
		name, colour string
		on           []string
	}{
		{"foreground", text(s.Foreground), content},
		{"mutedForeground", s.MutedForeground, content},
		{"sidebarForeground", text(s.SidebarForeground), []string{s.Sidebar}},
	} {
		if check.colour == "" {
			continue
		}
		for _, surface := range check.on {
			if surface != "" && contrast(check.colour, surface) < minTextContrast {
				return nil, fieldErr(key+"."+check.name, 0, "for %s: %s can't be read on %s", domain, check.colour, surface)
			}
		}
	}
	return s, nil
}

// textColour is the brand colour to use as text on surfaces: the accent if it reads on all of
// them, else the highlight, else a neutral.
func textColour(accent string, surfaces []string, highlight, neutral string) string {
	reads := func(colour string) bool {
		for _, surface := range surfaces {
			if surface != "" && contrast(colour, surface) < minTextContrast {
				return false
			}
		}
		return true
	}
	if reads(accent) {
		return accent
	}
	if highlight != "" && reads(highlight) {
		return highlight
	}
	return neutral
}

// accentPair is the accent with its better text colour, or nil if it would vanish on page.
func accentPair(accent, page string) *BrandPair {
	if contrast(accent, page) < minAccentContrast {
		return nil
	}
	foreground := "#ffffff"
	if contrast(accent, "#000000") > contrast(accent, foreground) {
		foreground = "#000000"
	}
	return &BrandPair{Brand: accent, Foreground: foreground}
}

// contrast is the WCAG contrast ratio of two #rrggbb colours.
func contrast(a, b string) float64 {
	la, lb := luminance(a), luminance(b)
	return (math.Max(la, lb) + 0.05) / (math.Min(la, lb) + 0.05)
}

func luminance(colour string) float64 {
	linear := func(at int) float64 {
		n, err := strconv.ParseUint(colour[at:at+2], 16, 8)
		if err != nil {
			return 0
		}
		v := float64(n) / 255
		if v <= 0.03928 {
			return v / 12.92
		}
		return math.Pow((v+0.055)/1.055, 2.4)
	}
	return 0.2126*linear(1) + 0.7152*linear(3) + 0.0722*linear(5)
}

// loadBrandFiles reads each brand's logo and icon, relative to dir, so a bad file stops the start.
func (c *Config) loadBrandFiles(dir string) error {
	c.brandLogos = make(map[string]*brandLogo)
	c.brandIcons = make(map[string]*brandIcon)
	resolve := func(path string) string {
		if filepath.IsAbs(path) {
			return path
		}
		return filepath.Join(dir, path)
	}
	for _, e := range c.servers {
		b := e.server.Brand
		if b == nil {
			continue
		}
		if b.logo != nil {
			if err := b.logo.read(resolve(b.logo.path)); err != nil {
				return fmt.Errorf("brand logo for %s: %w", b.logo.domain, err)
			}
			hash := contentHash(b.logo.data)
			b.LogoURL = "/brand/logo/" + hash
			c.brandLogos[hash] = b.logo
		}
		if b.icon != nil {
			if err := b.icon.read(resolve(b.icon.path)); err != nil {
				return fieldErr(b.icon.field, b.icon.line, "for %s: %v", b.icon.domain, err)
			}
			hash := contentHash(b.icon.data)
			b.icon.url = "/brand/icon/" + hash
			b.IconHref = b.icon.url
			c.brandIcons[hash] = b.icon
		}
	}
	return nil
}

// contentHash names a file by what's in it, so its URL can be cached for good and changes with it.
func contentHash(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:16])
}

// pngSignature opens every PNG file.
var pngSignature = []byte("\x89PNG\r\n\x1a\n")

func (i *brandIcon) read(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if info.Size() > maxBrandIcon {
		return fmt.Errorf("%s is larger than %d KB", path, maxBrandIcon>>10)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if problem := iconProblem(data); problem != "" {
		return fmt.Errorf("%s %s", path, problem)
	}
	i.data = data
	return nil
}

// iconProblem says what keeps data from being an app icon, "" for nothing:
// it must be a square PNG of at least minBrandIcon pixels a side.
func iconProblem(data []byte) string {
	if len(data) > maxBrandIcon {
		return fmt.Sprintf("is larger than %d KB", maxBrandIcon>>10)
	}
	width, height, ok := pngSize(data)
	switch {
	case !ok:
		return "must be a PNG image"
	case width != height:
		return fmt.Sprintf("must be square, not %dx%d", width, height)
	case width < minBrandIcon:
		return fmt.Sprintf("must be at least %dx%d, not %dx%d", minBrandIcon, minBrandIcon, width, height)
	}
	return ""
}

// PNGSize returns a PNG's width and height from its header, false for
// anything that isn't a PNG.
func PNGSize(data []byte) (width, height uint32, ok bool) { return pngSize(data) }

// MaxBrandIcon is the largest app icon a brand takes.
const MaxBrandIcon = maxBrandIcon

// CheckBrandIcon checks an app icon uploaded in the dashboard by the operator
// file's rules, returning what is wrong in a sentence, "" for nothing.
func CheckBrandIcon(data []byte) string {
	if problem := iconProblem(data); problem != "" {
		return "The icon " + problem + "."
	}
	return ""
}

// pngSize reads a PNG's width and height from its header chunk, which the format requires to
// come first, so the image itself is never decoded.
func pngSize(data []byte) (width, height uint32, ok bool) {
	const header = 8 + 4 + 4 + 13
	if len(data) < header || !bytes.Equal(data[:8], pngSignature) {
		return 0, 0, false
	}
	if binary.BigEndian.Uint32(data[8:12]) != 13 || string(data[12:16]) != "IHDR" {
		return 0, 0, false
	}
	width, height = binary.BigEndian.Uint32(data[16:20]), binary.BigEndian.Uint32(data[20:24])
	if width == 0 || height == 0 {
		return 0, 0, false
	}
	return width, height, true
}

func (l *brandLogo) read(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if info.Size() > maxBrandLogo {
		return fmt.Errorf("%s is larger than %d KB", path, maxBrandLogo>>10)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	contentType := logoType(path, data)
	if contentType == "" {
		return fmt.Errorf("%s must be a PNG, JPEG, WebP or SVG image", path)
	}
	l.data, l.contentType = data, contentType
	return nil
}

func logoType(path string, data []byte) string {
	if strings.EqualFold(filepath.Ext(path), ".svg") {
		if bytes.Contains(data, []byte("<svg")) {
			return "image/svg+xml"
		}
		return ""
	}
	switch detected := http.DetectContentType(data); detected {
	case "image/png", "image/jpeg", "image/webp":
		return detected
	}
	return ""
}

// BrandFor returns the brand of a mail domain, nil for none.
func (c *Config) BrandFor(domain string) *Brand {
	if s, ok := c.ServerFor(domain); ok {
		return s.Brand
	}
	return nil
}

// BrandForHost returns the brand of the entry whose webmail address is at host, nil for none.
func (c *Config) BrandForHost(host string) *Brand {
	host = strings.ToLower(host)
	for _, e := range c.servers {
		if e.server.Brand == nil {
			continue
		}
		if _, h, ok := strings.Cut(e.server.Webmail, "://"); ok && h == host {
			return e.server.Brand
		}
	}
	return nil
}

// FileBrand is a `servers` entry's brand with what it is given to: the
// entry's webmail host and its domains, as written (a pattern may hold '*').
// It is only read to copy it into the admin app.
type FileBrand struct {
	// Entry is the entry's place in the file.
	Entry   int
	Brand   *Brand
	Hosts   []string
	Domains []string
	// Logo and Icon are its files, nil for none.
	Logo     []byte
	LogoType string
	Icon     []byte
}

// FileBrands returns every `servers` entry with a brand, in the file's order.
func (c *Config) FileBrands() []FileBrand {
	out := []FileBrand{}
	for i, e := range c.servers {
		if e.server.Brand == nil {
			continue
		}
		fb := FileBrand{Entry: i, Brand: e.server.Brand, Hosts: []string{}, Domains: []string{}}
		if l := e.server.Brand.logo; l != nil {
			fb.Logo, fb.LogoType = l.data, l.contentType
		}
		if ic := e.server.Brand.icon; ic != nil {
			fb.Icon = ic.data
		}
		if _, h, ok := strings.Cut(e.server.Webmail, "://"); ok && h != "" {
			fb.Hosts = append(fb.Hosts, strings.ToLower(h))
		}
		for _, p := range e.domains {
			fb.Domains = append(fb.Domains, p.String())
		}
		out = append(out, fb)
	}
	return out
}

// BrandLogo returns a logo's bytes and type by its content hash.
func (c *Config) BrandLogo(hash string) (data []byte, contentType string, ok bool) {
	logo, ok := c.brandLogos[hash]
	if !ok {
		return nil, "", false
	}
	return logo.data, logo.contentType, true
}

// BrandFavicon returns a favicon by its content hash; the operator file sets none.
func (c *Config) BrandFavicon(string) ([]byte, string, bool) { return nil, "", false }

// BrandIcon returns a brand's app icon, a PNG, by its content hash.
func (c *Config) BrandIcon(hash string) ([]byte, bool) {
	icon, ok := c.brandIcons[hash]
	if !ok {
		return nil, false
	}
	return icon.data, true
}

// DashboardFields are what an administrator sets for a brand in the dashboard.
// The URLs are where its files are served, "" for none.
type DashboardFields struct {
	Name, Accent, AccentDark, Radius          string
	LogoURL, LogoDarkURL, IconURL, FaviconURL string
	// Surfaces and SurfacesLight are dark and light mode's colours, nil for
	// the defaults; LogoHeight is 0 for the default.
	Surfaces, SurfacesLight *BrandSurfaces
	LogoHeight              int
	// Language is a language code the brand suggests, "" for none.
	Language string
}

// The logo heights a brand may set, in CSS pixels.
const (
	MinLogoHeight = 16
	MaxLogoHeight = 64
)

// lightForeground is light mode's default text colour.
const lightForeground = "#18181b"

// SurfacesValid checks one mode's surface colours, prefix naming them in the
// field ("surfaces" or "surfacesLight"): each a #rrggbb colour, and the text
// readable at 4.5:1 on what it sits on, unset ones taking the mode's default.
// It names the first field that fails, or "".
func SurfacesValid(prefix string, s *BrandSurfaces, light bool) (field, message string) {
	if s == nil {
		return "", ""
	}
	for _, f := range []struct{ name, colour string }{
		{"background", s.Background}, {"card", s.Card}, {"sidebar", s.Sidebar}, {"muted", s.Muted},
		{"highlight", s.Highlight}, {"foreground", s.Foreground}, {"mutedForeground", s.MutedForeground},
		{"sidebarForeground", s.SidebarForeground}, {"border", s.Border}, {"input", s.Input},
		{"logoBackground", s.LogoBackground},
	} {
		if f.colour != "" && !accentPattern.MatchString(f.colour) {
			return prefix + "." + f.name, "Use a colour like #0a66c2."
		}
	}
	s = lowerSurfaces(s)
	if s == nil {
		return "", ""
	}
	page, text := darkPage, lightText
	if light {
		page, text = lightPage, lightForeground
	}
	or := func(colour, fallback string) string {
		if colour != "" {
			return colour
		}
		return fallback
	}
	content := []string{or(s.Background, page), s.Card, s.Muted}
	for _, check := range []struct {
		name, colour string
		on           []string
	}{
		{"foreground", or(s.Foreground, text), content},
		{"mutedForeground", s.MutedForeground, content},
		{"sidebarForeground", or(s.SidebarForeground, text), []string{s.Sidebar}},
	} {
		if check.colour == "" {
			continue
		}
		for _, surface := range check.on {
			if surface != "" && contrast(check.colour, surface) < minTextContrast {
				return prefix + "." + check.name, fmt.Sprintf("%s can't be read on %s.", check.colour, surface)
			}
		}
	}
	return "", ""
}

// lowerSurfaces is s with every colour in lower case, nil when none is set.
func lowerSurfaces(s *BrandSurfaces) *BrandSurfaces {
	if s == nil {
		return nil
	}
	out := *s
	for _, c := range []*string{&out.Background, &out.Card, &out.Sidebar, &out.Muted, &out.Highlight, &out.Foreground,
		&out.MutedForeground, &out.SidebarForeground, &out.Border, &out.Input, &out.LogoBackground} {
		*c = strings.ToLower(*c)
	}
	if out == (BrandSurfaces{}) {
		return nil
	}
	return &out
}

// DashboardBrand builds a brand an administrator set in the dashboard, its colours derived and
// contrast-checked as a file brand's are; label names it in errors. The caller has checked each
// field. Its dark pair comes from AccentDark when set, else from Accent. A dashboard brand has no
// dark surfaces or language: those stay the operator file's.
func DashboardBrand(label string, f DashboardFields) (*Brand, error) {
	r := &rawBrand{Name: yString{val: f.Name, set: true}, Language: yString{val: f.Language, set: f.Language != ""}}
	if f.Accent != "" {
		r.Accent = yString{val: f.Accent, set: true}
	}
	if f.Radius != "" {
		r.Radius = yString{val: f.Radius, set: true}
	}
	for _, m := range []struct {
		prefix string
		s      *BrandSurfaces
		light  bool
	}{{"surfaces", f.Surfaces, false}, {"surfacesLight", f.SurfacesLight, true}} {
		if field, message := SurfacesValid(m.prefix, m.s, m.light); field != "" {
			return nil, fieldErr("brand."+field, 0, "for %s: %s", label, message)
		}
	}
	if f.LogoHeight != 0 && (f.LogoHeight < MinLogoHeight || f.LogoHeight > MaxLogoHeight) {
		return nil, fieldErr("brand.logoHeight", 0, "for %s must be from %d to %d", label, MinLogoHeight, MaxLogoHeight)
	}
	b, err := buildBrand("brand", label, r)
	if err != nil {
		return nil, err
	}
	b.Surfaces, b.SurfacesLight, b.LogoHeight = lowerSurfaces(f.Surfaces), lowerSurfaces(f.SurfacesLight), f.LogoHeight
	// Light mode's pair is judged against its own background when one is set.
	if b.accent != "" && b.SurfacesLight != nil && b.SurfacesLight.Background != "" {
		page := b.SurfacesLight.Background
		b.Light = accentPair(b.accent, page)
		if b.Light != nil {
			b.Light.Text = textColour(b.accent, []string{page}, "", lightForeground)
		}
	}
	// The dark pair is judged again now the dark surfaces are set.
	if b.accent != "" && f.AccentDark == "" {
		b.setDark(label, b.accent)
	}
	if f.AccentDark != "" {
		if !accentPattern.MatchString(f.AccentDark) {
			return nil, fieldErr("brand.accentDark", 0, "for %s must look like #0a66c2, not %q", label, f.AccentDark)
		}
		b.accentDark = strings.ToLower(f.AccentDark)
		b.setDark(label, b.accentDark)
	}
	b.LogoURL, b.LogoDarkURL, b.IconHref, b.FaviconURL = f.LogoURL, f.LogoDarkURL, f.IconURL, f.FaviconURL
	return b, nil
}

// LanguageValid returns the shipped language code for a brand's language,
// "" for none, and false for a code that isn't shipped.
func LanguageValid(code string) (string, bool) {
	if strings.TrimSpace(code) == "" {
		return "", true
	}
	return i18n.Match(code)
}

// BrandFieldsValid checks a dashboard brand's fields as the file's are checked, naming the first
// that fails, or "".
func BrandFieldsValid(name, accent, accentDark, radius string) (field, message string) {
	switch {
	case strings.TrimSpace(name) == "":
		return "name", "Enter a name."
	case utf8.RuneCountInString(name) > maxBrandName || strings.ContainsAny(name, "\r\n"):
		return "name", fmt.Sprintf("Use one line of at most %d characters.", maxBrandName)
	case accent != "" && !accentPattern.MatchString(accent):
		return "accent", "Use a colour like #0a66c2."
	case accentDark != "" && !accentPattern.MatchString(accentDark):
		return "accentDark", "Use a colour like #0a66c2."
	case radius != "" && !radiusPattern.MatchString(radius):
		return "radius", "Use a length like 0.375rem, at most 2rem."
	}
	return "", ""
}

// BrandAccentDark is the dark-mode accent a brand was given, "" for none.
func (b *Brand) BrandAccentDark() string {
	if b == nil {
		return ""
	}
	return b.accentDark
}

// BrandAccent is the accent a brand was given, "" for none.
func (b *Brand) BrandAccent() string {
	switch {
	case b == nil:
		return ""
	case b.accent != "":
		return b.accent
	case b.Light != nil:
		return b.Light.Brand
	case b.Dark != nil:
		return b.Dark.Brand
	}
	return ""
}
