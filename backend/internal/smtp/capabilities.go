package smtp

import "context"

// knownExtensions is the set of ESMTP extension names Capabilities probes
// for via the connected client's EHLO response (go-smtp's *gosmtp.Client
// only exposes per-name lookups via Extension(), not the full raw set, so
// this package enumerates the extensions callers plausibly care about
// rather than reflecting into the client's private extension map).
var knownExtensions = []string{
	"8BITMIME",
	"AUTH",
	"STARTTLS",
	"SIZE",
	"PIPELINING",
	"SMTPUTF8",
	"ENHANCEDSTATUSCODES",
	"DSN",
	"CHUNKING",
	"REQUIRETLS",
}

// capabilities connects to cfg (mirroring connect()'s error taxonomy —
// ErrUnavailable/ErrReauthRequired) and reports the ESMTP extension set
// observed in the EHLO response, e.g. {"8BITMIME": true, "AUTH": true}.
// Mirrors internal/imap.Engine.Capabilities for API-layer diagnostics
// (S015, sender.go's doc comment).
func capabilities(ctx context.Context, cfg SMTPConfig) (map[string]bool, error) {
	client, err := connect(ctx, cfg)
	if err != nil {
		return nil, err
	}
	defer client.Close()

	caps := make(map[string]bool, len(knownExtensions))
	for _, ext := range knownExtensions {
		if ok, _ := client.Extension(ext); ok {
			caps[ext] = true
		}
	}
	return caps, nil
}
