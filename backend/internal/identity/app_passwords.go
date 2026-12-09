package identity

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// App passwords are one per device or mail app, made by the person and shown
// once. The service names the account from the person's own access token,
// sent with the request.

var (
	// ErrInvalidToken is the service refusing the access token sent: it has
	// lapsed or its session ended, though it hadn't expired here.
	ErrInvalidToken = errors.New("identity: the access token was refused")
	// ErrExists is an app password name the account already has.
	ErrExists = errors.New("identity: the account has an app password with that name")
	// ErrNotFound is an app password the account doesn't have.
	ErrNotFound = errors.New("identity: no such app password")
	// ErrInvalidRequest is a name or scope the service refused.
	ErrInvalidRequest = errors.New("identity: the service refused the name or scope")
)

// The scopes an app password can have.
const (
	ScopeMail     = "mail"
	ScopeCalendar = "calendar"
	ScopeBoth     = "both"
)

// AppPasswordPrefix starts every app password.
const AppPasswordPrefix = "epap_"

// AppPassword is one of an account's app passwords, never its value.
type AppPassword struct {
	ID    int64
	Name  string
	Scope string
	// Created is when it was made; LastUsed is zero until it is first used.
	Created  time.Time
	LastUsed time.Time
	// LastAddress is the client address of its last use, "" until then.
	LastAddress string
}

// appPasswordAnswer is an app password as the service answers it.
type appPasswordAnswer struct {
	ID          json.RawMessage `json:"id"`
	Name        string          `json:"name"`
	Scope       string          `json:"scope"`
	Created     time.Time       `json:"created"`
	LastUsed    *time.Time      `json:"lastUsed"`
	LastAddress string          `json:"lastAddress"`
	// Password is set in the answer to a create only.
	Password string `json:"password"`
}

func (a appPasswordAnswer) appPassword() (AppPassword, error) {
	id, err := answerID(a.ID)
	if err != nil {
		return AppPassword{}, err
	}
	p := AppPassword{ID: id, Name: a.Name, Scope: a.Scope, Created: a.Created, LastAddress: a.LastAddress}
	if a.LastUsed != nil {
		p.LastUsed = *a.LastUsed
	}
	return p, nil
}

// answerID reads an id given as a number, or as a string of one.
func answerID(raw json.RawMessage) (int64, error) {
	var n int64
	if err := json.Unmarshal(raw, &n); err == nil && n > 0 {
		return n, nil
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		if n, err := strconv.ParseInt(s, 10, 64); err == nil && n > 0 {
			return n, nil
		}
	}
	return 0, errors.New("no usable id")
}

// ListAppPasswords lists the app passwords of the account accessToken names,
// oldest first. ErrInvalidToken for a refused token; anything else
// ErrUnavailable.
func (c *Client) ListAppPasswords(ctx context.Context, accessToken string) ([]AppPassword, error) {
	const step = "listing app passwords"
	var answers []appPasswordAnswer
	if err := c.appPasswordCall(ctx, step, "list", accessToken, nil, http.StatusOK, &answers); err != nil {
		return nil, err
	}
	out := make([]AppPassword, 0, len(answers))
	for _, a := range answers {
		p, err := a.appPassword()
		if err != nil {
			return nil, fmt.Errorf("identity: %s: %w: %w", step, ErrUnavailable, err)
		}
		out = append(out, p)
	}
	return out, nil
}

// CreateAppPassword makes an app password for the account accessToken names
// and returns it with its value, which the service never shows again.
// ErrExists for a name the account has, ErrInvalidRequest for a name or scope
// the service refuses, ErrInvalidToken for a refused token; anything else
// ErrUnavailable.
func (c *Client) CreateAppPassword(ctx context.Context, accessToken, name, scope string) (AppPassword, string, error) {
	const step = "creating an app password"
	var a appPasswordAnswer
	form := url.Values{"name": {name}, "scope": {scope}}
	if err := c.appPasswordCall(ctx, step, "create", accessToken, form, http.StatusCreated, &a); err != nil {
		return AppPassword{}, "", err
	}
	p, err := a.appPassword()
	if err != nil {
		return AppPassword{}, "", fmt.Errorf("identity: %s: %w: %w", step, ErrUnavailable, err)
	}
	if !strings.HasPrefix(a.Password, AppPasswordPrefix) || len(a.Password) <= len(AppPasswordPrefix) {
		return AppPassword{}, "", fmt.Errorf("identity: %s: the answer holds no app password: %w", step, ErrUnavailable)
	}
	return p, a.Password, nil
}

// RemoveAppPassword removes one of the account's app passwords; it stops
// working at once. ErrNotFound for one the account doesn't have,
// ErrInvalidToken for a refused token; anything else ErrUnavailable.
func (c *Client) RemoveAppPassword(ctx context.Context, accessToken string, id int64) error {
	form := url.Values{"id": {strconv.FormatInt(id, 10)}}
	return c.appPasswordCall(ctx, "removing an app password", "remove", accessToken, form, http.StatusNoContent, nil)
}

