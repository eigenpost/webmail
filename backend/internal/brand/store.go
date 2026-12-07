package brand

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/eigenpost/webmail/backend/internal/config"
)

// MaxLogo is the largest logo the dashboard takes.
const MaxLogo = 256 << 10

// The logo types the dashboard takes.
const (
	LogoPNG = "image/png"
	LogoSVG = "image/svg+xml"
)

// Row is one brand as the dashboard stored it, with what it is given to.
type Row struct {
	// ID is the brand's opaque id, set by the database.
	ID         string
	Name       string
	Accent     string // "" for none
	AccentDark string // "" to derive dark mode's from Accent
	Radius     string // "" for none
	Logo       []byte // nil for none
	LogoType   string
	// LogoDark is the logo for dark mode, nil to show Logo there too.
	LogoDark     []byte
	LogoDarkType string
	// Icon is the square PNG app icon, nil for none.
	Icon []byte
	// Favicon is the browser tab's mark, an SVG or PNG; nil for none.
	Favicon     []byte
	FaviconType string
	// Surfaces and SurfacesLight are dark and light mode's colours, nil for
	// the defaults; LogoHeight is the logo's height, 0 for the default.
	Surfaces, SurfacesLight *config.BrandSurfaces
	LogoHeight              int
	// Language is the shipped language code the brand suggests, "" for none.
	Language string
	// UpdatedAt and UpdatedBy say when and by whom; UpdatedBy is "" once
	// that user is gone.
	UpdatedAt time.Time
	UpdatedBy string
	// Hosts, Domains and Users are the web addresses, mail domains and
	// sign-in addresses the brand is given to, lower case and sorted.
	Hosts, Domains, Users []string
}

// fields are the row's settings as config checks them, without its files.
func (row Row) fields() config.DashboardFields {
	return config.DashboardFields{
		Name: row.Name, Accent: row.Accent, AccentDark: row.AccentDark, Radius: row.Radius,
		Surfaces: row.Surfaces, SurfacesLight: row.SurfacesLight, LogoHeight: row.LogoHeight, Language: row.Language,
	}
}

// Rows keeps the dashboard's brands. *PostgresRows is the one the server uses.
type Rows interface {
	ListBrands(ctx context.Context) ([]Row, error)
	// CreateBrand stores a new brand without assignments and returns its id.
	CreateBrand(ctx context.Context, row Row) (string, error)
	// UpdateBrand changes the brand's name, look and logo; ErrNoBrand when
	// there is no such brand.
	UpdateBrand(ctx context.Context, row Row) error
	// DeleteBrand reports whether there was a brand to delete.
	DeleteBrand(ctx context.Context, id string) (bool, error)
	// AssignBrand replaces the brand's hosts, domains and users, taking each
	// from any brand that had it; ErrNoBrand when there is no such brand.
	AssignBrand(ctx context.Context, id string, hosts, domains, users []string) error
}

// ErrNoBrand means there is no dashboard brand with that id.
var ErrNoBrand = errors.New("brand: no such brand in the dashboard")

// ErrNameTaken means another brand has the name, in any case.
var ErrNameTaken = errors.New("brand: the name is taken")

// Listed is a brand as the dashboard lists it.
type Listed struct {
	ID    string
	Brand *config.Brand
	// Hosts, Domains and Users are what it is given to.
	Hosts, Domains, Users []string
}

// Store serves the brands, which live only in the dashboard: the operator
// file's are copied in once at start (CopyFileBrands). The most specific wins: a person's own, then their mail domain's, then the
// host's. The rows live in memory, read again after each change, so a change
// shows on the next page load without a restart.
type Store struct {
	// file is the operator file, read only to copy its brands in.
	file *config.Config

	mu      sync.RWMutex
	rows    Rows
	stored  []Row                    // in name order
	brands  map[string]*config.Brand // by id
	hosts   map[string]string        // host to brand id
	domains map[string]string        // domain to brand id
	users   map[string]string        // sign-in address to brand id
	// The dashboard's files by content hash: logos (light and dark), app
	// icons and favicons.
	logos    map[string]servedFile
	icons    map[string][]byte
	favicons map[string]servedFile
}

// servedFile is a stored file with its type.
type servedFile struct {
	data        []byte
	contentType string
}

// NewStore serves no brand until Open reads the dashboard's.
func NewStore(file *config.Config) *Store {
	return &Store{
		file: file, brands: map[string]*config.Brand{}, hosts: map[string]string{},
		domains: map[string]string{}, users: map[string]string{}, logos: map[string]servedFile{},
		icons: map[string][]byte{}, favicons: map[string]servedFile{},
	}
}

