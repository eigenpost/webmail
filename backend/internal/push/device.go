package push

// Device is one browser subscription: where its push service takes messages
// for it, and the keys its pushes are encrypted to.
type Device struct {
	ID     string
	UserID string
	// SessionID is the session the browser subscribed from, as the sessions
	// table keys it (the token's hash, never the token itself).
	SessionID string
	Endpoint  string
	// P256dh is the browser's public key, an uncompressed P-256 point.
	P256dh []byte
	// Auth is the browser's 16-byte authentication secret.
	Auth []byte
	// Origin is the webmail address the browser subscribed from; it is the
	// contact the push service sees in the signed request.
	Origin string
}
