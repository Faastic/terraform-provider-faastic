// Copyright (c) 2026 faastic bv
// SPDX-License-Identifier: MPL-2.0

// Package client is the Faastic public API (/v1) client of the Terraform
// provider. It uses the standard library only and is safe for concurrent use.
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	defaultTimeout     = 120 * time.Second
	defaultMaxAttempts = 4
	defaultBaseDelay   = 500 * time.Millisecond

	// maxShortRetryAfter is the longest Retry-After of a 429 the client
	// sleeps on; anything longer is returned at once.
	maxShortRetryAfter = 30 * time.Second

	// maxResponseBytes caps what is read of one response body.
	maxResponseBytes = 16 << 20
)

// Config configures a Client. Only Endpoint is required.
type Config struct {
	Endpoint    string // no trailing slash, e.g. https://api.faastic.com
	Token       string // fst_…
	UserAgent   string
	HTTPClient  *http.Client  // default: &http.Client{Timeout: 120 * time.Second}
	MaxAttempts int           // default 4 (one try and three retries)
	BaseDelay   time.Duration // default 500ms
	// Sleep waits d or until ctx is done. Default: a timer and ctx.Done().
	Sleep func(ctx context.Context, d time.Duration) error
	// NewKey mints an Idempotency-Key. Default: a random UUIDv4.
	NewKey func() string
	// Logf receives one line per HTTP attempt with the fields method, path,
	// status, attempt, duration_ms and code. Never a body or a header.
	Logf func(ctx context.Context, msg string, fields map[string]any)
}

// Client talks to one Faastic API.
type Client struct {
	endpoint    string
	token       string
	userAgent   string
	http        *http.Client
	maxAttempts int
	baseDelay   time.Duration
	sleep       func(ctx context.Context, d time.Duration) error
	newKey      func() string
	logf        func(ctx context.Context, msg string, fields map[string]any)
	now         func() time.Time

	orgMu sync.RWMutex
	orgID string
}

// New validates cfg and returns a Client.
func New(cfg Config) (*Client, error) {
	ep := strings.TrimSuffix(strings.TrimSpace(cfg.Endpoint), "/")
	if ep == "" {
		return nil, errors.New("client: endpoint is required")
	}
	u, err := url.Parse(ep)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, errors.New("client: endpoint is not an http(s) URL")
	}
	c := &Client{
		endpoint:    ep,
		token:       cfg.Token,
		userAgent:   cfg.UserAgent,
		http:        cfg.HTTPClient,
		maxAttempts: cfg.MaxAttempts,
		baseDelay:   cfg.BaseDelay,
		sleep:       cfg.Sleep,
		newKey:      cfg.NewKey,
		logf:        cfg.Logf,
		now:         time.Now,
	}
	if c.userAgent == "" {
		c.userAgent = "terraform-provider-faastic"
	}
	if c.http == nil {
		c.http = &http.Client{Timeout: defaultTimeout}
	} else {
		hc := *cfg.HTTPClient // a shallow copy: the caller's client stays as it is
		c.http = &hc
	}
	// The API never redirects. Following one would re-send the bearer token
	// (and on 307/308 the body) to the new location, and on 301/302/303 turn
	// a write into a body-less GET whose 2xx looks like success. A 3xx
	// becomes an APIError instead (see parseError).
	c.http.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	if c.maxAttempts <= 0 {
		c.maxAttempts = defaultMaxAttempts
	}
	if c.baseDelay <= 0 {
		c.baseDelay = defaultBaseDelay
	}
	if c.sleep == nil {
		c.sleep = sleepCtx
	}
	if c.newKey == nil {
		c.newKey = newUUIDv4
	}
	if c.logf == nil {
		c.logf = func(context.Context, string, map[string]any) {}
	}
	return c, nil
}

// Endpoint returns the base URL without a trailing slash.
func (c *Client) Endpoint() string { return c.endpoint }

// SetOrganization fixes the organization every org-scoped call goes to. A
// token is bound to one organization; the provider sets it from WhoAmI.
func (c *Client) SetOrganization(id string) {
	c.orgMu.Lock()
	c.orgID = id
	c.orgMu.Unlock()
}