// appPasswordCall posts form with the access token to the app passwords'
// endpoint action and decodes a want answer into result, nil for none. The
// errors never hold the form, the token or the answer's body.
func (c *Client) appPasswordCall(ctx context.Context, step, action, accessToken string, form url.Values, want int, result any) error {
	if accessToken == "" {
		return fmt.Errorf("identity: %s: %w", step, ErrInvalidToken)
	}
	if form == nil {
		form = url.Values{}
	}
	form.Set("access_token", accessToken)
	resp, err := c.post(ctx, c.appPasswords+"/"+action, form)
	if err != nil {
		return c.failed(ctx, step, err)
	}
	defer closeBody(resp)
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer))
	if err != nil {
		return c.failed(ctx, step, err)
	}
	if resp.StatusCode == want {
		if result == nil {
			return nil
		}
		if err := json.NewDecoder(bytes.NewReader(body)).Decode(result); err != nil {
			return fmt.Errorf("identity: %s: unreadable answer: %w", step, ErrUnavailable)
		}
		return nil
	}

	var refusal errorAnswer
	if err := json.Unmarshal(body, &refusal); err != nil {
		refusal.Error = ""
	}
	switch {
	case resp.StatusCode == http.StatusUnauthorized && refusal.Error == "invalid_token":
		return fmt.Errorf("identity: %s: %w", step, ErrInvalidToken)
	case resp.StatusCode == http.StatusUnauthorized:
		return fmt.Errorf("identity: %s: %w", step, ErrInvalidClient)
	case resp.StatusCode == http.StatusConflict && refusal.Error == "exists":
		return fmt.Errorf("identity: %s: %w", step, ErrExists)
	case resp.StatusCode == http.StatusNotFound && refusal.Error == "not_found":
		return fmt.Errorf("identity: %s: %w", step, ErrNotFound)
	case resp.StatusCode == http.StatusBadRequest && refusal.Error == "invalid_request":
		return fmt.Errorf("identity: %s: %w", step, ErrInvalidRequest)
	default:
		return fmt.Errorf("identity: %s: status %d (%s): %w", step, resp.StatusCode, safeCode(refusal.Error), ErrUnavailable)
	}
}

// ListAppPasswords is Client.ListAppPasswords with accountID's access token.
// A refused token is renewed and tried once more; refused again, or a renewal
// refused, is ErrInvalidGrant: the account must sign in again.
func (t *Tokens) ListAppPasswords(ctx context.Context, userID, accountID string) ([]AppPassword, error) {
	var out []AppPassword
	err := t.withToken(ctx, userID, accountID, func(token string) error {
		var err error
		out, err = t.client.ListAppPasswords(ctx, token)
		return err
	})
	return out, err
}

// CreateAppPassword is Client.CreateAppPassword with accountID's access token,
// renewed as for ListAppPasswords. The service checks the token before making
// anything, so a refused one made nothing and trying again makes one only.
func (t *Tokens) CreateAppPassword(ctx context.Context, userID, accountID, name, scope string) (AppPassword, string, error) {
	var p AppPassword
	var value string
	err := t.withToken(ctx, userID, accountID, func(token string) error {
		var err error
		p, value, err = t.client.CreateAppPassword(ctx, token, name, scope)
		return err
	})
	return p, value, err
}

// RemoveAppPassword is Client.RemoveAppPassword with accountID's access token,
// renewed as for ListAppPasswords.
func (t *Tokens) RemoveAppPassword(ctx context.Context, userID, accountID string, id int64) error {
	return t.withToken(ctx, userID, accountID, func(token string) error {
		return t.client.RemoveAppPassword(ctx, token, id)
	})
}

// withToken runs call with accountID's access token. A token the service
// refuses, though not expired here (its session was ended at the server, say),
// is dropped and renewed once; a renewed one refused too means the session is
// gone, and the account must sign in again.
func (t *Tokens) withToken(ctx context.Context, userID, accountID string, call func(token string) error) error {
	for attempt := 0; ; attempt++ {
		token, err := t.Token(ctx, userID, accountID)
		if err != nil {
			return err
		}
		err = call(token)
		if !errors.Is(err, ErrInvalidToken) {
			return err
		}
		t.drop(accountID, token)
		if attempt > 0 {
			t.logger.Info("identity: a renewed access token was refused too; the account must sign in again", "accountId", accountID)
			return fmt.Errorf("%w: %w", ErrInvalidGrant, err)
		}
	}
}

// drop forgets accountID's access token if it is still token, so the next
// Token renews it; a newer one stays.
func (t *Tokens) drop(accountID, token string) {
	a := t.account(accountID)
	a.mu.Lock()
	if a.token == token {
		a.token, a.expiry = "", time.Time{}
	}
	a.mu.Unlock()
}
