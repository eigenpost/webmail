package oauth

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

// Client limits. A name is kept whole for the consent page; the connection made from it is cut
// to the connection name limit.
const (
	maxClientName   = 200
	maxRedirectURIs = 10
	maxURILength    = 2048
	maxClientIDLen  = 2048

	documentTimeout   = 5 * time.Second
	maxDocumentBytes  = 64 << 10
	documentTTL       = time.Hour
	documentFailedTTL = time.Minute
	maxCachedClients  = 1024
)

var (
	// ErrClientNotFound means no client has the id: not registered, or a metadata document that
	// can't be fetched or doesn't describe a usable client.
	ErrClientNotFound = errors.New("oauth: client not found")
	// errInvalidMetadata is a client's name or redirect URIs breaking the rules.
	errInvalidMetadata = errors.New("oauth: invalid client metadata")
	// errInvalidRedirectURI is a redirect URI that is neither https nor an http loopback one.
	errInvalidRedirectURI = errors.New("oauth: invalid redirect URI")
)

// Client is a web assistant that may ask to sign in.
type Client struct {
	ID           string
	Name         string
	RedirectURIs []string
	// Document reports a client known by the metadata document its id points at, rather than by
	// registering here.
	Document  bool
	CreatedAt time.Time
}

// ClientStore keeps registered clients. *PostgresClients implements it.
type ClientStore interface {
	// CreateClient stores c; CreatedAt is set by the store.
	CreateClient(ctx context.Context, c Client) (Client, error)
	// GetClient returns the registered client id, else ErrClientNotFound.
	GetClient(ctx context.Context, id string) (Client, error)
}

// DialFunc opens a network connection, as net.Dialer.DialContext does.
type DialFunc func(ctx context.Context, network, address string) (net.Conn, error)

// checkRedirectURI accepts an https URI, or an http one on a loopback host (a client running on
// the person's own machine, which picks its port when it starts). Fragments and user info are
// refused: the code must land exactly where the client said.
func checkRedirectURI(raw string) (*url.URL, error) {
	if raw == "" || len(raw) > maxURILength || strings.Contains(raw, "#") {
		return nil, errInvalidRedirectURI
	}
	u, err := url.Parse(raw)
	if err != nil || !u.IsAbs() || u.Opaque != "" || u.User != nil || u.Hostname() == "" {
		return nil, errInvalidRedirectURI
	}
	switch u.Scheme {
	case "https":
		return u, nil
	case "http":
		if isLoopbackHost(u.Hostname()) {
			return u, nil
		}
	}
	return nil, errInvalidRedirectURI
}

