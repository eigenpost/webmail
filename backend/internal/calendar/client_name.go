package calendar

import (
	"net/http"

	"github.com/eigenpost/webmail/backend/internal/proxyproto"
	"github.com/eigenpost/webmail/backend/internal/version"
)

// WithClientAddressTo sends the address of the person a request is made for, as
// X-Forwarded-For, to the calendar hosts forwards accepts: those of a mail server that trusts
// the webmail with its visitors' addresses, so its limits and login history see the person
// rather than the webmail. Every other host never learns the address. Without it, no host does.
func WithClientAddressTo(forwards func(host string) bool) Option {
	return func(s *Service) { s.forwards = forwards }
}

// namedTransport names the webmail on every request, and the visitor to the hosts that
// accept it. The connections themselves are shared by everyone's requests to a host, so the
// visitor can only travel in a header, never in the connection.
type namedTransport struct {
	base http.RoundTripper
	// forwards reports whether a host is told the visitor's address; nil for none.
	forwards func(host string) bool
}

func (t namedTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	// A RoundTripper must leave the caller's request as it was.
	out := req.Clone(req.Context())
	out.Header.Set("User-Agent", version.UserAgent())
	out.Header.Del("X-Forwarded-For")
	if t.forwards != nil && t.forwards(req.URL.Hostname()) {
		if visitor := proxyproto.ClientFrom(req.Context()); visitor.IsValid() {
			out.Header.Set("X-Forwarded-For", visitor.Unmap().String())
		}
	}
	return t.base.RoundTrip(out)
}
