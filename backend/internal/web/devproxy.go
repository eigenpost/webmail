package web

import (
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httputil"
	"net/url"
)

// DevProxy takes Handler's place in development: it forwards the page and its modules to the Vite
// dev server at target, so the browser talks to one origin as it does in production. Only that
// dev-only traffic crosses it; the API routes are answered by the server's mux, and the hot reload
// socket goes straight to Vite (frontend/vite.config.ts) so a backend restart doesn't reload the page.
func DevProxy(target string, logger *slog.Logger) (http.Handler, error) {
	u, err := url.Parse(target)
	if err != nil {
		return nil, err
	}
	if u.Scheme == "" || u.Host == "" {
		return nil, fmt.Errorf("want a URL such as http://frontend:5173, got %q", target)
	}
	proxy := &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(u)
			// Vite's host check accepts what the browser used (localhost, an IP), not a service name.
			r.Out.Host = r.In.Host
		},
		ErrorLog: slog.NewLogLogger(logger.Handler(), slog.LevelWarn),
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			if r.Context().Err() != nil {
				return // The browser left; there is nobody to answer.
			}
			logger.Warn("frontend dev server not answering", "error", err)
			http.Error(w, "frontend dev server not answering", http.StatusBadGateway)
		},
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isAPIPath(r.URL.Path) {
			http.NotFound(w, r)
			return
		}
		proxy.ServeHTTP(w, r)
	}), nil
}
