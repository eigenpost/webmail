package imap

import (
	"errors"

	"github.com/emersion/go-sasl"
)

// XOAuth2 is the SASL mechanism Google and Microsoft take for IMAP and SMTP
// with an OAuth access token. go-sasl has OAUTHBEARER but not this one,
// which is the only one Microsoft accepts.
const XOAuth2 = "XOAUTH2"

// NewXOAuth2Client returns a SASL client that signs in as user with an
// OAuth access token. The token is sent once, in the initial response, and
// never appears in an error.
func NewXOAuth2Client(user, token string) sasl.Client {
	return &xoauth2Client{user: user, token: token}
}

type xoauth2Client struct {
	user, token string
	// answered is set once the server's error challenge was answered.
	answered bool
}

func (c *xoauth2Client) Start() (mech string, ir []byte, err error) {
	return XOAuth2, []byte("user=" + c.user + "\x01auth=Bearer " + c.token + "\x01\x01"), nil
}

// Next answers the one challenge the mechanism has: on a refused token the
// server sends a JSON status as a challenge and expects an empty response,
// after which it fails the command. That failure, not the challenge, is
// what the caller sees.
func (c *xoauth2Client) Next(challenge []byte) ([]byte, error) {
	if c.answered {
		return nil, errors.New("xoauth2: unexpected second challenge from the server")
	}
	c.answered = true
	return []byte{}, nil
}
