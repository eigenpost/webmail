// Package web serves the built frontend from the backend itself, so production is one app on one
// port and HTTPS comes from whatever proxy the server already runs
// (docs/hosting/network.md#behind-your-own-proxy). The page policy is
// docs/api/pages-and-branding.md#page-security-policy; the cache rules let an update reach a browser on its
// next load while build output, whose names carry a content hash, is kept for a year.
package web

import (
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path"
	"strings"
)

// PagePolicy is the Content-Security-Policy of the page and its static files. Mail frames inherit
// it, so remote images and styles stay allowed for "Load images"; each frame's own CSP blocks them
// until then.
const PagePolicy = "default-src 'none'; script-src 'self'; connect-src 'self'; " +
	"style-src 'self' 'unsafe-inline' https: http:; img-src 'self' data: blob: https: http:; " +
	"font-src 'self' data: https: http:; frame-src 'self' blob:; object-src 'none'; " +
	"base-uri 'none'; form-action 'self'; frame-ancestors 'none'; worker-src 'self'; manifest-src 'self'"

// humanCheckOrigin serves the human check's script and the frame it runs in.
const humanCheckOrigin = "https://challenges.cloudflare.com"

// HumanCheckPolicy is PagePolicy with the human check's script and frame
// allowed, used only while the check is on.
const HumanCheckPolicy = "default-src 'none'; script-src 'self' " + humanCheckOrigin + "; connect-src 'self'; " +
	"style-src 'self' 'unsafe-inline' https: http:; img-src 'self' data: blob: https: http:; " +
	"font-src 'self' data: https: http:; frame-src 'self' blob: " + humanCheckOrigin + "; object-src 'none'; " +
	"base-uri 'none'; form-action 'self'; frame-ancestors 'none'; worker-src 'self'; manifest-src 'self'"

// Option changes what Handler serves.
type Option func(*options)

type options struct {
	policy string
}

// WithHumanCheck serves HumanCheckPolicy in place of PagePolicy.
func WithHumanCheck() Option { return func(o *options) { o.policy = HumanCheckPolicy } }

const (
	immutable = "public, max-age=31536000, immutable"
	noCache   = "no-cache"
	noStore   = "no-store"
)

// Handler serves the files in dir: /assets/* as immutable (a missing one is a 404, never
// index.html, which a browser would then keep for a year under that name), any other existing
// file, and index.html for every other path so the app's own routes load. /api/* never reaches it
// from the server's mux except for unknown API paths, which get a 404.
func Handler(dir string, opts ...Option) (http.Handler, error) {
	o := options{policy: PagePolicy}
	for _, opt := range opts {
		opt(&o)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	if _, err := root.Stat("index.html"); err != nil {
		return nil, err
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isAPIPath(r.URL.Path) {
			http.NotFound(w, r)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Security-Policy", o.policy)

		name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if strings.HasPrefix(name, "assets/") {
			w.Header().Set("Cache-Control", immutable)
			if !serveFile(w, r, root, name) {
				http.NotFound(w, r)
			}
			return
		}
		cache := noCache
		if name == "sw.js" {
			// The browser checks the worker for updates on its own schedule, and a proxy that
			// caches by file extension would turn no-cache into hours of an old worker.
			cache = noStore
		}
		w.Header().Set("Cache-Control", cache)
		if name != "" && serveFile(w, r, root, name) {
			return
		}
		if !serveFile(w, r, root, "index.html") {
			http.Error(w, "not found", http.StatusNotFound)
		}
	}), nil
}

// isAPIPath reports whether p belongs to the API. An unknown API path is a 404, never the app's page.
func isAPIPath(p string) bool {
	return p == "/api" || strings.HasPrefix(p, "/api/")
}

// serveFile serves name from root, or its gzipped copy (name.gz, made at build time) when the
// client takes gzip. It reports false when name isn't a regular file.
func serveFile(w http.ResponseWriter, r *http.Request, root *os.Root, name string) bool {
	info, err := root.Stat(name)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	served := name
	if acceptsGzip(r) {
		if gz, err := root.Stat(name + ".gz"); err == nil && gz.Mode().IsRegular() {
			served = name + ".gz"
		}
	}
	f, err := root.Open(served)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			http.Error(w, "internal error", http.StatusInternalServerError)
			return true
		}
		return false
	}
	defer func() { _ = f.Close() }()
	stat, err := f.Stat()
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return true
	}
	h := w.Header()
	h.Add("Vary", "Accept-Encoding")
	if served != name {
		h.Set("Content-Encoding", "gzip")
		// ServeContent would otherwise guess the type from the .gz name.
		if t := contentType(name); t != "" {
			h.Set("Content-Type", t)
		}
	}
	// The name passed decides the guessed Content-Type for uncompressed files.
	http.ServeContent(w, r, name, stat.ModTime(), f)
	return true
}

func acceptsGzip(r *http.Request) bool {
	for part := range strings.SplitSeq(r.Header.Get("Accept-Encoding"), ",") {
		coding, params, _ := strings.Cut(strings.TrimSpace(part), ";")
		if strings.EqualFold(strings.TrimSpace(coding), "gzip") {
			return strings.ReplaceAll(strings.TrimSpace(params), " ", "") != "q=0"
		}
	}
	return false
}

func contentType(name string) string {
	switch path.Ext(name) {
	case ".html":
		return "text/html; charset=utf-8"
	case ".js", ".mjs":
		return "text/javascript; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	case ".svg":
		return "image/svg+xml"
	case ".json", ".map":
		return "application/json"
	case ".wasm":
		return "application/wasm"
	}
	return ""
}

// SecurityHeaders adds the headers every response carries, page or API. HSTS is left to whatever
// terminates HTTPS, since the backend can't tell whether the client came over it.
func SecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Frame-Options", "DENY")
		next.ServeHTTP(w, r)
	})
}
