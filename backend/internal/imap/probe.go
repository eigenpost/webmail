package imap

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strconv"

	"github.com/emersion/go-imap/v2/imapclient"
)

// DialFunc opens a network connection, like net.Dialer.DialContext. Probe
// takes one so the caller decides which addresses may be reached (server
// discovery passes a dialer that refuses private addresses, specs/016 R3).
type DialFunc func(ctx context.Context, network, address string) (net.Conn, error)

// Probe checks that an IMAP server answers at host:port with mode: it
// connects through dial, completes implicit TLS or STARTTLS (verifying the
// certificate for host), reads the server's greeting and closes the
// connection. It never logs in. ctx bounds the whole probe; when it ends the
// connection is closed, which unblocks any read in progress.
func Probe(ctx context.Context, dial DialFunc, host string, port int, mode TLSMode) error {
	switch mode {
	case TLSModeTLS, TLSModeStartTLS, TLSModeNone:
	default:
		return fmt.Errorf("imap: probe: unknown TLS mode %q", mode)
	}
	raw, err := dial(ctx, "tcp", net.JoinHostPort(host, strconv.Itoa(port)))
	if err != nil {
		return fmt.Errorf("imap: probe: dial: %w", err)
	}
	// Closing the socket when ctx ends unblocks the TLS handshake, the
	// greeting wait and STARTTLS.
	stop := context.AfterFunc(ctx, func() { closeConnQuietly(raw) })
	defer stop()

	err = probeGreeting(ctx, raw, host, mode)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return fmt.Errorf("imap: probe: %w", ctxErr)
	}
	if err != nil {
		return fmt.Errorf("imap: probe: %w", err)
	}
	return nil
}

// probeGreeting runs the probe on an open connection and always closes it.
func probeGreeting(ctx context.Context, raw net.Conn, host string, mode TLSMode) error {
	conn := raw
	if mode == TLSModeTLS {
		tc := tls.Client(raw, &tls.Config{ServerName: host, NextProtos: []string{"imap"}})
		if err := tc.HandshakeContext(ctx); err != nil {
			closeConnQuietly(raw)
			return fmt.Errorf("tls: %w", err)
		}
		conn = tc
	}

	if mode == TLSModeStartTLS {
		// NewStartTLS waits for the greeting and runs STARTTLS; on failure
		// it closes the connection itself. NOOP then makes the TLS
		// handshake (and the certificate check) happen now.
		client, err := imapclient.NewStartTLS(conn, &imapclient.Options{TLSConfig: &tls.Config{ServerName: host}})
		if err != nil {
			return fmt.Errorf("starttls: %w", err)
		}
		err = client.Noop().Wait()
		return errors.Join(err, closeProbeClient(client))
	}

	client := imapclient.New(conn, nil)
	err := client.WaitGreeting()
	if err != nil {
		err = fmt.Errorf("greeting: %w", err)
	}
	return errors.Join(err, closeProbeClient(client))
}

func closeProbeClient(c *imapclient.Client) error {
	if err := c.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
		return fmt.Errorf("close: %w", err)
	}
	return nil
}

func closeConnQuietly(c net.Conn) {
	// A second close (the probe already finished, or ctx closed it first)
	// is expected; any other close error leaves nothing to clean up.
	if err := c.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
		slog.Default().Debug("imap: probe: close connection", "error", err)
	}
}
