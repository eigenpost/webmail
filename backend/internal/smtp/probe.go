package smtp

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strconv"

	gosmtp "github.com/emersion/go-smtp"

	"github.com/imapio/imapio/backend/internal/imap"
)

// Probe checks that an SMTP server answers at host:port with mode: it
// connects through dial, completes implicit TLS or STARTTLS (verifying the
// certificate for host), reads the greeting and the EHLO reply, and closes
// the connection. It never authenticates or sends mail. ctx bounds the whole
// probe; when it ends the connection is closed, which unblocks any read in
// progress. Server discovery passes a dialer that refuses private addresses
// (specs/016 R3).
func Probe(ctx context.Context, dial imap.DialFunc, host string, port int, mode imap.TLSMode) error {
	switch mode {
	case imap.TLSModeTLS, imap.TLSModeStartTLS, imap.TLSModeNone:
	default:
		return fmt.Errorf("smtp: probe: unknown TLS mode %q", mode)
	}
	raw, err := dial(ctx, "tcp", net.JoinHostPort(host, strconv.Itoa(port)))
	if err != nil {
		return fmt.Errorf("smtp: probe: dial: %w", err)
	}
	// go-smtp sets its own deadlines on every command, so closing the socket
	// is how ctx ends a read in progress.
	stop := context.AfterFunc(ctx, func() { closeProbeConn(raw) })
	defer stop()

	err = probeHello(ctx, raw, host, mode)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return fmt.Errorf("smtp: probe: %w", ctxErr)
	}
	if err != nil {
		return fmt.Errorf("smtp: probe: %w", err)
	}
	return nil
}

// probeHello runs the probe on an open connection and always closes it.
func probeHello(ctx context.Context, raw net.Conn, host string, mode imap.TLSMode) error {
	tlsConfig := &tls.Config{ServerName: host}
	var client *gosmtp.Client
	switch mode {
	case imap.TLSModeTLS:
		tc := tls.Client(raw, tlsConfig)
		if err := tc.HandshakeContext(ctx); err != nil {
			closeProbeConn(raw)
			return fmt.Errorf("tls: %w", err)
		}
		client = gosmtp.NewClient(tc)
	case imap.TLSModeStartTLS:
		// NewClientStartTLS reads the greeting, sends EHLO and upgrades;
		// on failure it closes the connection itself.
		c, err := gosmtp.NewClientStartTLS(raw, tlsConfig)
		if err != nil {
			return fmt.Errorf("starttls: %w", err)
		}
		client = c
	default:
		client = gosmtp.NewClient(raw)
	}
	// Hello reads the greeting and sends EHLO. After STARTTLS go-smtp has
	// already done both (Hello would refuse), so NOOP runs over TLS instead,
	// which also completes the handshake and the certificate check.
	var err error
	if mode == imap.TLSModeStartTLS {
		err = client.Noop()
	} else {
		err = client.Hello(clientHelloName)
	}
	if err != nil {
		err = fmt.Errorf("hello: %w", err)
	}
	if cerr := client.Close(); cerr != nil && !errors.Is(cerr, net.ErrClosed) {
		err = errors.Join(err, fmt.Errorf("close: %w", cerr))
	}
	return err
}

func closeProbeConn(c net.Conn) {
	// A second close (the probe finished, or ctx closed it first) is
	// expected.
	if err := c.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
		slog.Default().Debug("smtp: probe: close connection", "error", err)
	}
}