// Open reads the dashboard's brands from rows, which later changes go to.
func (s *Store) Open(ctx context.Context, rows Rows) error {
	s.mu.Lock()
	s.rows = rows
	s.mu.Unlock()
	return s.reload(ctx)
}

// reload reads every row again and swaps the served brands at once.
func (s *Store) reload(ctx context.Context) error {
	rows := s.database()
	if rows == nil {
		return nil
	}
	list, err := rows.ListBrands(ctx)
	if err != nil {
		return fmt.Errorf("brand: read the dashboard's brands: %w", err)
	}
	brands, logos, icons, favicons := map[string]*config.Brand{}, map[string]servedFile{}, map[string][]byte{}, map[string]servedFile{}
	hosts, domains, users := map[string]string{}, map[string]string{}, map[string]string{}
	stored := make([]Row, 0, len(list))
	for _, row := range list {
		stored = append(stored, row)
		fields := row.fields()
		if len(row.Logo) > 0 {
			hash := logoHash(row.Logo)
			fields.LogoURL = "/brand/logo/" + hash
			logos[hash] = servedFile{row.Logo, row.LogoType}
		}
		if len(row.LogoDark) > 0 {
			hash := logoHash(row.LogoDark)
			fields.LogoDarkURL = "/brand/logo/" + hash
			logos[hash] = servedFile{row.LogoDark, row.LogoDarkType}
		}
		if len(row.Icon) > 0 {
			hash := logoHash(row.Icon)
			fields.IconURL = "/brand/icon/" + hash
			icons[hash] = row.Icon
		}
		if len(row.Favicon) > 0 {
			hash := logoHash(row.Favicon)
			fields.FaviconURL = "/brand/favicon/" + hash
			favicons[hash] = servedFile{row.Favicon, row.FaviconType}
		}
		b, err := config.DashboardBrand(row.Name, fields)
		if err != nil {
			// The row was checked when it was saved; one that no longer
			// passes (the rules changed) isn't served, and what it was given
			// to falls back to the next brand in line.
			slog.Default().WarnContext(ctx, "brand: a dashboard brand no longer passes its checks; it isn't served", "brand", row.ID, "error", err)
			continue
		}
		brands[row.ID] = b
		for _, h := range row.Hosts {
			hosts[h] = row.ID
		}
		for _, d := range row.Domains {
			domains[d] = row.ID
		}
		for _, u := range row.Users {
			users[u] = row.ID
		}
	}
	slices.SortFunc(stored, func(a, b Row) int {
		return cmp.Or(cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), cmp.Compare(a.ID, b.ID))
	})
	s.mu.Lock()
	s.stored, s.brands, s.hosts, s.domains, s.users = stored, brands, hosts, domains, users
	s.logos, s.icons, s.favicons = logos, icons, favicons
	s.mu.Unlock()
	return nil
}

func (s *Store) database() Rows {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.rows
}

func logoHash(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:16])
}

// Create stores row as a new brand, given to nothing yet, serves it at once
// and returns its id. The caller has checked its fields
// (config.BrandFieldsValid) and logo (CheckLogo).
func (s *Store) Create(ctx context.Context, row Row) (string, error) {
	if _, err := config.DashboardBrand(row.Name, row.fields()); err != nil {
		return "", err
	}
	rows := s.database()
	if rows == nil {
		return "", errors.New("brand: no database to keep the brand in")
	}
	id, err := rows.CreateBrand(ctx, row)
	if errors.Is(err, ErrNameTaken) {
		return "", err
	}
	if err != nil {
		return "", fmt.Errorf("brand: create: %w", err)
	}
	return id, s.reload(ctx)
}

// Update changes the brand's name, look and logo and serves it at once.
func (s *Store) Update(ctx context.Context, row Row) error {
	if _, err := config.DashboardBrand(row.Name, row.fields()); err != nil {
		return err
	}
	rows := s.database()
	if rows == nil {
		return ErrNoBrand
	}
	err := rows.UpdateBrand(ctx, row)
	if errors.Is(err, ErrNoBrand) || errors.Is(err, ErrNameTaken) {
		return err
	}
	if err != nil {
		return fmt.Errorf("brand: update: %w", err)
	}
	return s.reload(ctx)
}

// Delete removes a dashboard brand; what it was given to falls back to the
// next brand in line.
func (s *Store) Delete(ctx context.Context, id string) error {
	rows := s.database()
	if rows == nil {
		return ErrNoBrand
	}
	found, err := rows.DeleteBrand(ctx, id)
	if err != nil {
		return fmt.Errorf("brand: delete: %w", err)
	}
	if !found {
		return ErrNoBrand
	}
	return s.reload(ctx)
}

