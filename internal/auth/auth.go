// Package auth signs the CLI in to a torus site and keeps the resulting
// token on disk.
//
// Sign-in is a device flow the site runs itself (the shape of RFC 8628, with
// JSON bodies instead of form encoding): the CLI asks for a code, the user
// approves it in a browser, and the CLI polls until the site hands out an
// access token. The token is a torus account token (tat_...), which is a
// Hyperbolic account acting as a person or as one of their organizations.
package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// SiteBase returns the site an endpoint belongs to: its scheme and host,
// lowercased, with no path. endpoint may be the submissions API URL
// (https://torus.hyperbolic.ai/v1/submissions) or the site root. The site is
// both where the account endpoints live and the key credentials are stored
// under.
func SiteBase(endpoint string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(endpoint))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", fmt.Errorf("endpoint %q must be an absolute URL", endpoint)
	}
	return strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Host), nil
}

// ClientInfo describes the machine asking to sign in, so the approval page
// can show the user which machine it is.
type ClientInfo struct {
	Hostname string `json:"hostname"`
	OS       string `json:"os"`
	Arch     string `json:"arch"`
	Version  string `json:"version"`
}

// DeviceCode is the site's answer to a sign-in request.
type DeviceCode struct {
	DeviceCode              string `json:"device_code"`
	UserCode                string `json:"user_code"`
	VerificationURI         string `json:"verification_uri"`
	VerificationURIComplete string `json:"verification_uri_complete,omitempty"`
	ExpiresIn               int    `json:"expires_in"` // seconds
	Interval                int    `json:"interval"`   // seconds between polls
}

// Owner is the account a token acts as: the user personally or one of
// their organizations.
type Owner struct {
	Kind string `json:"kind"` // user, org
	Name string `json:"name"`
}

// String is "Acme Labs (org)", or "Ada Lovelace (personal)" for the
// user's own account.
func (o Owner) String() string {
	switch o.Kind {
	case "":
		return o.Name
	case "user":
		return o.Name + " (personal)"
	}
	return o.Name + " (" + o.Kind + ")"
}

// User is the signed-in person.
type User struct {
	ID    string `json:"id"`
	Email string `json:"email"`
}

// Token is a granted access token.
type Token struct {
	AccessToken string    `json:"access_token"`
	TokenType   string    `json:"token_type"`
	ExpiresAt   time.Time `json:"expires_at"`
	Owner       Owner     `json:"owner"`
	User        User      `json:"user"`
}

// Me is what the site says about a token.
type Me struct {
	UserID string `json:"userId"`
	Org    *Org   `json:"org"` // nil: the token acts as the user personally
	Token  struct {
		ID        string    `json:"id"`
		ExpiresAt time.Time `json:"expiresAt"`
	} `json:"token"`
}

// Org is the organization a token acts as.
type Org struct {
	ID   string `json:"id"`
	Slug string `json:"slug"`
	Name string `json:"name"`
	Role string `json:"role"`
}

var (
	// ErrAccessDenied means the user declined the sign-in request.
	ErrAccessDenied = errors.New("sign-in was denied")
	// ErrExpired means the code expired before the user approved it.
	ErrExpired = errors.New("the sign-in code expired before it was approved")
	// ErrUnauthorized means the site does not accept the token (expired, revoked
	// or unknown).
	ErrUnauthorized = errors.New("the site does not accept this token")
)

// slowDownStep is what RFC 8628 adds to the poll interval on slow_down.
const slowDownStep = 5 * time.Second

// defaultInterval is RFC 8628's default when the site sends none.
const defaultInterval = 5 * time.Second

// Client talks to one site's account endpoints.
type Client struct {
	Base      string // from SiteBase
	UserAgent string
	HTTP      *http.Client // nil: http.DefaultClient

	// Wait sleeps for d or until ctx is done. nil: a real timer. Tests
	// replace it to poll without waiting.
	Wait func(ctx context.Context, d time.Duration) error
	// Now is the clock the code's expiry is measured on. nil: time.Now.
	Now func() time.Time
}

