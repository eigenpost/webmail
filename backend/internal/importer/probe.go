package importer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// The kinds of source server the import tells apart.
const (
	ServerStalwart = "stalwart"
	ServerDovecot  = "dovecot"
	ServerUnknown  = "unknown"
)

// probeTimeout bounds a whole probe of a source.
const probeTimeout = 10 * time.Second

// ErrUnreachable is a source whose IMAP server can't be reached.
var ErrUnreachable = errors.New("importer: the source can't be reached")

// Probe is what a source shows without anyone signing in.
type Probe struct {
	// Server is ServerStalwart, ServerDovecot or ServerUnknown.
	Server string
	// Sieve is whether ManageSieve answers where the import would look.
	Sieve bool
	// Contacts is the CardDAV address the source publishes, "" for none.
	Contacts string
}

// serverOf names a server from what it says about itself, "" when it names
// neither kind.
func serverOf(text string) string {
	text = strings.ToLower(text)
	switch {
	case strings.Contains(text, "stalwart"):
		return ServerStalwart
	case strings.Contains(text, "dovecot"):
		return ServerDovecot
	}
	return ""
}

// serverKind connects to the source's IMAP without signing in and names the
// server: from its ID answer, else its greeting. A source that can't be
// reached is ErrUnreachable.
func (im *Importer) serverKind(ctx context.Context, src Source) (string, error) {
	s, err := open(ctx, im.DialSource, src.imap(), im.logger())
	if err != nil {
		return "", errors.Join(ErrUnreachable, err)
	}
	defer func() {
		if err := s.close(); err != nil {
			im.logger().Debug("import: closing the probe connection", "error", err)
		}
	}()
	// Asked even when the greeting doesn't offer it: a greeting's
	// capabilities may be short, and a server without ID only refuses it.
	id, err := s.client.ID(nil).Wait()
	switch {
	case err != nil:
		// The greeting may still name it.
		im.logger().Debug("import: the source refused ID", "error", err)
	case id != nil:
		if kind := serverOf(id.Name + " " + id.Vendor + " " + id.SupportURL); kind != "" {
			return kind, nil
		}
	}
	if kind := serverOf(s.greeting.text()); kind != "" {
		return kind, nil
	}
	return ServerUnknown, nil
}

// ResolveForm settles a master login whose form is FormAuto by asking the
// source what it is: Stalwart signs in as target%master; Dovecot tries
// authzid first, then target*master when that is refused. Any other request
// comes back as it was. A source that can't be named fails with
// ErrFormUnknown, one that can't be reached with ErrSourceUnavailable.
func (im *Importer) ResolveForm(ctx context.Context, req Request) (Request, error) {
	if req.Login.Kind != KindMaster || req.Login.Form != FormAuto {
		return req, nil
	}
	kind, err := im.serverKind(ctx, req.Source)
	if err != nil {
		return req, fail(ErrSourceUnavailable, err)
	}
	switch kind {
	case ServerStalwart:
		req.Login.Form = FormPercent
	case ServerDovecot:
		req.Login.Form, req.Login.fallback = FormAuthzID, FormAsterisk
	default:
		return req, fail(ErrFormUnknown, fmt.Errorf("import: the source at %s names no server the import knows", req.Source.Host))
	}
	return req, nil
}

// Settled is req for the mailboxes after p: once one signed in with a form,
// the rest use that form without reading the source or trying another first.
func (r Request) Settled(p MailboxProgress) Request {
	if p.Form != "" && (r.Login.fallback != "" || r.Login.Form == FormAuto) {
		r.Login.Form, r.Login.fallback = p.Form, ""
	}
	return r
}

// NormalizeSource checks a source's address as Normalize does.
func NormalizeSource(src Source) (Source, error) {
	r, err := Normalize(Request{Source: src})
	var field *FieldError
	if errors.As(err, &field) && strings.HasPrefix(field.Field, "source.") {
		return r.Source, err
	}
	return r.Source, nil
}

// Probe looks at a source without signing in: which server it is, whether
// its ManageSieve answers where the import would look, and where it
// publishes CardDAV. It takes at most probeTimeout. A source whose IMAP
// can't be reached is ErrUnreachable.
func (im *Importer) Probe(ctx context.Context, src Source) (Probe, error) {
	src, err := NormalizeSource(src)
	if err != nil {
		return Probe{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	var (
		wg       sync.WaitGroup
		out      Probe
		kindErr  error
		sieveOK  bool
		contacts string
	)
	wg.Go(func() { out.Server, kindErr = im.serverKind(ctx, src) })
	wg.Go(func() { sieveOK = im.sieveAnswers(ctx, src) })
	wg.Go(func() { contacts = im.wellKnownCardDAV(ctx, src.Host) })
	wg.Wait()
	if kindErr != nil {
		return Probe{}, kindErr
	}
	out.Sieve, out.Contacts = sieveOK, contacts
	return out, nil
}

// sieveAnswers is whether ManageSieve answers where the import would look
// for the source's: never where it wouldn't look, nor without a bundled
// ManageSieve to copy filters to.
func (im *Importer) sieveAnswers(ctx context.Context, src Source) bool {
	if im.TargetSieve == nil {
		return false
	}
	ep := src.sieveDiscovered()
	if !im.mayLookFor(src, ep) {
		return false
	}
	if err := im.sieve().Probe(ctx, sieveConfig(ep, im.DialSource, credential{})); err != nil {
		im.logger().Debug("import: no ManageSieve at the source", "error", err)
		return false
	}
	return true
}

// wellKnownCardDAV asks the source's web server where its CardDAV is, at
// /.well-known/carddav, and returns it, or "" when it publishes none. Only an
// address on the same host is taken: the import sends the login there.
func (im *Importer) wellKnownCardDAV(ctx context.Context, host string) string {
	base := &url.URL{Scheme: "https", Host: host, Path: "/.well-known/carddav"}
	if strings.Contains(host, ":") {
		base.Host = "[" + host + "]"
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if im.DialSource != nil {
		transport.DialContext = im.DialSource
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{
		Transport: transport,
		// The redirect is the answer, not something to follow.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	req, err := http.NewRequestWithContext(ctx, "PROPFIND", base.String(), nil)
	if err != nil {
		im.logger().Debug("import: CardDAV lookup", "error", err)
		return ""
	}
	req.Header.Set("Depth", "0")
	resp, err := client.Do(req)
	if err != nil {
		im.logger().Debug("import: no CardDAV at the source", "error", err)
		return ""
	}
	defer func() {
		if _, err := io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10)); err != nil {
			im.logger().Debug("import: reading the CardDAV answer", "error", err)
		}
		if err := resp.Body.Close(); err != nil {
			im.logger().Debug("import: closing the CardDAV answer", "error", err)
		}
	}()
	switch resp.StatusCode {
	case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther, http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
		loc, err := resp.Location()
		if err != nil || (loc.Scheme != "https" && loc.Scheme != "http") || !strings.EqualFold(hostName(loc.Hostname()), hostName(host)) {
			return ""
		}
		loc.User, loc.Fragment, loc.RawQuery = nil, "", ""
		return loc.String()
	case http.StatusMultiStatus, http.StatusUnauthorized:
		// CardDAV answers here itself.
		return base.String()
	}
	return ""
}
