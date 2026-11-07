package main

import (
	"github.com/imapio/imapio/backend/internal/auth"
	"github.com/imapio/imapio/backend/internal/config"
	"github.com/imapio/imapio/backend/internal/imap"
	"github.com/imapio/imapio/backend/internal/proxyproto"
)

// dialPolicy decides how every mail-server connection is dialled (specs/016
// R3): a host the operator configuration names (a `servers` entry's or the
// `default`'s IMAP, SMTP or Sieve host) directly, so it may be on a private network
// like the dev Greenmail; every other host through guarded, which refuses
// loopback, private and link-local addresses at connect time, whether the
// host was discovered or typed into the add-account form. It is the one
// place this decision is made: sign-in, add-account and credential checks
// (through the auth service), the IMAP pool and live watches, send and
// Sieve all take their dialer from it. A host marked proxyProtocol also gets
// the client address first (specs/025).
func dialPolicy(cfg *config.Config, guarded imap.DialFunc) auth.DialPolicy {
	return func(host string) imap.DialFunc {
		if cfg.TrustedHost(host) {
			if cfg.ProxyProtocolHost(host) {
				return imap.DialFunc(proxyproto.Dial(nil))
			}
			return nil
		}
		return guarded
	}
}
