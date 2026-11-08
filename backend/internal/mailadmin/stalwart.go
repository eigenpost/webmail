package mailadmin

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

const (
	callTimeout = 15 * time.Second
	// maxAnswer is far above any answer to these calls.
	maxAnswer = 1 << 20
	// unknownAccount names no account: asking to change it changes nothing, while
	// the answer still shows whether the caller could have.
	unknownAccount = "zzzzzzzz"
)

var jmapCapabilities = []string{"urn:ietf:params:jmap:core", "urn:stalwart:jmap"}

// Stalwart talks to Stalwart's management API, JMAP over HTTP.
type Stalwart struct {
	client *http.Client
	url    string
}

// NewStalwart returns a client for the server whose JMAP address is url. It
// never follows a redirect, which would carry the credential to wherever the
// redirect points.
func NewStalwart(url string) *Stalwart {
	return &Stalwart{url: url, client: &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

// Password is a person's address or username and password.
func Password(username, password string) Credential {
	return Credential{header: "Basic " + base64.StdEncoding.EncodeToString([]byte(username+":"+password))}
}

// APIKey is a key created on the mail server.
func APIKey(key string) Credential {
	return Credential{header: "Bearer " + key}
}

// setError is one object's refusal in a /set answer, or a whole call's.
type setError struct {
	Type        string `json:"type"`
	Description string `json:"description"`
}

type setAnswer struct {
	Updated    map[string]json.RawMessage `json:"updated"`
	NotUpdated map[string]setError        `json:"notUpdated"`
}

// ChangePassword changes the password of the account username signs in to, as
// that account. It returns ErrWrongPassword, *ErrRejected or *ErrUnavailable.
func (s *Stalwart) ChangePassword(ctx context.Context, username, current, next string) error {
	const object = "singleton"
	status, name, args, err := s.call(ctx, Password(username, current), "x:AccountPassword/set", map[string]any{
		"update": map[string]any{object: map[string]string{"secret": next, "currentSecret": current}},
	})
	if err != nil {
		return err
	}
	if status == http.StatusUnauthorized {
		return ErrWrongPassword
	}
	if status != http.StatusOK {
		return &ErrUnavailable{Err: fmt.Errorf("answered %d", status)}
	}
	if name == "error" {
		var refusal setError
		if err := json.Unmarshal(args, &refusal); err != nil {
			return &ErrUnavailable{Err: fmt.Errorf("unreadable refusal: %w", err)}
		}
		if refusal.Type == "forbidden" {
			return ErrWrongPassword
		}
		return &ErrUnavailable{Err: fmt.Errorf("refused the call: %s", refusal.Type)}
	}
	var answer setAnswer
	if err := json.Unmarshal(args, &answer); err != nil {
		return &ErrUnavailable{Err: fmt.Errorf("unreadable answer: %w", err)}
	}
	if _, ok := answer.Updated[object]; ok {
		return nil
	}
	refusal, ok := answer.NotUpdated[object]
	switch {
	case !ok:
		return &ErrUnavailable{Err: errors.New("answer says neither updated nor refused")}
	case refusal.Type == "forbidden":
		return ErrWrongPassword
	default:
		return &ErrRejected{Reason: refusal.Description}
	}
}

// HasAccountPower reports whether credential may change other accounts, which on
// this server means it can take over the administrator. It changes nothing. Only
// an explicit refusal counts as no power, so an answer this code doesn't
// understand errs on the side of power; *ErrUnavailable means no answer at all.
func (s *Stalwart) HasAccountPower(ctx context.Context, credential Credential) (bool, error) {
	status, name, args, err := s.call(ctx, credential, "x:Account/set", map[string]any{
		"update": map[string]any{unknownAccount: map[string]string{"description": "x"}},
	})
	if err != nil {
		return false, err
	}
	if status >= http.StatusInternalServerError {
		return false, &ErrUnavailable{Err: fmt.Errorf("answered %d", status)}
	}
	if status != http.StatusOK || name != "error" {
		return true, nil
	}
	// An unreadable refusal leaves Type empty: not an explicit one.
	var refusal setError
	decodeErr := json.Unmarshal(args, &refusal)
	return decodeErr != nil || refusal.Type != "forbidden", nil
}

// queryAnswer is a /query answer.
type queryAnswer struct {
	IDs []string `json:"ids"`
}

// query runs a /query call and returns the ids found.
func (s *Stalwart) query(ctx context.Context, credential Credential, method string, filter map[string]string) ([]string, error) {
	status, name, args, err := s.call(ctx, credential, method, map[string]any{"filter": filter})
	if err != nil {
		return nil, err
	}
	if err := refusal(status, name, args); err != nil {
		return nil, err
	}
	var answer queryAnswer
	if err := json.Unmarshal(args, &answer); err != nil {
		return nil, &ErrUnavailable{Err: fmt.Errorf("unreadable answer: %w", err)}
	}
	return answer.IDs, nil
}

// refusal turns an answer other than the method's own into an error.
func refusal(status int, name string, args json.RawMessage) error {
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		return ErrForbidden
	}
	if status != http.StatusOK {
		return &ErrUnavailable{Err: fmt.Errorf("answered %d", status)}
	}
	if name != "error" {
		return nil
	}
	var e setError
	if err := json.Unmarshal(args, &e); err != nil {
		return &ErrUnavailable{Err: fmt.Errorf("unreadable refusal: %w", err)}
	}
	if e.Type == "forbidden" {
		return ErrForbidden
	}
	return &ErrUnavailable{Err: fmt.Errorf("refused the call: %s", e.Type)}
}

// DomainID returns the server's id for domain, "" when it doesn't host it.
func (s *Stalwart) DomainID(ctx context.Context, credential Credential, domain string) (string, error) {
	ids, err := s.query(ctx, credential, "x:Domain/query", map[string]string{"name": domain})
	if err != nil || len(ids) == 0 {
		return "", err
	}
	return ids[0], nil
}

// AccountExists reports whether localPart already exists in the domain.
func (s *Stalwart) AccountExists(ctx context.Context, credential Credential, localPart, domainID string) (bool, error) {
	ids, err := s.query(ctx, credential, "x:Account/query", map[string]string{"name": localPart, "domainId": domainID})
	return len(ids) > 0, err
}

// CreateMailbox creates an ordinary mailbox with password as its only
// credential. It returns ErrAddressTaken, *ErrRejected for a password the
// server's policy refuses, ErrForbidden or *ErrUnavailable.
func (s *Stalwart) CreateMailbox(ctx context.Context, credential Credential, localPart, domainID, password string) error {
	const object = "a"
	status, name, args, err := s.call(ctx, credential, "x:Account/set", map[string]any{
		"create": map[string]any{object: map[string]any{
			"@type":       "User",
			"name":        localPart,
			"domainId":    domainID,
			"credentials": map[string]any{"0": map[string]string{"@type": "Password", "secret": password}},
		}},
	})
	if err != nil {
		return err
	}
	if err := refusal(status, name, args); err != nil {
		return err
	}
	var answer struct {
		Created    map[string]json.RawMessage `json:"created"`
		NotCreated map[string]setError        `json:"notCreated"`
	}
	if err := json.Unmarshal(args, &answer); err != nil {
		return &ErrUnavailable{Err: fmt.Errorf("unreadable answer: %w", err)}
	}
	if _, ok := answer.Created[object]; ok {
		return nil
	}
	failed, ok := answer.NotCreated[object]
	switch {
	case !ok:
		return &ErrUnavailable{Err: errors.New("answer says neither created nor refused")}
	case failed.Type == "primaryKeyViolation":
		return ErrAddressTaken
	case failed.Type == "forbidden":
		return ErrForbidden
	case failed.Type == "invalidProperties":
		return &ErrRejected{Reason: failed.Description}
	default:
		return &ErrUnavailable{Err: fmt.Errorf("not created: %s", failed.Type)}
	}
}

// call makes one JMAP method call. name and args are empty unless status is 200.
func (s *Stalwart) call(ctx context.Context, credential Credential, method string, params any) (status int, name string, args json.RawMessage, err error) {
	body, err := json.Marshal(map[string]any{
		"using":       jmapCapabilities,
		"methodCalls": []any{[]any{method, params, "c1"}},
	})
	if err != nil {
		return 0, "", nil, fmt.Errorf("mailadmin: encode call: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.url, bytes.NewReader(body))
	if err != nil {
		return 0, "", nil, &ErrUnavailable{Err: errors.New("bad server address")}
	}
	req.Header.Set("Authorization", credential.header)
	req.Header.Set("Content-Type", "application/json")
	res, err := s.client.Do(req)
	if err != nil {
		return 0, "", nil, &ErrUnavailable{Err: err}
	}
	defer func() {
		// Nothing more is wanted from a closing answer.
		_ = res.Body.Close()
	}()
	if res.StatusCode != http.StatusOK {
		return res.StatusCode, "", nil, nil
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, maxAnswer))
	if err != nil {
		return 0, "", nil, &ErrUnavailable{Err: err}
	}
	var answer struct {
		MethodResponses [][]json.RawMessage `json:"methodResponses"`
	}
	if err := json.Unmarshal(data, &answer); err != nil {
		return 0, "", nil, &ErrUnavailable{Err: errors.New("answer isn't JMAP")}
	}
	if len(answer.MethodResponses) != 1 || len(answer.MethodResponses[0]) < 2 {
		return 0, "", nil, &ErrUnavailable{Err: errors.New("answer holds no method response")}
	}
	if err := json.Unmarshal(answer.MethodResponses[0][0], &name); err != nil {
		return 0, "", nil, &ErrUnavailable{Err: errors.New("answer's method name is unreadable")}
	}
	return res.StatusCode, name, answer.MethodResponses[0][1], nil
}
