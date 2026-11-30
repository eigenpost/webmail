package brand

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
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

// Row is one domain's brand as the dashboard stored it.
type Row struct {
	Domain   string
	Name     string
	Accent   string // "" for none
	Radius   string // "" for none
	Logo     []byte // nil for none
	LogoType string
	// UpdatedAt and UpdatedBy say when and by whom; UpdatedBy is "" once
	// that user is gone.
	UpdatedAt time.Time
	UpdatedBy string
}

// Rows keeps the dashboard's brands. *PostgresRows is the one the server uses.
type Rows interface {
	ListBrands(ctx context.Context) ([]Row, error)
	PutBrand(ctx context.Context, row Row) error
	// DeleteBrand reports whether there was a row to delete.
	DeleteBrand(ctx context.Context, domain string) (bool, error)
}

// ErrNoBrand means the domain has no dashboard brand.
var ErrNoBrand = errors.New("brand: no brand set in the dashboard")

// Origin says where a domain's brand comes from.
type Origin string

// The sources, in the order they win.
const (
	SourceDashboard Origin = "dashboard"
	SourceFile      Origin = "file"
	SourceNone      Origin = "none"
)

// Store serves each domain's brand: the dashboard's row over the operator
// file's entry. The rows live in memory, read again after each change, so a
// change shows on the next page load without a restart.
type Store struct {
	file *config.Config

	mu     sync.RWMutex
	rows   Rows
	brands map[string]*config.Brand // by domain
	stored map[string]Row           // by domain
	logos  map[string]Row           // by the logo's content hash
}

// NewStore serves the file's brands until Open gives it the dashboard's.
func NewStore(file *config.Config) *Store {
	return &Store{file: file, brands: map[string]*config.Brand{}, stored: map[string]Row{}, logos: map[string]Row{}}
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
	s.mu.RLock()
	rows := s.rows
	s.mu.RUnlock()
	if rows == nil {
		return nil
	}
	list, err := rows.ListBrands(ctx)
	if err != nil {
		return fmt.Errorf("brand: read the dashboard's brands: %w", err)
	}
	brands, stored, logos := map[string]*config.Brand{}, map[string]Row{}, map[string]Row{}
	for _, row := range list {
		logoURL := ""
		if len(row.Logo) > 0 {
			hash := logoHash(row.Logo)
			logoURL = "/brand/logo/" + hash
			logos[hash] = row
		}
		b, err := config.DashboardBrand(row.Domain, row.Name, row.Accent, row.Radius, logoURL)
		if err != nil {
			// The row was checked when it was saved; one that no longer
			// passes (the rules changed) falls back to the file's brand.
			slog.Default().WarnContext(ctx, "brand: a dashboard brand no longer passes its checks; the file's is served", "domain", row.Domain, "error", err)
			continue
		}
		brands[row.Domain], stored[row.Domain] = b, row
	}
	s.mu.Lock()
	s.brands, s.stored, s.logos = brands, stored, logos
	s.mu.Unlock()
	return nil
}

func logoHash(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:16])
}

// Put stores row as the domain's brand and serves it at once. The caller has
// checked its fields (config.BrandFieldsValid) and logo (CheckLogo).
func (s *Store) Put(ctx context.Context, row Row) error {
	if _, err := config.DashboardBrand(row.Domain, row.Name, row.Accent, row.Radius, ""); err != nil {
		return err
	}
	s.mu.RLock()
	rows := s.rows
	s.mu.RUnlock()
	if rows == nil {
		return errors.New("brand: no database to keep the brand in")
	}
	if err := rows.PutBrand(ctx, row); err != nil {
		return fmt.Errorf("brand: save: %w", err)
	}
	return s.reload(ctx)
}

// Delete removes the domain's dashboard brand, so the file's serves again.
func (s *Store) Delete(ctx context.Context, domain string) error {
	s.mu.RLock()
	rows := s.rows
	s.mu.RUnlock()
	if rows == nil {
		return ErrNoBrand
	}
	found, err := rows.DeleteBrand(ctx, domain)
	if err != nil {
		return fmt.Errorf("brand: delete: %w", err)
	}
	if !found {
		return ErrNoBrand
	}
	return s.reload(ctx)
}

// Stored returns the domain's dashboard row, for keeping its logo on an edit.
func (s *Store) Stored(domain string) (Row, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	row, ok := s.stored[domain]
	return row, ok
}

// Served returns the domain's brand and where it comes from.
func (s *Store) Served(domain string) (*config.Brand, Origin) {
	s.mu.RLock()
	b := s.brands[domain]
	s.mu.RUnlock()
	if b != nil {
		return b, SourceDashboard
	}
	if b := s.file.BrandFor(domain); b != nil {
		return b, SourceFile
	}
	return nil, SourceNone
}

// BrandFor returns the brand of a mail domain, nil for none.
func (s *Store) BrandFor(domain string) *config.Brand {
	b, _ := s.Served(strings.ToLower(domain))
	return b
}

// BrandForHost returns the brand of the address at host: the dashboard's
// brand for the host's domain or the closest domain it is under (the brand
// of example.com shows at mail.example.com), else the file's for an entry
// whose webmail address is at host.
func (s *Store) BrandForHost(host string) *config.Brand {
	name := strings.ToLower(host)
	if h, _, ok := strings.Cut(name, ":"); ok {
		name = h
	}
	s.mu.RLock()
	for d := name; d != ""; {
		if b := s.brands[d]; b != nil {
			s.mu.RUnlock()
			return b
		}
		_, rest, ok := strings.Cut(d, ".")
		if !ok || !strings.Contains(rest, ".") {
			break
		}
		d = rest
	}
	s.mu.RUnlock()
	return s.file.BrandForHost(host)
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
