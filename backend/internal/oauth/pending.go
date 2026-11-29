package oauth

import (
	"sync"
	"time"
)

const (
	// requestTTL is how long the consent page has to answer a sign-in request.
	requestTTL = 10 * time.Minute
	// codeTTL is how long the client has to exchange a code.
	codeTTL = 10 * time.Minute
	// maxPendingRequests bounds the requests kept, since anyone can open one without signing in;
	// past it the oldest is dropped.
	maxPendingRequests = 10000
)

// pendingRequest is a sign-in request waiting for the person's answer on the consent page.
type pendingRequest struct {
	// issuer is the origin the request was made at; its code is bound to it.
	issuer      string
	client      Client
	redirectURI string
	state       string
	challenge   string
	resource    string
	expires     time.Time
}

// requests keeps pending requests in memory, per instance. Safe for concurrent use.
type requests struct {
	now func() time.Time

	mu sync.Mutex
	m  map[string]pendingRequest
}

func newRequests(now func() time.Time) *requests {
	return &requests{now: now, m: map[string]pendingRequest{}}
}

// add keeps p under a new random id, expiring requestTTL from now.
func (r *requests) add(p pendingRequest) (string, error) {
	id, err := randomToken(32)
	if err != nil {
		return "", err
	}
	now := r.now()
	p.expires = now.Add(requestTTL)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.pruneLocked(now)
	for len(r.m) >= maxPendingRequests {
		oldest := ""
		for k, v := range r.m {
			if oldest == "" || v.expires.Before(r.m[oldest].expires) {
				oldest = k
			}
		}
		delete(r.m, oldest)
	}
	r.m[id] = p
	return id, nil
}

// get returns the request id while it hasn't expired.
func (r *requests) get(id string) (pendingRequest, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, ok := r.m[id]
	if !ok {
		return pendingRequest{}, false
	}
	if !r.now().Before(p.expires) {
		delete(r.m, id)
		return pendingRequest{}, false
	}
	return p, true
}

// take removes the request id and returns it while it hasn't expired: each request is answered
// once.
func (r *requests) take(id string) (pendingRequest, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, ok := r.m[id]
	if !ok {
		return pendingRequest{}, false
	}
	delete(r.m, id)
	return p, r.now().Before(p.expires)
}

func (r *requests) pruneLocked(now time.Time) {
	for k, v := range r.m {
		if !now.Before(v.expires) {
			delete(r.m, k)
		}
	}
}

// issuedCode is an authorization code and what it is bound to. The connection it stands for is
// already made; its secret waits here until the client exchanges the code.
type issuedCode struct {
	issuer      string
	clientID    string
	redirectURI string
	challenge   string
	resource    string

	userID       string
	connectionID string
	secret       string

	expires time.Time
	used    bool
}

// redeemResult is what redeeming a code found.
type redeemResult int

const (
	codeUnknown redeemResult = iota
	codeFresh
	codeReused
	codeExpired
)

// codes keeps issued codes in memory, per instance. A used code stays until it would have
// expired, so a second use is recognised. Safe for concurrent use.
type codes struct {
	now func() time.Time

	mu sync.Mutex
	m  map[string]issuedCode
}

func newCodes(now func() time.Time) *codes {
	return &codes{now: now, m: map[string]issuedCode{}}
}

// add keeps c under a new random code, expiring codeTTL from now. It returns the codes that
// expired unexchanged, whose connections nobody can ever use.
func (c *codes) add(ic issuedCode) (string, []issuedCode, error) {
	code, err := randomToken(32)
	if err != nil {
		return "", nil, err
	}
	now := c.now()
	ic.expires = now.Add(codeTTL)
	c.mu.Lock()
	defer c.mu.Unlock()
	orphans := c.pruneLocked(now)
	c.m[code] = ic
	return code, orphans, nil
}

// redeem uses code. Whatever it finds, the code can't be exchanged again: a fresh code is
// marked used and its secret handed out once, an expired one is dropped.
func (c *codes) redeem(code string) (issuedCode, redeemResult) {
	c.mu.Lock()
	defer c.mu.Unlock()
	ic, ok := c.m[code]
	if !ok {
		return issuedCode{}, codeUnknown
	}
	if ic.used {
		return ic, codeReused
	}
	if !c.now().Before(ic.expires) {
		delete(c.m, code)
		return ic, codeExpired
	}
	kept := ic
	kept.used = true
	kept.secret = ""
	c.m[code] = kept
	return ic, codeFresh
}

// prune drops expired codes and returns those never exchanged.
func (c *codes) prune() []issuedCode {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.pruneLocked(c.now())
}

func (c *codes) pruneLocked(now time.Time) []issuedCode {
	var orphans []issuedCode
	for k, v := range c.m {
		if now.Before(v.expires) {
			continue
		}
		delete(c.m, k)
		if !v.used {
			orphans = append(orphans, v)
		}
	}
	return orphans
}
