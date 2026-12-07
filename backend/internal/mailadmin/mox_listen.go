package mailadmin

import (
	"context"
	"errors"
	"net/netip"
	"strings"
)

// MoxListening is where mox takes connections, as its configuration says.
type MoxListening struct {
	// Addresses are the specific addresses its listeners are reached at: a
	// listener's NAT addresses when it names them, else those it listens on.
	// Private and loopback ones are included; callers pick.
	Addresses []netip.Addr
	// Anywhere is set when a listener listens on every address of the machine
	// (0.0.0.0 or ::), which the configuration then doesn't name.
	Anywhere bool
}

// Listening reads the listeners from mox's own configuration file, which it
// answers as text. Reading it waits on nothing else: the blocklist status,
// which also lists the server's addresses, looks each one up in DNS first.
func (m *Mox) Listening(ctx context.Context) (MoxListening, error) {
	var answer [4]string
	if err := m.call(ctx, "ConfigFiles", nil, &answer); err != nil {
		return MoxListening{}, err
	}
	return parseListening(answer[2])
}

// parseListening finds Listeners in mox.conf: a top-level key whose children,
// one tab in, are the listeners, each with IPs and NATIPs lists two tabs in
// and their items three.
func parseListening(conf string) (MoxListening, error) {
	type listener struct{ ips, nat []string }
	var listeners []*listener
	var current *listener
	inListeners, found := false, false
	key := ""
	for _, line := range strings.Split(conf, "\n") {
		line = strings.TrimRight(line, " \t\r")
		body := strings.TrimLeft(line, "\t")
		if body == "" || strings.HasPrefix(body, "#") {
			continue
		}
		switch depth := len(line) - len(body); {
		case depth == 0:
			inListeners = body == "Listeners:"
			found = found || inListeners
		case !inListeners:
		case depth == 1:
			current = &listener{}
			listeners = append(listeners, current)
			key = ""
		case depth == 2:
			key, _, _ = strings.Cut(body, ":")
		case depth == 3 && current != nil:
			item, ok := strings.CutPrefix(body, "- ")
			if !ok {
				continue
			}
			switch key {
			case "IPs":
				current.ips = append(current.ips, strings.TrimSpace(item))
			case "NATIPs":
				current.nat = append(current.nat, strings.TrimSpace(item))
			}
		}
	}
	if !found {
		return MoxListening{}, &ErrUnavailable{Err: errors.New("ConfigFiles: no listeners in mox.conf")}
	}
	var out MoxListening
	for _, l := range listeners {
		ips := l.ips
		if len(l.nat) > 0 {
			ips = l.nat
		}
		for _, s := range ips {
			ip, err := netip.ParseAddr(s)
			if err != nil {
				return MoxListening{}, &ErrUnavailable{Err: errors.New("ConfigFiles: a listener address isn't one")}
			}
			if ip.IsUnspecified() {
				out.Anywhere = true
				continue
			}
			out.Addresses = append(out.Addresses, ip.Unmap())
		}
	}
	return out, nil
}