func isLoopbackHost(host string) bool {
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

// redirectAllowed reports whether requested is one of the client's redirect URIs: the same
// string, or for an http loopback URI the same but for the port.
func redirectAllowed(registered []string, requested string) bool {
	req, err := checkRedirectURI(requested)
	if err != nil {
		return false
	}
	for _, r := range registered {
		if r == requested {
			return true
		}
		if req.Scheme != "http" {
			continue
		}
		reg, err := checkRedirectURI(r)
		if err != nil || reg.Scheme != "http" {
			continue
		}
		if reg.Hostname() == req.Hostname() && reg.EscapedPath() == req.EscapedPath() &&
			reg.RawQuery == req.RawQuery && reg.ForceQuery == req.ForceQuery {
			return true
		}
	}
	return false
}

// cleanClientMetadata trims the name and checks it and the redirect URIs.
func cleanClientMetadata(name string, redirects []string) (string, []string, error) {
	name = strings.TrimSpace(name)
	if n := utf8.RuneCountInString(name); n < 1 || n > maxClientName || !utf8.ValidString(name) ||
		strings.ContainsFunc(name, unicode.IsControl) {
		return "", nil, fmt.Errorf("%w: client_name", errInvalidMetadata)
	}
	if len(redirects) < 1 || len(redirects) > maxRedirectURIs {
		return "", nil, fmt.Errorf("%w: redirect_uris", errInvalidMetadata)
	}
	for _, r := range redirects {
		if _, err := checkRedirectURI(r); err != nil {
			return "", nil, err
		}
	}
	return name, redirects, nil
}

// newClientID is a registered client's id: random, and never an https URL, so it can't be
// taken for a metadata document.
func newClientID() (string, error) {
	return randomToken(24)
}

// randomToken is n random bytes in unpadded base64url.
func randomToken(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("oauth: random: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// isDocumentID reports whether a client id names a metadata document.
func isDocumentID(id string) bool { return strings.HasPrefix(id, "https://") }

// checkDocumentURL accepts an https URL with a path, without user info or a fragment.
func checkDocumentURL(id string) error {
	if len(id) > maxClientIDLen || strings.Contains(id, "#") {
		return ErrClientNotFound
	}
	u, err := url.Parse(id)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Hostname() == "" || u.Path == "" {
		return ErrClientNotFound
	}
	return nil
}

// documents fetches client metadata documents and keeps each an hour. A failure is kept a
// minute, so a burst of sign-ins naming a broken document costs one fetch.
type documents struct {
	http *http.Client
	now  func() time.Time

	mu    sync.Mutex
	cache map[string]cachedDocument
}

type cachedDocument struct {
	client  Client
	err     error
	expires time.Time
}

// newDocuments fetches through dial, which must refuse private and loopback addresses. No
// proxy is used and no redirect followed: either would reach somewhere the dial didn't check,
// and a document must be served at its own id.
func newDocuments(dial DialFunc, now func() time.Time) *documents {
	transport := &http.Transport{
		Proxy:                 nil,
		DialContext:           dial,
		TLSHandshakeTimeout:   documentTimeout,
		ResponseHeaderTimeout: documentTimeout,
		MaxIdleConns:          8,
		IdleConnTimeout:       30 * time.Second,
		ForceAttemptHTTP2:     true,
	}
	return &documents{
		http: &http.Client{
			Transport: transport,
			Timeout:   documentTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		now:   now,
		cache: map[string]cachedDocument{},
	}
}

// get returns the client the document at id describes, else an error wrapping ErrClientNotFound.
func (d *documents) get(ctx context.Context, id string) (Client, error) {
	now := d.now()
	d.mu.Lock()
	if e, ok := d.cache[id]; ok && now.Before(e.expires) {
		d.mu.Unlock()
		return e.client, e.err
	}
	d.mu.Unlock()

	c, err := d.fetch(ctx, id)
	if err != nil && ctx.Err() != nil {
		// The person's request ended, which says nothing about the document.
		return Client{}, err
	}
	ttl := documentTTL
	if err != nil {
		err = fmt.Errorf("%w: %w", ErrClientNotFound, err)
		ttl = documentFailedTTL
	}
	d.mu.Lock()
	d.store(id, cachedDocument{client: c, err: err, expires: now.Add(ttl)}, now)
	d.mu.Unlock()
	return c, err
}

// store caches e, first dropping expired entries when the cache is full, then any one.
func (d *documents) store(id string, e cachedDocument, now time.Time) {
	if len(d.cache) >= maxCachedClients {
		for k, v := range d.cache {
			if !now.Before(v.expires) {
				delete(d.cache, k)
			}
		}
		for k := range d.cache {
			if len(d.cache) < maxCachedClients {
				break
			}
			delete(d.cache, k)
		}
	}
	d.cache[id] = e
}

type clientDocument struct {
	ClientID     string   `json:"client_id"`
	ClientName   string   `json:"client_name"`
	RedirectURIs []string `json:"redirect_uris"`
}

func (d *documents) fetch(ctx context.Context, id string) (Client, error) {
	if err := checkDocumentURL(id); err != nil {
		return Client{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, documentTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, id, nil)
	if err != nil {
		return Client{}, fmt.Errorf("oauth: client document: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := d.http.Do(req)
	if err != nil {
		return Client{}, fmt.Errorf("oauth: client document: %w", err)
	}
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxDocumentBytes+1))
	closeErr := resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Client{}, fmt.Errorf("oauth: client document: status %d", resp.StatusCode)
	}
	if err := errors.Join(readErr, closeErr); err != nil {
		return Client{}, fmt.Errorf("oauth: client document: %w", err)
	}
	if len(body) > maxDocumentBytes {
		return Client{}, errors.New("oauth: client document: larger than 64 KB")
	}
	var doc clientDocument
	if err := json.Unmarshal(body, &doc); err != nil {
		return Client{}, fmt.Errorf("oauth: client document: %w", err)
	}
	if doc.ClientID != id {
		return Client{}, errors.New("oauth: client document: client_id is not its own address")
	}
	name, redirects, err := cleanClientMetadata(doc.ClientName, doc.RedirectURIs)
	if err != nil {
		return Client{}, fmt.Errorf("oauth: client document: %w", err)
	}
	return Client{ID: id, Name: name, RedirectURIs: redirects, Document: true}, nil
}