// Organization returns the organization set by SetOrganization.
func (c *Client) Organization() string {
	c.orgMu.RLock()
	defer c.orgMu.RUnlock()
	return c.orgID
}

// orgPath returns /v1/orgs/<org> followed by the escaped segments.
func (c *Client) orgPath(segments ...string) string {
	var b strings.Builder
	b.WriteString("/v1/orgs/")
	b.WriteString(seg(c.Organization()))
	for _, s := range segments {
		b.WriteString("/")
		b.WriteString(seg(s))
	}
	return b.String()
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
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

// requestOpts are the per-call deviations from the default policy.
type requestOpts struct {
	noAuth  bool // public endpoint: no Authorization header
	noRetry bool // exactly one attempt, whatever the outcome
	// idemKey is the caller's Idempotency-Key for a route that honours it
	// (the ordering routes, platform PR #128): the request is then retried
	// like a GET, and a 409 idempotency_key_in_progress is waited out.
	idemKey string
}

// Do sends one logical request with the retry policy and decodes a 2xx body
// into out (when out is non-nil). path starts with /v1/ and has its dynamic
// segments escaped already. Exported for tests.
func (c *Client) Do(ctx context.Context, method, path string, query url.Values, body, out any) error {
	return c.do(ctx, method, path, query, body, out, requestOpts{})
}

// repeatable reports a request that may be sent again after it may have
// reached the server: an idempotent method, or an order with its key.
func repeatable(method string, opts requestOpts) bool {
	return idempotentMethod(method) || opts.idemKey != ""
}

// idempotentMethod reports a method whose repetition is harmless. A POST or
// PATCH that may have reached the server is repeated only with a caller key
// on a route that honours it (the ordering routes, platform PR #128).
func idempotentMethod(m string) bool {
	return m == http.MethodGet || m == http.MethodHead || m == http.MethodPut || m == http.MethodDelete
}

func (c *Client) do(ctx context.Context, method, path string, query url.Values, body, out any, opts requestOpts) error {
	var payload []byte
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("%s %s: encode request: %w", method, path, err)
		}
		payload = b
	}
	key := opts.idemKey
	if key == "" && method == http.MethodPost {
		// One key per logical operation, reused unchanged across its retries.
		// The ordering routes honour it (PR #128); others ignore it.
		key = c.newKey()
	}
	target := c.endpoint + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}

	attempt := 0
	for {
		attempt++
		start := c.now()
		resp, err := c.send(ctx, method, target, payload, key, opts)
		if err != nil {
			c.log(ctx, method, path, 0, attempt, start, "")
			terr := fmt.Errorf("cannot reach %s: %w", c.endpoint, err)
			// A transport error may come after the server acted: repeat only
			// idempotent requests.
			if ctx.Err() != nil || opts.noRetry || attempt >= c.maxAttempts || !repeatable(method, opts) {
				return terr
			}
			if serr := c.sleep(ctx, c.backoff(attempt)); serr != nil {
				return terr
			}
			continue
		}
		raw, rerr := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
		_ = resp.Body.Close()
		if rerr != nil {
			c.log(ctx, method, path, resp.StatusCode, attempt, start, "")
			terr := fmt.Errorf("cannot reach %s: read response: %w", c.endpoint, rerr)
			if ctx.Err() != nil || opts.noRetry || attempt >= c.maxAttempts || !repeatable(method, opts) {
				return terr
			}
			if serr := c.sleep(ctx, c.backoff(attempt)); serr != nil {
				return terr
			}
			continue
		}

		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			c.log(ctx, method, path, resp.StatusCode, attempt, start, "")
			if out == nil || resp.StatusCode == http.StatusNoContent || len(bytes.TrimSpace(raw)) == 0 {
				return nil
			}
			if err := json.Unmarshal(raw, out); err != nil {
				return fmt.Errorf("%s %s: decode response (HTTP %d): %w", method, path, resp.StatusCode, err)
			}
			return nil
		}

		apiErr := c.parseError(method, path, resp, raw)
		c.log(ctx, method, path, resp.StatusCode, attempt, start, apiErr.Code)
		if opts.noRetry || attempt >= c.maxAttempts {
			return apiErr
		}

		switch resp.StatusCode {
		case http.StatusTooManyRequests:
			// Refused before it ran: safe to repeat for every method.
			d := apiErr.RetryAfter
			if d > maxShortRetryAfter {
				return apiErr
			}
			if d <= 0 {
				d = c.backoff(attempt)
			}
			if err := c.sleep(ctx, d); err != nil {
				return apiErr
			}
			continue
		case http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
			if !repeatable(method, opts) {
				return apiErr
			}
			d := apiErr.RetryAfter
			if d <= 0 || d > maxShortRetryAfter {
				d = c.backoff(attempt)
			}
			if err := c.sleep(ctx, d); err != nil {
				return apiErr
			}
			continue
		case http.StatusConflict:
			// The first attempt of this order is still running on the server.
			if opts.idemKey == "" || apiErr.Code != CodeIdempotencyInProgress {
				return apiErr
			}
			if err := c.sleep(ctx, c.backoff(attempt)); err != nil {
				return apiErr
			}
			continue
		case http.StatusInternalServerError:
			// A 500 may have changed something: only a read is repeated.
			if method != http.MethodGet {
				return apiErr
			}
			if err := c.sleep(ctx, c.backoff(attempt)); err != nil {
				return apiErr
			}
			continue
		default:
			return apiErr
		}
	}
}

