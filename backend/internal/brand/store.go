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
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/imapio/webmail/backend/internal/config"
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
	ID       string
	Name     string
	Accent   string // "" for none
	Radius   string // "" for none
	Logo     []byte // nil for none
	LogoType string
	// UpdatedAt and UpdatedBy say when and by whom; UpdatedBy is "" once
	// that user is gone.
	UpdatedAt time.Time
	UpdatedBy string
	// Hosts, Domains and Users are the web addresses, mail domains and
	// sign-in addresses the brand is given to, lower case and sorted.
	Hosts, Domains, Users []string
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

// ErrFromFile means the brand comes from the operator file and can't be
// changed in the dashboard.
var ErrFromFile = errors.New("brand: the brand comes from the operator file")

// Origin says where a brand comes from.
type Origin string

// The sources a brand comes from.
const (
	SourceDashboard Origin = "dashboard"
	SourceFile      Origin = "file"
)

// fileIDPrefix starts the id of a file brand, followed by its entry's place
// in the file. Dashboard ids are UUIDs, so the two never meet.
const fileIDPrefix = "file-"

// Listed is a brand as the dashboard lists it.
type Listed struct {
	ID     string
	Source Origin
	Brand  *config.Brand
	// Hosts, Domains and Users are what it is given to; a file brand's are
	// its entry's, and it has no users.
	Hosts, Domains, Users []string
}

// Store serves the brands: the dashboard's over the operator file's. The
// most specific wins: a person's own, then their mail domain's, then the
// host's. The rows live in memory, read again after each change, so a change
// shows on the next page load without a restart.
type Store struct {
	file *config.Config

	mu      sync.RWMutex
	rows    Rows
	stored  []Row                    // in name order
	brands  map[string]*config.Brand // by id
	hosts   map[string]string        // host to brand id
	domains map[string]string        // domain to brand id
	users   map[string]string        // sign-in address to brand id
	logos   map[string]Row           // by the logo's content hash
}

// NewStore serves the file's brands until Open gives it the dashboard's.
func NewStore(file *config.Config) *Store {
	return &Store{
		file: file, brands: map[string]*config.Brand{}, hosts: map[string]string{},
		domains: map[string]string{}, users: map[string]string{}, logos: map[string]Row{},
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
	brands, logos := map[string]*config.Brand{}, map[string]Row{}
	hosts, domains, users := map[string]string{}, map[string]string{}, map[string]string{}
	stored := make([]Row, 0, len(list))
	for _, row := range list {
		stored = append(stored, row)
		logoURL := ""
		if len(row.Logo) > 0 {
			hash := logoHash(row.Logo)
			logoURL = "/brand/logo/" + hash
			logos[hash] = row
		}
		b, err := config.DashboardBrand(row.Name, row.Name, row.Accent, row.Radius, logoURL)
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
	s.stored, s.brands, s.hosts, s.domains, s.users, s.logos = stored, brands, hosts, domains, users, logos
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

// IsFileID reports whether id names a brand from the operator file.
func IsFileID(id string) bool { return strings.HasPrefix(id, fileIDPrefix) }

// fileNameTaken reports whether a file brand is called name, in any case.
func (s *Store) fileNameTaken(name string) bool {
	for _, fb := range s.file.FileBrands() {
		if strings.EqualFold(fb.Brand.Name, name) {
			return true
		}
	}
	return false
}

// Create stores row as a new brand, given to nothing yet, serves it at once
// and returns its id. The caller has checked its fields
// (config.BrandFieldsValid) and logo (CheckLogo).
func (s *Store) Create(ctx context.Context, row Row) (string, error) {
	if _, err := config.DashboardBrand(row.Name, row.Name, row.Accent, row.Radius, ""); err != nil {
		return "", err
	}
	rows := s.database()
	if rows == nil {
		return "", errors.New("brand: no database to keep the brand in")
	}
	if s.fileNameTaken(row.Name) {
		return "", ErrNameTaken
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
	if IsFileID(row.ID) {
		return ErrFromFile
	}
	if _, err := config.DashboardBrand(row.Name, row.Name, row.Accent, row.Radius, ""); err != nil {
		return err
	}
	rows := s.database()
	if rows == nil {
		return ErrNoBrand
	}
	if s.fileNameTaken(row.Name) {
		return ErrNameTaken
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
	if IsFileID(id) {
		return ErrFromFile
	}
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
	if IsFileID(id) {
		return ErrFromFile
	}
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

// List returns every brand: the dashboard's in name order, then the file's
// in the file's order.
func (s *Store) List() []Listed {
	s.mu.RLock()
	out := make([]Listed, 0, len(s.stored))
	for _, row := range s.stored {
		b := s.brands[row.ID]
		if b == nil {
			continue
		}
		out = append(out, Listed{
			ID: row.ID, Source: SourceDashboard, Brand: b,
			Hosts: nonNil(row.Hosts), Domains: nonNil(row.Domains), Users: nonNil(row.Users),
		})
	}
	s.mu.RUnlock()
	for _, fb := range s.file.FileBrands() {
		out = append(out, Listed{
			ID: fileIDPrefix + strconv.Itoa(fb.Entry), Source: SourceFile, Brand: fb.Brand,
			Hosts: fb.Hosts, Domains: fb.Domains, Users: []string{},
		})
	}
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

// BrandFor returns the brand of a mail domain, nil for none: the dashboard
// brand given that domain, else the file's.
func (s *Store) BrandFor(domain string) *config.Brand {
	domain = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(domain)), ".")
	s.mu.RLock()
	b := s.brands[s.domains[domain]]
	s.mu.RUnlock()
	if b != nil {
		return b
	}
	return s.file.BrandFor(domain)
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
// the dashboard brand given that host, else the file's for an entry whose
// webmail address is at host, else the dashboard brand of the longest mail
// domain the host is or is under, so a domain's people see its brand on its
// sign-in page (example.com's at mail.example.com) without listing each host.
func (s *Store) BrandForHost(host string) *config.Brand {
	name := strings.TrimSuffix(strings.ToLower(host), ".")
	if h, _, ok := strings.Cut(name, ":"); ok {
		name = h
	}
	s.mu.RLock()
	b := s.brands[s.hosts[name]]
	s.mu.RUnlock()
	if b != nil {
		return b
	}
	if b := s.file.BrandForHost(host); b != nil {
		return b
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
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
	row, ok := s.logos[hash]
	s.mu.RUnlock()
	if ok {
		return row.Logo, row.LogoType, true
	}
	return s.file.BrandLogo(hash)
}

// BrandIcon returns a file brand's app icon; the dashboard sets none.
func (s *Store) BrandIcon(hash string) ([]byte, bool) { return s.file.BrandIcon(hash) }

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
