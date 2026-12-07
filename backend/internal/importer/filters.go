package importer

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"strings"

	"github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/eigenpost/webmail/backend/internal/sieve"
)

// SieveClient is the ManageSieve an import speaks to either side.
type SieveClient interface {
	// Probe reads the server's greeting without signing in.
	Probe(ctx context.Context, cfg sieve.SieveConfig) error
	ListScripts(ctx context.Context, cfg sieve.SieveConfig) ([]sieve.ScriptSummary, error)
	GetScript(ctx context.Context, cfg sieve.SieveConfig, name string) (sieve.SieveScript, error)
	PutScript(ctx context.Context, cfg sieve.SieveConfig, name, content string) error
	SetActive(ctx context.Context, cfg sieve.SieveConfig, name string) error
}

// sieveClient is the sieve package's client as a SieveClient.
type sieveClient struct {
	*sieve.Client
}

func (c sieveClient) Probe(ctx context.Context, cfg sieve.SieveConfig) error {
	return sieve.Probe(ctx, cfg.Dial, cfg.Host, cfg.Port, cfg.TLSMode)
}

func (im *Importer) sieve() SieveClient {
	if im.Sieve != nil {
		return im.Sieve
	}
	return sieveClient{&sieve.Client{Logger: im.logger()}}
}

func sieveConfig(ep Endpoint, dial DialFunc, cred credential) sieve.SieveConfig {
	cfg := sieve.SieveConfig{
		Host: ep.Host, Port: ep.Port, TLSMode: imap.TLSMode(ep.TLS),
		Username: cred.username, Secret: cred.password, AuthzID: cred.authzid,
	}
	if dial != nil {
		cfg.Dial = imap.DialFunc(dial)
	}
	return cfg
}

// errNoSieve is a source with no ManageSieve server where one was looked for.
var errNoSieve = errors.New("import: no ManageSieve at the source")

// errSieveNotLooked is a source whose ManageSieve isn't looked for, because
// where it would be is this machine.
var errSieveNotLooked = errors.New("import: the source's ManageSieve isn't looked for on this machine")

// filters copies the mailbox's Sieve scripts into the bundled server, signed
// in at the source as for IMAP, and makes the one active there active here.
// It never fails the mailbox: the mail is in by now. A script the bundled
// server refuses (an extension it lacks, say) is named in FiltersRefused; any
// other trouble is ErrFiltersFailed, and the next run tries again. A script
// already there with the same content is left alone.
func (r *run) filters(ctx context.Context, log *slog.Logger) error {
	if r.im.TargetSieve == nil {
		return nil
	}
	err := r.copyFilters(ctx, log)
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.Is(err, errNoSieve), errors.Is(err, errSieveNotLooked):
		log.Debug("import: no filters copied", "error", err)
	case err != nil:
		log.Warn("import: copying filters failed", "error", err)
		r.p.Error = ErrFiltersFailed
		r.report()
	}
	return nil
}

func (r *run) copyFilters(ctx context.Context, log *slog.Logger) error {
	client := r.im.sieve()
	srcEndpoint := r.req.Source.Sieve
	if srcEndpoint == nil {
		discovered := r.req.Source.sieveDiscovered()
		if !r.im.mayLookFor(r.req.Source, discovered) {
			return errSieveNotLooked
		}
		srcEndpoint = &discovered
		// Not every server has ManageSieve: one that doesn't answer is no failure.
		if err := client.Probe(ctx, sieveConfig(discovered, r.im.DialSource, credential{})); err != nil {
			return errors.Join(errNoSieve, err)
		}
	}
	src := sieveConfig(*srcEndpoint, r.im.DialSource, r.req.Login.credential(r.address))
	dst := sieveConfig(*r.im.TargetSieve, r.im.DialTarget, credential{username: r.address, password: r.target.password})

	scripts, err := client.ListScripts(ctx, src)
	if err != nil {
		return err
	}
	there := map[string]bool{}
	dstActive := ""
	if len(scripts) > 0 {
		have, err := client.ListScripts(ctx, dst)
		if err != nil {
			return err
		}
		for _, s := range have {
			there[s.Name] = true
			if s.Active {
				dstActive = s.Name
			}
		}
	}
	copied := 0
	refused := []string{}
	active := ""
	for _, s := range scripts {
		script, err := client.GetScript(ctx, src, s.Name)
		if err != nil {
			return err
		}
		if there[s.Name] {
			current, err := client.GetScript(ctx, dst, s.Name)
			if err != nil {
				return err
			}
			if current.Content == script.Content {
				copied++
				if s.Active {
					active = s.Name
				}
				continue
			}
		}
		err = client.PutScript(ctx, dst, s.Name, script.Content)
		var rejected *sieve.ScriptRejected
		switch {
		case errors.As(err, &rejected):
			// The server's reason may quote the script; only the name goes on.
			log.Info("import: the bundled server refused a script", "script", s.Name)
			refused = append(refused, s.Name)
			continue
		case err != nil:
			return err
		}
		copied++
		if s.Active {
			active = s.Name
		}
	}
	if active != "" && active != dstActive {
		if err := client.SetActive(ctx, dst, active); err != nil {
			return err
		}
	}
	r.p.Filters, r.p.FiltersRefused = &copied, refused
	r.report()
	return nil
}

// mayLookFor is whether the source's ManageSieve may be looked for at ep. A
// source on this machine (a server moved here) is never looked for, nor is
// the bundled server's own ManageSieve: there the source's login would be
// tried at the bundled server, and the operator names the source's
// ManageSieve instead.
func (im *Importer) mayLookFor(src Source, ep Endpoint) bool {
	if loopback(src.Host) {
		return false
	}
	bundled := im.TargetSieve
	if ep.Port != bundled.Port {
		return true
	}
	host := hostName(ep.Host)
	if loopback(host) {
		return false
	}
	for _, h := range []string{bundled.Host, im.Target.Host} {
		if hostName(h) == host {
			return false
		}
	}
	return true
}

// hostName is host compared by name: lower case, with no trailing dot or
// brackets around an IPv6 address.
func hostName(host string) string {
	host = strings.TrimSuffix(strings.Trim(strings.TrimSpace(host), "[]"), ".")
	return strings.ToLower(host)
}

// loopback is whether host names this machine: localhost or a loopback
// address.
func loopback(host string) bool {
	host = hostName(host)
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
