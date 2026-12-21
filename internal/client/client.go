// Copyright (c) 2021, SailPoint Technologies, Inc. All rights reserved.
package client

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/sailpoint-oss/sailpoint-cli/internal/config"
)

type Client interface {
	Get(ctx context.Context, url string, headers map[string]string) (*http.Response, error)
	Delete(ctx context.Context, url string, params map[string]string, headers map[string]string) (*http.Response, error)
	Post(ctx context.Context, url string, contentType string, body io.Reader, headers map[string]string) (*http.Response, error)
	Put(ctx context.Context, url string, contentType string, body io.Reader, headers map[string]string) (*http.Response, error)
	Patch(ctx context.Context, url string, body io.Reader, headers map[string]string) (*http.Response, error)
}

// SpClient provides access to SP APIs.
type SpClient struct {
	cfg    config.CLIConfig
	client *http.Client

	tokenMu     sync.Mutex // guards the token fields and serializes token lookups
	accessToken string
	tokenUntil  time.Time // reuse accessToken until this time

	// fetchToken and now replace config.GetAuthToken and time.Now in tests.
	fetchToken func() (string, error)
	now        func() time.Time
}

const (
	// tokenRefreshMargin is how long before expiry a cached token is looked up again, so a
	// request never starts with a token that is about to expire.
	tokenRefreshMargin = 60 * time.Second
	// tokenCacheFallback is how long a token with no readable expiry is reused.
	tokenCacheFallback = time.Minute
)

// NewSpClient builds a client that retries GET, PUT, and DELETE on 500, 502, 503, and 504,
// retries POST and PATCH on 502 and 503, and retries every method on 429, when the body can be
// sent again. See RetryingHTTPClient for the wait and timeout rules.
func NewSpClient(cfg config.CLIConfig) Client {
	return &SpClient{
		cfg:    cfg,
		client: RetryingHTTPClient(),
	}
}

func (c *SpClient) Get(ctx context.Context, url string, headers map[string]string) (*http.Response, error) {
	target, sendAuth, err := c.resolveUrl(url)
	if err != nil {
		return nil, err
	}

	var accessToken string
	if sendAuth {
		token, err := c.ensureAccessToken(ctx)
		if err != nil {
			return nil, err
		}
		accessToken = token
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	if sendAuth {
		req.Header.Add("Authorization", "Bearer "+accessToken)
	}

	// Add any additional headers
	for k, v := range headers {
		req.Header.Add(k, v)
	}

	debugRequest(c.cfg.Debug, req)

	resp, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}

	debugResponse(c.cfg.Debug, resp)
	return resp, nil
}

func (c *SpClient) Delete(ctx context.Context, url string, params map[string]string, headers map[string]string) (*http.Response, error) {
	target, sendAuth, err := c.resolveUrl(url)
	if err != nil {
		return nil, err
	}

	var accessToken string
	if sendAuth {
		token, err := c.ensureAccessToken(ctx)
		if err != nil {
			return nil, err
		}
		accessToken = token
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, target, nil)
	if err != nil {
		return nil, err
	}
	if sendAuth {
		req.Header.Add("Authorization", "Bearer "+accessToken)
	}

	// Add any additional headers
	for k, v := range headers {
		req.Header.Add(k, v)
	}

	debugRequest(c.cfg.Debug, req)

	if params != nil {
		q := req.URL.Query()
		for k, v := range params {
			q.Add(k, v)
		}
		req.URL.RawQuery = q.Encode()
	}

	resp, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}

	debugResponse(c.cfg.Debug, resp)
	return resp, nil
}

func (c *SpClient) Post(ctx context.Context, url string, contentType string, body io.Reader, headers map[string]string) (*http.Response, error) {
	target, sendAuth, err := c.resolveUrl(url)
	if err != nil {
		return nil, err
	}

	var accessToken string
	if sendAuth {
		token, err := c.ensureAccessToken(ctx)
		if err != nil {
			return nil, err
		}
		accessToken = token
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, body)
	if err != nil {
		return nil, err
	}

	req.Header.Add("Content-Type", contentType)
	if sendAuth {
		req.Header.Add("Authorization", "Bearer "+accessToken)
	}

	// Add any additional headers
	for k, v := range headers {
		req.Header.Add(k, v)
	}

	debugRequest(c.cfg.Debug, req)

	resp, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}
	debugResponse(c.cfg.Debug, resp)
	return resp, nil
}

func (c *SpClient) Put(ctx context.Context, url string, contentType string, body io.Reader, headers map[string]string) (*http.Response, error) {
	target, sendAuth, err := c.resolveUrl(url)
	if err != nil {
		return nil, err
	}

	var accessToken string
	if sendAuth {
		token, err := c.ensureAccessToken(ctx)
		if err != nil {
			return nil, err
		}
		accessToken = token
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPut, target, body)
	if err != nil {
		return nil, err
	}
	req.Header.Add("Content-Type", contentType)
	if sendAuth {
		req.Header.Add("Authorization", "Bearer "+accessToken)
	}

	// Add any additional headers
	for k, v := range headers {
		req.Header.Add(k, v)
	}

	debugRequest(c.cfg.Debug, req)

	resp, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}

	debugResponse(c.cfg.Debug, resp)

	return resp, nil
}

