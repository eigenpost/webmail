package discovery

import (
	"context"
	"crypto/tls"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/eigenpost/webmail/backend/internal/config"
)

// maxAutoconfigBody caps an autoconfig document. Real ones are a few KiB.
const maxAutoconfigBody = 64 << 10

// maxCandidates caps how many servers of one kind a single source may name,
// so a hostile answer can't make discovery open hundreds of connections.
const maxCandidates = 8

// Fetcher downloads an autoconfig document.
type Fetcher interface {
	Fetch(ctx context.Context, url string) ([]byte, error)
}

// autoconfigURLs are the two places discovery looks for autoconfig, in order. No third-party
// lookup (Mozilla ISPDB): it would tell a third party every client's domain.
func autoconfigURLs(address, domain string) []string {
	return []string{
		"https://autoconfig." + domain + "/mail/config-v1.1.xml?emailaddress=" + url.QueryEscape(address),
		"https://" + domain + "/.well-known/autoconfig/mail/config-v1.1.xml",
	}
}

// httpFetcher fetches over HTTPS through the safe dialer: no proxy (a proxy
// would make the connection on our behalf, past the guard), no redirects,
// a body cap and a timeout.
type httpFetcher struct {
	client *http.Client
}

// newHTTPFetcher builds the fetcher. dial is the guarded dialer in
// production; tlsConfig is nil there (system roots).
func newHTTPFetcher(dial func(ctx context.Context, network, address string) (net.Conn, error), tlsConfig *tls.Config) *httpFetcher {
	transport := &http.Transport{
		Proxy:                  nil, // never: a proxy would connect past the guard
		DialContext:            dial,
		TLSClientConfig:        tlsConfig,
		TLSHandshakeTimeout:    5 * time.Second,
		ResponseHeaderTimeout:  5 * time.Second,
		MaxResponseHeaderBytes: 16 << 10,
		DisableKeepAlives:      true,
	}
	return &httpFetcher{client: &http.Client{
		Transport: transport,
		Timeout:   10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}}
}

// errTooLarge reports an autoconfig document over maxAutoconfigBody.
var errTooLarge = errors.New("discovery: autoconfig document too large")

func (f *httpFetcher) Fetch(ctx context.Context, rawURL string) ([]byte, error) {
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme != "https" {
		return nil, fmt.Errorf("discovery: fetch: %q is not an https URL", rawURL)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, fmt.Errorf("discovery: fetch: %w", err)
	}
	req.Header.Set("Accept", "application/xml, text/xml")
	resp, err := f.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("discovery: fetch: %w", err)
	}
	body, readErr := readCapped(resp.Body, maxAutoconfigBody)
	if cerr := resp.Body.Close(); cerr != nil && readErr == nil {
		readErr = cerr
	}
	if resp.StatusCode != http.StatusOK {
		// A redirect lands here too: it is never followed.
		return nil, fmt.Errorf("discovery: fetch %s: status %d", u.Host, resp.StatusCode)
	}
	if readErr != nil {
		return nil, fmt.Errorf("discovery: fetch %s: %w", u.Host, readErr)
	}
	return body, nil
}

func readCapped(r io.Reader, limit int64) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, errTooLarge
	}
	return b, nil
}

// autoconfigDoc is the part of the Mozilla autoconfig format
// (config-v1.1.xml) discovery reads.
type autoconfigDoc struct {
	XMLName  xml.Name `xml:"clientConfig"`
	Provider []struct {
		Incoming []acServer `xml:"incomingServer"`
		Outgoing []acServer `xml:"outgoingServer"`
	} `xml:"emailProvider"`
}

type acServer struct {
	Type       string `xml:"type,attr"`
	Hostname   string `xml:"hostname"`
	Port       string `xml:"port"`
	SocketType string `xml:"socketType"`
	Username   string `xml:"username"`
}

// candidate is one server a source names, with the username form its
// source asks for.
type candidate struct {
	endpoint config.Endpoint
	username config.UsernameForm
}

// parseAutoconfig returns the IMAP and SMTP servers an autoconfig document
// names, in document order. Only type imap / smtp with socketType SSL (tls)
// or STARTTLS (starttls) are kept: plain is ignored. The username is the
// local part when it is %EMAILLOCALPART%, otherwise the full address.
func parseAutoconfig(data []byte) (imapC, smtpC []candidate, err error) {
	var doc autoconfigDoc
	dec := xml.NewDecoder(strings.NewReader(string(data)))
	dec.Strict = true
	if err := dec.Decode(&doc); err != nil {
		return nil, nil, fmt.Errorf("discovery: autoconfig: %w", err)
	}
	for _, p := range doc.Provider {
		for _, s := range p.Incoming {
			if c, ok := acCandidate(s, "imap"); ok && len(imapC) < maxCandidates {
				imapC = append(imapC, c)
			}
		}
		for _, s := range p.Outgoing {
			if c, ok := acCandidate(s, "smtp"); ok && len(smtpC) < maxCandidates {
				smtpC = append(smtpC, c)
			}
		}
	}
	return imapC, smtpC, nil
}

func acCandidate(s acServer, kind string) (candidate, bool) {
	if !strings.EqualFold(strings.TrimSpace(s.Type), kind) {
		return candidate{}, false
	}
	var mode config.TLSMode
	switch strings.ToUpper(strings.TrimSpace(s.SocketType)) {
	case "SSL", "TLS":
		mode = config.TLS
	case "STARTTLS":
		mode = config.StartTLS
	default:
		return candidate{}, false
	}
	host, ok := cleanHost(s.Hostname)
	if !ok {
		return candidate{}, false
	}
	port, err := strconv.Atoi(strings.TrimSpace(s.Port))
	if err != nil || port < 1 || port > 65535 {
		return candidate{}, false
	}
	form := config.UsernameEmail
	if strings.TrimSpace(s.Username) == "%EMAILLOCALPART%" {
		form = config.UsernameLocalPart
	}
	return candidate{endpoint: config.Endpoint{Host: host, Port: port, TLS: mode}, username: form}, true
}

// cleanHost lower-cases a host name from DNS or a document, drops a
// trailing dot and rejects anything that isn't a plain host name.
func cleanHost(h string) (string, bool) {
	h = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(h), "."))
	if h == "" || len(h) > 253 {
		return "", false
	}
	for _, r := range h {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-', r == '.':
		default:
			return "", false
		}
	}
	return h, true
}
