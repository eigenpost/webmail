package push

import (
	"errors"
	"net"
	"net/url"
	"strings"
)

// ErrEndpointRefused means a subscription's endpoint isn't on a known push
// service. The server POSTs to whatever endpoint a client registers, so
// without this list push would let anyone make it send requests to any
// address, internal ones included.
var ErrEndpointRefused = errors.New("push: endpoint refused")

var exactPushHosts = map[string]bool{
	"fcm.googleapis.com":                true,
	"updates.push.services.mozilla.com": true,
}

var pushHostSuffixes = []string{".push.apple.com", ".notify.windows.com"}

// CheckEndpoint reports whether raw is an https URL on one of the browser
// push services.
func CheckEndpoint(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return ErrEndpointRefused
	}
	if u.Scheme != "https" || u.User != nil || u.Opaque != "" {
		return ErrEndpointRefused
	}
	if p := u.Port(); p != "" && p != "443" {
		return ErrEndpointRefused
	}
	// Host names are case-insensitive; compare them in one case.
	host := strings.ToLower(u.Hostname())
	if host == "" || net.ParseIP(host) != nil {
		return ErrEndpointRefused
	}
	if exactPushHosts[host] {
		return nil
	}
	for _, suffix := range pushHostSuffixes {
		// The label before the suffix must be real, so ".push.apple.com"
		// alone doesn't pass.
		if strings.HasSuffix(host, suffix) && len(host) > len(suffix) {
			return nil
		}
	}
	return ErrEndpointRefused
}
