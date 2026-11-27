package push

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/SherClockHolmes/webpush-go"
)

// ErrGone means the push service no longer knows the device (404 or 410):
// the browser unsubscribed or the subscription expired, so the device
// should be deleted.
var ErrGone = errors.New("push: device gone")

const (
	sendTimeout = 10 * time.Second
	// ttl is how long, in seconds, the push service holds a message for a
	// device that's offline: a day, after which news of new mail is stale.
	ttl           = 86400
	maxRetryAfter = 30 * time.Second

	// paddedSize is the length every message's plaintext is padded to,
	// delimiter included, so the size of the encrypted body says nothing
	// about how long a subject or sender name was.
	paddedSize = 1024
	// MaxPayload is the largest payload Send accepts: the padded size less
	// the one-byte delimiter.
	MaxPayload = paddedSize - 1
	// headerSize is the aes128gcm header in front of the record: salt (16),
	// record size (4), key length (1) and the sender's public key (65).
	headerSize = 16 + 4 + 1 + p256dhLen
	// recordSize is the record size the library pads to, header included;
	// this one leaves exactly paddedSize bytes of plaintext before the tag.
	recordSize = paddedSize + tagLen + headerSize

	p256dhLen = 65
	authLen   = 16
	tagLen    = 16
)

var (
	ErrKeyLength       = errors.New("push: subscription key has the wrong length")
	ErrPayloadTooLarge = errors.New("push: payload too large")
)

// retryDelays are the waits before the second and third attempts when the
// push service is busy or failing.
var retryDelays = []time.Duration{time.Second, 4 * time.Second}

// Sender delivers encrypted pushes to browser push services. Encryption
// and the VAPID signature come from webpush-go.
type Sender struct {
	client *http.Client
	logger *slog.Logger
	now    func() time.Time
	sleep  func(ctx context.Context, d time.Duration) error
	// check refuses endpoints that aren't on a push service; CheckEndpoint,
	// unless a test points the sender at its own server.
	check func(endpoint string) error
}

// NewSender returns a Sender with its own HTTP client.
func NewSender(logger *slog.Logger) *Sender {
	if logger == nil {
		logger = slog.Default()
	}
	return &Sender{
		client: &http.Client{
			Timeout: sendTimeout,
			// A push service answers directly. Following a redirect would
			// let an endpoint that passed the host check send us anywhere.
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		logger: logger,
		now:    time.Now,
		sleep:  sleepCtx,
		check:  CheckEndpoint,
	}
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// Send encrypts payload to the device and posts it to the device's push
// service. The endpoint is checked against the push services again before
// every send, so a bad row in the database can't point the server elsewhere.
//
// The endpoint's path identifies the device, so neither logs nor returned
// errors include it; they name the host only.
func (s *Sender) Send(ctx context.Context, d Device, keys *Keys, payload []byte) error {
	if err := s.check(d.Endpoint); err != nil {
		return err
	}
	u, err := url.Parse(d.Endpoint)
	if err != nil {
		return errors.New("push: device endpoint doesn't parse")
	}
	host := u.Host
	if len(d.P256dh) != p256dhLen || len(d.Auth) != authLen {
		return ErrKeyLength
	}
	if len(payload) > MaxPayload {
		return ErrPayloadTooLarge
	}
	sub := &webpush.Subscription{
		Endpoint: d.Endpoint,
		Keys: webpush.Keys{
			P256dh: base64.RawURLEncoding.EncodeToString(d.P256dh),
			Auth:   base64.RawURLEncoding.EncodeToString(d.Auth),
		},
	}
	opts := &webpush.Options{
		HTTPClient:      s.client,
		RecordSize:      recordSize,
		Subscriber:      d.Origin,
		TTL:             ttl,
		Urgency:         webpush.UrgencyHigh,
		VAPIDPublicKey:  keys.vapidPublic,
		VAPIDPrivateKey: keys.vapidPrivate,
	}

	for attempt := 0; ; attempt++ {
		status, retryAfter, err := s.post(ctx, sub, opts, host, payload)
		if err != nil {
			return err
		}
		switch {
		case status == http.StatusCreated || status == http.StatusOK || status == http.StatusAccepted:
			return nil
		case status == http.StatusNotFound || status == http.StatusGone:
			return ErrGone
		case status == http.StatusTooManyRequests || status >= 500:
			if attempt >= len(retryDelays) {
				return fmt.Errorf("push: %s answered %d after %d attempts", host, status, attempt+1)
			}
			wait := retryDelays[attempt]
			if retryAfter > 0 {
				wait = min(retryAfter, maxRetryAfter)
			}
			s.logger.Debug("push: retrying", "host", host, "status", status, "wait", wait)
			if err := s.sleep(ctx, wait); err != nil {
				return err
			}
		default:
			return fmt.Errorf("push: %s answered %d", host, status)
		}
	}
}

// post makes one attempt and returns the status and any Retry-After wait.
// Each attempt is encrypted afresh, with a new sender key and salt.
func (s *Sender) post(ctx context.Context, sub *webpush.Subscription, opts *webpush.Options, host string, payload []byte) (int, time.Duration, error) {
	// The library appends the padding to the slice it is given; capping its
	// capacity makes it copy, so the caller's payload, which is sent to
	// several devices at once, is never written to.
	resp, err := webpush.SendNotificationWithContext(ctx, payload[:len(payload):len(payload)], sub, opts)
	if err != nil {
		return 0, 0, fmt.Errorf("push: post to %s: %w", host, unwrapURLError(err))
	}
	defer func() {
		if cerr := resp.Body.Close(); cerr != nil {
			s.logger.Debug("push: closing response", "host", host, "err", cerr)
		}
	}()
	// Read a little of the body so the connection can be reused; push
	// services answer with short bodies, and nothing in them is needed.
	if _, err := io.Copy(io.Discard, io.LimitReader(resp.Body, 4096)); err != nil {
		s.logger.Debug("push: reading response", "host", host, "err", err)
	}
	return resp.StatusCode, s.retryAfter(resp.Header.Get("Retry-After")), nil
}

// retryAfter reads Retry-After as seconds or as an HTTP date.
func (s *Sender) retryAfter(v string) time.Duration {
	if v == "" {
		return 0
	}
	if secs, err := strconv.Atoi(v); err == nil {
		if secs <= 0 {
			return 0
		}
		return time.Duration(secs) * time.Second
	}
	if t, err := http.ParseTime(v); err == nil {
		if d := t.Sub(s.now()); d > 0 {
			return d
		}
	}
	return 0
}

// unwrapURLError drops the *url.Error wrapper, whose message carries the
// full endpoint URL, and keeps what went wrong.
func unwrapURLError(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}