// RequestCode starts a sign-in.
func (c *Client) RequestCode(ctx context.Context, info ClientInfo) (*DeviceCode, error) {
	var dc DeviceCode
	status, body, err := c.do(ctx, http.MethodPost, "/v1/device/code", "", map[string]any{"client": info})
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, httpError("request a sign-in code", status, body)
	}
	if err := json.Unmarshal(body, &dc); err != nil {
		return nil, fmt.Errorf("request a sign-in code: decode response: %w", err)
	}
	if dc.DeviceCode == "" || dc.UserCode == "" || dc.VerificationURI == "" {
		return nil, errors.New("request a sign-in code: the site's answer is missing fields")
	}
	return &dc, nil
}

// Poll waits for the user to approve dc and returns the token. It polls at
// dc's interval (slowing down when asked), stops when ctx is done, and gives
// up with ErrExpired once dc's lifetime has passed.
func (c *Client) Poll(ctx context.Context, dc *DeviceCode) (*Token, error) {
	interval := time.Duration(dc.Interval) * time.Second
	if interval <= 0 {
		interval = defaultInterval
	}
	var deadline time.Time
	if dc.ExpiresIn > 0 {
		deadline = c.now().Add(time.Duration(dc.ExpiresIn) * time.Second)
	}
	for {
		if err := c.wait(ctx, interval); err != nil {
			return nil, err
		}
		if !deadline.IsZero() && !c.now().Before(deadline) {
			return nil, ErrExpired
		}
		status, body, err := c.do(ctx, http.MethodPost, "/v1/device/token", "", map[string]string{"device_code": dc.DeviceCode})
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, err
		}
		switch status {
		case http.StatusOK:
			var t Token
			if err := json.Unmarshal(body, &t); err != nil {
				return nil, fmt.Errorf("sign in: decode token: %w", err)
			}
			if t.AccessToken == "" {
				return nil, errors.New("sign in: the site's answer has no token")
			}
			return &t, nil
		case http.StatusBadRequest:
			var e struct {
				Error       string `json:"error"`
				Description string `json:"error_description"`
			}
			_ = json.Unmarshal(body, &e)
			switch e.Error {
			case "authorization_pending":
				continue
			case "slow_down":
				interval += slowDownStep
				continue
			case "access_denied":
				return nil, ErrAccessDenied
			case "expired_token":
				return nil, ErrExpired
			}
		}
		return nil, httpError("sign in", status, body)
	}
}

// Me asks the site who token belongs to. It returns ErrUnauthorized when the
// site no longer accepts the token.
func (c *Client) Me(ctx context.Context, token string) (*Me, error) {
	status, body, err := c.do(ctx, http.MethodGet, "/v1/me", token, nil)
	if err != nil {
		return nil, err
	}
	switch status {
	case http.StatusOK:
		var m Me
		if err := json.Unmarshal(body, &m); err != nil {
			return nil, fmt.Errorf("whoami: decode response: %w", err)
		}
		return &m, nil
	case http.StatusUnauthorized:
		return nil, ErrUnauthorized
	}
	return nil, httpError("whoami", status, body)
}

// Revoke revokes token. A token the site already rejects counts as revoked.
func (c *Client) Revoke(ctx context.Context, token string) error {
	status, body, err := c.do(ctx, http.MethodDelete, "/v1/me/tokens/current", token, nil)
	if err != nil {
		return err
	}
	if status/100 == 2 || status == http.StatusUnauthorized {
		return nil
	}
	return httpError("revoke the token", status, body)
}

// requestTimeout bounds one request; Poll's whole wait is bounded by the
// code's lifetime instead.
const requestTimeout = 30 * time.Second

func (c *Client) do(ctx context.Context, method, path, token string, in any) (int, []byte, error) {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	var rd io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return 0, nil, err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.Base+path, rd)
	if err != nil {
		return 0, nil, err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")
	if c.UserAgent != "" {
		req.Header.Set("User-Agent", c.UserAgent)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	hc := c.HTTP
	if hc == nil {
		hc = http.DefaultClient
	}
	resp, err := hc.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return 0, nil, err
	}
	return resp.StatusCode, b, nil
}

func (c *Client) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

func (c *Client) wait(ctx context.Context, d time.Duration) error {
	if c.Wait != nil {
		return c.Wait(ctx, d)
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func httpError(what string, status int, body []byte) error {
	msg := string(bytes.TrimSpace(body))
	if len(msg) > 300 {
		msg = msg[:300] + "..."
	}
	if msg == "" {
		return fmt.Errorf("%s: HTTP %d", what, status)
	}
	return fmt.Errorf("%s: HTTP %d: %s", what, status, msg)
}
