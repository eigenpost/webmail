package mailadmin

import (
	"context"
	"encoding/json"
	"errors"
	"net/netip"
	"slices"
	"strings"
)

// The web handlers the install writes in mox's domains.conf: the webmail's,
// named imapio, and one per admin app host, named imapio-admin-<host>. Each
// forwards every path to the webmail, which tells the hosts apart, and mox
// fetches each host's certificate.
const (
	webmailHandler     = "imapio"
	adminHandlerPrefix = "imapio-admin-"
)

// webHandler is the part of a mox web handler Imapio reads; the rest is kept
// as mox gave it.
type webHandler struct {
	LogName    string
	Domain     string
	WebForward json.RawMessage
}

// SetAdminHosts makes mox's web server serve exactly hosts as the admin
// app's: a handler like the webmail's for each new one, first in the list as
// the install puts them, and none for a host no longer listed. Handlers
// Imapio didn't write are left as they are. mox saves the change only if
// nothing else changed its configuration meanwhile. An IP address gets no
// handler: mox matches handlers by domain name only, and has no certificate
// to get for an address.
func (m *Mox) SetAdminHosts(ctx context.Context, hosts []string) error {
	var old json.RawMessage
	if err := m.call(ctx, "WebserverConfig", nil, &old); err != nil {
		return err
	}
	var conf map[string]json.RawMessage
	if err := json.Unmarshal(old, &conf); err != nil {
		return &ErrUnavailable{Err: errors.New("WebserverConfig: unreadable answer")}
	}
	var handlers []json.RawMessage
	if err := decodeNullable(conf["WebHandlers"], &handlers); err != nil {
		return err
	}
	var template json.RawMessage
	have := map[string]bool{}
	kept := make([]json.RawMessage, 0, len(handlers))
	changed := false
	for _, raw := range handlers {
		var h webHandler
		if err := json.Unmarshal(raw, &h); err != nil {
			return &ErrUnavailable{Err: errors.New("WebserverConfig: unreadable handler")}
		}
		host, ours := strings.CutPrefix(h.LogName, adminHandlerPrefix)
		switch {
		case h.LogName == webmailHandler:
			template = h.WebForward
		case ours && template == nil && len(h.WebForward) > 0 && string(h.WebForward) != "null":
			template = h.WebForward
		}
		if ours && !slices.Contains(hosts, host) {
			changed = true
			continue
		}
		if ours {
			have[host] = true
		}
		kept = append(kept, raw)
	}
	var added []json.RawMessage
	for _, host := range hosts {
		if _, err := netip.ParseAddr(host); err == nil || have[host] {
			continue
		}
		if template == nil || string(template) == "null" {
			return &ErrRejected{Reason: "the mail server's web server has no handler for the webmail to copy"}
		}
		raw, err := json.Marshal(map[string]any{
			"LogName": adminHandlerPrefix + host, "Domain": host, "PathRegexp": "^/",
			"DontRedirectPlainHTTP": false, "Compress": false,
			"WebStatic": nil, "WebRedirect": nil, "WebForward": template, "WebInternal": nil,
			"Name": "", "DNSDomain": map[string]string{"ASCII": host, "Unicode": ""},
		})
		if err != nil {
			return err
		}
		added = append(added, raw)
	}
	if len(added) == 0 && !changed {
		return nil
	}
	list, err := json.Marshal(append(added, kept...))
	if err != nil {
		return err
	}
	conf["WebHandlers"] = list
	next, err := json.Marshal(conf)
	if err != nil {
		return err
	}
	return m.call(ctx, "WebserverConfigSave", []any{old, json.RawMessage(next)}, nil)
}

// AdminHosts lists the hosts mox's web server serves the admin app at.
func (m *Mox) AdminHosts(ctx context.Context) ([]string, error) {
	var conf struct {
		WebHandlers []webHandler
	}
	if err := m.call(ctx, "WebserverConfig", nil, &conf); err != nil {
		return nil, err
	}
	out := []string{}
	for _, h := range conf.WebHandlers {
		if host, ok := strings.CutPrefix(h.LogName, adminHandlerPrefix); ok {
			out = append(out, host)
		}
	}
	return out, nil
}