// Assign gives the brand exactly these hosts, domains and users, taking
// each from any brand that had it. The caller has normalized and checked
// them.
func (s *Store) Assign(ctx context.Context, id string, hosts, domains, users []string) error {
	rows := s.database()
	if rows == nil {
		return ErrNoBrand
	}
	err := rows.AssignBrand(ctx, id, sortedSet(hosts), sortedSet(domains), sortedSet(users))
	if errors.Is(err, ErrNoBrand) {
		return err
	}
	if err != nil {
		return fmt.Errorf("brand: assign: %w", err)
	}
	return s.reload(ctx)
}

// sortedSet is list sorted without repeats.
func sortedSet(list []string) []string {
	out := slices.Clone(list)
	slices.Sort(out)
	return slices.Compact(out)
}

// Stored returns the dashboard brand with id, for keeping its logo on an edit.
func (s *Store) Stored(id string) (Row, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, row := range s.stored {
		if row.ID == id {
			return row, true
		}
	}
	return Row{}, false
}

// List returns every brand in name order.
func (s *Store) List() []Listed {
	s.mu.RLock()
	out := make([]Listed, 0, len(s.stored))
	for _, row := range s.stored {
		b := s.brands[row.ID]
		if b == nil {
			continue
		}
		out = append(out, Listed{
			ID: row.ID, Brand: b,
			Hosts: nonNil(row.Hosts), Domains: nonNil(row.Domains), Users: nonNil(row.Users),
		})
	}
	s.mu.RUnlock()
	return out
}

// Listed returns the brand with id as List shows it.
func (s *Store) Listed(id string) (Listed, bool) {
	for _, l := range s.List() {
		if l.ID == id {
			return l, true
		}
	}
	return Listed{}, false
}

func nonNil(list []string) []string {
	if list == nil {
		return []string{}
	}
	return list
}

// BrandFor returns the brand given a mail domain, nil for none.
func (s *Store) BrandFor(domain string) *config.Brand {
	domain = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(domain)), ".")
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.brands[s.domains[domain]]
}

// BrandForPerson returns the brand of the person signing in with address,
// nil for none: the brand given to them, else their mail domain's.
func (s *Store) BrandForPerson(address string) *config.Brand {
	address = strings.ToLower(strings.TrimSpace(address))
	s.mu.RLock()
	b := s.brands[s.users[address]]
	s.mu.RUnlock()
	if b != nil {
		return b
	}
	_, domain, ok := strings.Cut(address, "@")
	if !ok {
		return nil
	}
	return s.BrandFor(domain)
}

