// Package discovery finds the IMAP and SMTP servers for an email address:
// the operator's configured servers first (a `servers` entry, then the
// bundled mail server for a domain it serves, then `default`), then
// Mozilla autoconfig on the domain itself, RFC 6186 SRV records and
// conventional host names, each discovered server checked by reading its
// greeting.
//
// Discovery connects only to public addresses: the autoconfig fetch and
// every probe go through SafeDialer, which checks the address it is about to
// connect to after DNS resolution, follows no HTTP redirects and uses no
// proxy. Configured servers are trusted and never probed. No third-party
// lookup service is used.
package discovery
