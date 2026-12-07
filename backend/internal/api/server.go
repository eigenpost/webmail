package api

import (
	"context"
	"errors"
	"net"
	"net/http"
	"time"
)

// Server timeouts, so a slow or idle client can't hold a connection open.
// There is deliberately no WriteTimeout:
// message downloads and the live-events stream are long-lived responses.
const (
	// ServerReadHeaderTimeout bounds how long a client may take to send
	// the request headers (slowloris).
	ServerReadHeaderTimeout = 10 * time.Second
	// ServerIdleTimeout bounds how long a keep-alive connection may sit
	// idle between requests.
	ServerIdleTimeout = 120 * time.Second
)

// Server is the HTTP server with Eigenpost's timeouts and a base context
// that every request's context derives from. Shutdown cancels that base
// context as soon as the listeners are closed, so handlers blocked on a
// pool wait or streaming a large body see ctx.Done() and unwind instead
// of holding Shutdown until it times out.
type Server struct {
	HTTP   *http.Server
	cancel context.CancelFunc
}

// NewServer returns a Server for handler listening on addr.
func NewServer(addr string, handler http.Handler) *Server {
	base, cancel := context.WithCancel(context.Background())
	srv := &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: ServerReadHeaderTimeout,
		IdleTimeout:       ServerIdleTimeout,
		BaseContext:       func(net.Listener) context.Context { return base },
	}
	// http.Server.Shutdown closes the listeners first, then runs the
	// OnShutdown hooks, then waits for the handlers: cancelling here gives
	// stop accepting -> cancel in-flight requests -> wait.
	srv.RegisterOnShutdown(cancel)
	return &Server{HTTP: srv, cancel: cancel}
}

// ListenAndServe listens on the server's address and serves until
// Shutdown. It returns nil after a Shutdown, and the error otherwise.
func (s *Server) ListenAndServe() error {
	return ignoreClosed(s.HTTP.ListenAndServe())
}

// Serve serves on l until Shutdown. It returns nil after a Shutdown, and
// the error otherwise.
func (s *Server) Serve(l net.Listener) error {
	return ignoreClosed(s.HTTP.Serve(l))
}

// RegisterOnShutdown registers f to run when Shutdown starts, alongside
// the base-context cancellation.
func (s *Server) RegisterOnShutdown(f func()) {
	s.HTTP.RegisterOnShutdown(f)
}

// Shutdown stops accepting connections, cancels every in-flight request's
// context and waits for the handlers to return, at most until ctx is done.
// If the handlers have not all returned by then, the remaining connections
// are closed forcibly and the timeout is returned.
func (s *Server) Shutdown(ctx context.Context) error {
	err := s.HTTP.Shutdown(ctx)
	// Also covers a Shutdown that never got as far as the hooks.
	s.cancel()
	if err != nil {
		return errors.Join(err, s.HTTP.Close())
	}
	return nil
}

func ignoreClosed(err error) error {
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}