// BrandForHost returns the brand of the web address at host, nil for none:
// the brand given that host, else the brand of the longest mail domain the
// host is or is under, so a domain's people see its brand on its sign-in page
// (example.com's at mail.example.com) without listing each host.
func (s *Store) BrandForHost(host string) *config.Brand {
	name := strings.TrimSuffix(strings.ToLower(host), ".")
	if h, _, ok := strings.Cut(name, ":"); ok {
		name = h
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if b := s.brands[s.hosts[name]]; b != nil {
		return b
	}
	for d := name; d != ""; {
		if b := s.brands[s.domains[d]]; b != nil {
			return b
		}
		_, rest, ok := strings.Cut(d, ".")
		if !ok {
			break
		}
		d = rest
	}
	return nil
}

// BrandLogo returns a logo's bytes and type by its content hash.
func (s *Store) BrandLogo(hash string) ([]byte, string, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	f, ok := s.logos[hash]
	return f.data, f.contentType, ok
}

// BrandIcon returns a brand's app icon, a PNG, by its content hash.
func (s *Store) BrandIcon(hash string) ([]byte, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	data, ok := s.icons[hash]
	return data, ok
}

// BrandFavicon returns a brand's favicon and its type by its content hash.
func (s *Store) BrandFavicon(hash string) ([]byte, string, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	f, ok := s.favicons[hash]
	return f.data, f.contentType, ok
}

// pngSignature opens every PNG file.
var pngSignature = []byte("\x89PNG\r\n\x1a\n")

// unsafeSVG finds what could run or fetch something in an SVG opened on its
// own: scripts, event handlers, script URLs, embedded documents and outside
// resources. A logo is shown as an image, where none of it runs, and served
// with a policy that blocks it anyway, as file brands are; refusing it too
// means a stored logo is never one a browser would act on.
var unsafeSVG = regexp.MustCompile(`(?i)<script|<foreignobject|<iframe|<embed|<object|\son[a-z]+\s*=|javascript:|href\s*=\s*["']?\s*(https?:|//|data:text)`)

// ErrLogo is a logo the dashboard won't take; Reason says why.
type ErrLogo struct{ Reason string }

func (e *ErrLogo) Error() string { return "brand: logo refused: " + e.Reason }

// CheckLogo returns the logo's type: a PNG, or an SVG with nothing in it
// that could run. It refuses anything larger than MaxLogo.
func CheckLogo(data []byte) (string, error) {
	switch {
	case len(data) == 0:
		return "", &ErrLogo{Reason: "The file is empty."}
	case len(data) > MaxLogo:
		return "", &ErrLogo{Reason: fmt.Sprintf("Use a logo of at most %d KB.", MaxLogo>>10)}
	case bytes.HasPrefix(data, pngSignature):
		return LogoPNG, nil
	case bytes.Contains(bytes.ToLower(data), []byte("<svg")):
		if unsafeSVG.Match(data) {
			return "", &ErrLogo{Reason: "The SVG holds scripts or links; save it as a plain image."}
		}
		return LogoSVG, nil
	}
	return "", &ErrLogo{Reason: "Use a PNG or SVG image."}
}

// MaxFavicon is the largest favicon the dashboard takes.
const MaxFavicon = 100 << 10

// minFavicon is the least a PNG favicon may measure a side.
const minFavicon = 32

// CheckFavicon returns the favicon's type: an SVG with nothing in it that
// could run, or a square PNG of at least minFavicon pixels a side. It refuses
// anything larger than MaxFavicon.
func CheckFavicon(data []byte) (string, error) {
	switch {
	case len(data) == 0:
		return "", &ErrLogo{Reason: "The file is empty."}
	case len(data) > MaxFavicon:
		return "", &ErrLogo{Reason: fmt.Sprintf("Use a favicon of at most %d KB.", MaxFavicon>>10)}
	case bytes.HasPrefix(data, pngSignature):
		width, height, ok := config.PNGSize(data)
		switch {
		case !ok:
			return "", &ErrLogo{Reason: "The PNG can't be read."}
		case width != height:
			return "", &ErrLogo{Reason: fmt.Sprintf("Use a square image, not %dx%d.", width, height)}
		case width < minFavicon:
			return "", &ErrLogo{Reason: fmt.Sprintf("Use an image of at least %dx%d.", minFavicon, minFavicon)}
		}
		return LogoPNG, nil
	case bytes.Contains(bytes.ToLower(data), []byte("<svg")):
		if unsafeSVG.Match(data) {
			return "", &ErrLogo{Reason: "The SVG holds scripts or links; save it as a plain image."}
		}
		return LogoSVG, nil
	}
	return "", &ErrLogo{Reason: "Use an SVG or PNG image."}
}

// CopyFileBrands copies each operator file brand into the dashboard once:
// when no brand has its name (in any case), with its look, logo, icon and
// language, given to its entry's webmail host and to its domains that aren't
// patterns, unless another brand has them already. After that the file's
// brand isn't read, so each entry is logged as one whose brand can go.
func (s *Store) CopyFileBrands(ctx context.Context, logger *slog.Logger) error {
	for _, fb := range s.file.FileBrands() {
		name := fb.Brand.Name
		taken := false
		s.mu.RLock()
		for _, row := range s.stored {
			taken = taken || strings.EqualFold(row.Name, name)
		}
		s.mu.RUnlock()
		if !taken {
			if err := s.copyFileBrand(ctx, fb, logger); err != nil {
				return fmt.Errorf("brand: copy %q from the operator file: %w", name, err)
			}
		}
		logger.InfoContext(ctx, "brand: the operator file's brand is in the admin app; its brand can be removed from the file",
			"entry", fb.Entry, "brand", name)
	}
	return nil
}

func (s *Store) copyFileBrand(ctx context.Context, fb config.FileBrand, logger *slog.Logger) error {
	b := fb.Brand
	row := Row{Name: b.Name, Accent: b.BrandAccent(), Radius: b.Radius, Surfaces: b.Surfaces, Language: b.Language, Icon: fb.Icon}
	if len(fb.Logo) > 0 {
		row.Logo, row.LogoType = fb.Logo, fb.LogoType
	}
	id, err := s.Create(ctx, row)
	if err != nil {
		return err
	}
	s.mu.RLock()
	free := func(names []string, owners map[string]string) []string {
		out := []string{}
		for _, n := range names {
			n = strings.ToLower(n)
			if strings.Contains(n, "*") {
				continue
			}
			if _, given := owners[n]; given {
				logger.InfoContext(ctx, "brand: not given to what another brand has", "brand", b.Name, "name", n)
				continue
			}
			out = append(out, n)
		}
		return out
	}
	hosts, domains := free(fb.Hosts, s.hosts), free(fb.Domains, s.domains)
	s.mu.RUnlock()
	return s.Assign(ctx, id, hosts, domains, nil)
}