func (c *Client) send(ctx context.Context, method, target string, payload []byte, key string, opts requestOpts) (*http.Response, error) {
	var rd io.Reader
	if payload != nil {
		rd = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, method, target, rd)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", c.userAgent)
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if !opts.noAuth && c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	return c.http.Do(req)
}

// backoff is the delay before attempt n+1: BaseDelay * 2^(n-1), times a
// random factor in [0.8, 1.2].
func (c *Client) backoff(n int) time.Duration {
	if n < 1 {
		n = 1
	}
	d := c.baseDelay << (n - 1)
	f := 0.8 + 0.4*rand.Float64() //nolint:gosec // jitter, not a secret
	return time.Duration(float64(d) * f)
}

// errorBody is the API's error envelope: {"error": {"code", "message", "details"}}.
type errorBody struct {
	Error struct {
		Code    string         `json:"code"`
		Message string         `json:"message"`
		Details map[string]any `json:"details"`
	} `json:"error"`
}

func (c *Client) parseError(method, path string, resp *http.Response, raw []byte) *APIError {
	e := &APIError{
		Method:     method,
		Path:       path,
		Endpoint:   c.endpoint,
		Status:     resp.StatusCode,
		RetryAfter: parseRetryAfter(resp.Header.Get("Retry-After"), c.now()),
	}
	var eb errorBody
	if len(bytes.TrimSpace(raw)) > 0 && json.Unmarshal(raw, &eb) == nil {
		e.Code, e.Message, e.Details = eb.Error.Code, eb.Error.Message, eb.Error.Details
	}
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		// Name at most the host of the Location: its path or query may carry anything.
		to := ""
		if loc, err := resp.Location(); err == nil && loc.Hostname() != "" {
			to = " to " + loc.Hostname()
		}
		e.Message = fmt.Sprintf("the API answered with a redirect (HTTP %d)%s, which the provider does not follow; "+
			"check the endpoint", resp.StatusCode, to)
	}
	if e.Message == "" {
		e.Message = http.StatusText(resp.StatusCode)
		if e.Message == "" {
			e.Message = "HTTP " + strconv.Itoa(resp.StatusCode)
		}
	}
	return e
}

// parseRetryAfter reads delta-seconds or an HTTP date; 0 when absent or bad.
func parseRetryAfter(v string, now time.Time) time.Duration {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0
	}
	if secs, err := strconv.Atoi(v); err == nil {
		if secs < 0 {
			return 0
		}
		return time.Duration(secs) * time.Second
	}
	if t, err := http.ParseTime(v); err == nil {
		if d := t.Sub(now); d > 0 {
			return d
		}
	}
	return 0
}

func (c *Client) log(ctx context.Context, method, path string, status, attempt int, start time.Time, code string) {
	c.logf(ctx, "faastic api request", map[string]any{
		"method":      method,
		"path":        path,
		"status":      status,
		"attempt":     attempt,
		"duration_ms": c.now().Sub(start).Milliseconds(),
		"code":        code,
	})
}

// seg escapes one dynamic path segment.
func seg(s string) string { return url.PathEscape(s) }