func (c *SpClient) Patch(ctx context.Context, url string, body io.Reader, headers map[string]string) (*http.Response, error) {
	target, sendAuth, err := c.resolveUrl(url)
	if err != nil {
		return nil, err
	}

	var accessToken string
	if sendAuth {
		token, err := c.ensureAccessToken(ctx)
		if err != nil {
			return nil, err
		}
		accessToken = token
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPatch, target, body)
	if err != nil {
		return nil, err
	}
	if sendAuth {
		req.Header.Add("Authorization", "Bearer "+accessToken)
	}

	// Add any additional headers
	for k, v := range headers {
		req.Header.Add(k, v)
	}

	debugRequest(c.cfg.Debug, req)

	resp, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}

	debugResponse(c.cfg.Debug, resp)

	return resp, nil
}

// ensureAccessToken returns a current access token. It holds tokenMu while it reads the
// configuration, because config.GetAuthToken uses viper's global state and the keyring, which
// are not safe for concurrent use. Callers such as the interactive picker send requests from
// several goroutines at once.
//
// A lookup reads the configuration and the keyring and takes a few hundred milliseconds, so the
// token is kept until shortly before it expires. Without the cache, every request of a paged
// listing waits for its own lookup, one after the other.
func (c *SpClient) ensureAccessToken(ctx context.Context) (string, error) {
	c.tokenMu.Lock()
	defer c.tokenMu.Unlock()

	now := time.Now
	if c.now != nil {
		now = c.now
	}
	if c.accessToken != "" && now().Before(c.tokenUntil) {
		return c.accessToken, nil
	}

	fetch := config.GetAuthToken
	if c.fetchToken != nil {
		fetch = c.fetchToken
	}
	token, err := fetch()
	if err != nil {
		return "", err
	}

	c.accessToken = token
	if expiry, ok := tokenExpiry(token); ok {
		c.tokenUntil = expiry.Add(-tokenRefreshMargin)
	} else {
		c.tokenUntil = now().Add(tokenCacheFallback)
	}

	return token, nil
}

// tokenExpiry reads the exp claim of a JWT without checking its signature. The server checks
// the token. This only decides when to look it up again.
func tokenExpiry(token string) (time.Time, bool) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return time.Time{}, false
	}
	payload, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		return time.Time{}, false
	}
	var claims struct {
		Exp json.Number `json:"exp"`
	}
	if err := json.Unmarshal(payload, &claims); err != nil || claims.Exp == "" {
		return time.Time{}, false
	}
	seconds, err := claims.Exp.Float64()
	if err != nil || seconds <= 0 {
		return time.Time{}, false
	}
	return time.Unix(int64(seconds), 0), true
}

// resolveUrl determines the absolute url for a request and whether the
// configured tenant credentials may be attached to it.
//
// A relative path is resolved against the configured tenant base url. An
// absolute url is only accepted when it points at the same origin as the
// configured tenant, so that an endpoint override cannot send the tenant
// access token to another host. Loopback overrides stay available for local
// connector development and are always called without credentials.
func (c *SpClient) resolveUrl(rawURL string) (string, bool, error) {
	trimmed := strings.TrimSpace(rawURL)

	u, err := url.Parse(trimmed)
	if err != nil {
		return "", false, fmt.Errorf("invalid request url %q: %v", rawURL, err)
	}

	// A relative path always belongs to the configured tenant.
	if u.Scheme == "" && u.Host == "" && u.Opaque == "" {
		base := strings.TrimSuffix(config.GetBaseUrl(), "/")
		if base == "" {
			if err := config.CheckEnvironment(); err != nil {
				return "", false, err
			}
			return "", false, fmt.Errorf("no tenant base url is configured, run \"sail env update\" or set SAIL_BASE_URL")
		}
		return base + trimmed, true, nil
	}

	// Reject anything that is neither a plain relative path nor a complete
	// url, such as the protocol relative form "//example.com/path".
	if u.Scheme == "" || u.Host == "" || u.Opaque != "" {
		return "", false, fmt.Errorf("request url %q must either be a path or a complete url", rawURL)
	}

	if u.User != nil {
		return "", false, fmt.Errorf("request url %q must not include credentials", rawURL)
	}

	// Local connector instances are reached without tenant credentials.
	if isLoopbackHost(u.Hostname()) {
		return u.String(), false, nil
	}

	base, err := url.Parse(strings.TrimSuffix(config.GetBaseUrl(), "/"))
	if err != nil || base.Host == "" {
		return "", false, fmt.Errorf("no valid tenant base url is configured, run \"sail env create\" or set SAIL_BASE_URL")
	}

	if !sameOrigin(base, u) {
		return "", false, fmt.Errorf("refusing to send tenant credentials to %q, which is not the configured tenant %q", origin(u), origin(base))
	}

	return u.String(), true, nil
}

// sameOrigin reports whether two urls share a scheme, host and port.
func sameOrigin(a *url.URL, b *url.URL) bool {
	return strings.EqualFold(a.Scheme, b.Scheme) &&
		strings.EqualFold(a.Hostname(), b.Hostname()) &&
		port(a) == port(b)
}

// port returns the explicit port of u, or the default port for its scheme.
func port(u *url.URL) string {
	if p := u.Port(); p != "" {
		return p
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
		return "443"
	case "http":
		return "80"
	default:
		return ""
	}
}

// origin returns the scheme, host and port of u for use in error messages.
func origin(u *url.URL) string {
	return strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Host)
}

// isLoopbackHost reports whether host refers to the local machine.
func isLoopbackHost(host string) bool {
	host = strings.ToLower(host)
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsLoopback()
	}
	return false
}
