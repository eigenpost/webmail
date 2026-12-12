package moxtest

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/emersion/go-imap/v2/imapclient"
	gosmtp "github.com/emersion/go-smtp"
)

// The real mox's ports: localserve's, the usual ones plus 1000.
const (
	// IMAPPort takes IMAP, signing in only after STARTTLS.
	IMAPPort = 1143
	// SubmissionPort takes submission, signing in only after STARTTLS.
	SubmissionPort = 1587
	// HTTPSPort serves administration, the account interface, the web API
	// and CalDAV, as the internal listener of an install does.
	HTTPSPort = 1443
	// HTTPPort serves the identity service over plain HTTP.
	HTTPPort = 1080
)

// Mox is the real mox of backend/compose.test.yaml, reached as the webmail
// reaches it: STARTTLS for mail and HTTPS for the rest, checked against its
// self-signed certificate for Host, which the tests container trusts.
type Mox struct {
	// AdminURL is its administration interface, ending in /admin/.
	AdminURL      string
	AdminPassword string
	// Host serves IMAP on IMAPPort and submission on SubmissionPort.
	Host     string
	IMAPPort int
}

// Real returns one of the test network's moxes for this test alone until it
// ends, skipping the test without one. EIGENPOST_TEST_MOX_HOST names them,
// separated by commas; they are alike, so a test takes whichever is free.
// mox answers its interfaces only to its own host name, which each is given
// as its service name.
func Real(t *testing.T) *Mox {
	t.Helper()
	hosts, password := strings.FieldsFunc(os.Getenv("EIGENPOST_TEST_MOX_HOST"), func(r rune) bool { return r == ',' || r == ' ' }), os.Getenv("EIGENPOST_TEST_MOX_ADMIN_PASSWORD")
	if len(hosts) == 0 || password == "" {
		t.Skip("EIGENPOST_TEST_MOX_HOST and EIGENPOST_TEST_MOX_ADMIN_PASSWORD not set")
	}
	host := exclusive(t, hosts)
	return &Mox{AdminURL: (&Mox{Host: host}).URL("/admin/"), AdminPassword: password, Host: host, IMAPPort: IMAPPort}
}

// Proxied returns the test network's second mox, which trusts the whole
// network as a proxy for its visitors: every mail connection to it starts with
// a PROXY header, and its CalDAV believes X-Forwarded-For. It has the same
// administrator password and ports as Real's. Only the visitor-address tests
// use it, all in one package, so it needs no lock. Skips without one.
func Proxied(t *testing.T) *Mox {
	t.Helper()
	host, password := os.Getenv("EIGENPOST_TEST_MOX_PROXIED_HOST"), os.Getenv("EIGENPOST_TEST_MOX_ADMIN_PASSWORD")
	if host == "" || password == "" {
		t.Skip("EIGENPOST_TEST_MOX_PROXIED_HOST and EIGENPOST_TEST_MOX_ADMIN_PASSWORD not set")
	}
	return &Mox{AdminURL: (&Mox{Host: host}).URL("/admin/"), AdminPassword: password, Host: host, IMAPPort: IMAPPort}
}

// IdentityURL is its identity service, on localserve's plain HTTP port, as the
// webmail's configuration names it.
func (m *Mox) IdentityURL() string {
	return "http://" + net.JoinHostPort(m.Host, strconv.Itoa(HTTPPort)) + "/identity/"
}

// URL is path on its HTTPS port, such as /webapi/v0/Send or /dav/cal/.
func (m *Mox) URL(path string) string {
	return "https://" + net.JoinHostPort(m.Host, strconv.Itoa(HTTPSPort)) + path
}

// DialIMAP connects to its IMAP and upgrades with STARTTLS before anything
// else is said. The caller signs in and closes it.
func (m *Mox) DialIMAP() (*imapclient.Client, error) {
	return imapclient.DialStartTLS(net.JoinHostPort(m.Host, strconv.Itoa(m.IMAPPort)), nil)
}

// DialSubmission connects to its submission port and upgrades with STARTTLS.
// The caller signs in and closes it.
func (m *Mox) DialSubmission(ctx context.Context) (*gosmtp.Client, error) {
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", net.JoinHostPort(m.Host, strconv.Itoa(SubmissionPort)))
	if err != nil {
		return nil, err
	}
	// The whole conversation ends by ctx's deadline, as the dial does.
	if deadline, ok := ctx.Deadline(); ok {
		if err := conn.SetDeadline(deadline); err != nil {
			return nil, errors.Join(err, conn.Close())
		}
	}
	// NewClientStartTLS closes the connection when it fails.
	return gosmtp.NewClientStartTLS(conn, &tls.Config{ServerName: m.Host})
}
