// Package hubclient provides a thread-safe loopback HTTP client for the local
// AgyMate Hub with isolated proxy-free transport, automatic X-AgyMate-Token
// injection, and transparent 401 token-rotation retry.
package hubclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/realchendahuang/AgyMate/internal/config"
)

const (
	// HeaderToken is the authentication header required by the local Hub.
	HeaderToken = "X-AgyMate-Token"

	// DefaultListenAddr is used when no ListenAddr or BaseURL is supplied.
	DefaultListenAddr = "127.0.0.1:3778"

	// DefaultTimeout is applied when callers do not set a context deadline.
	DefaultTimeout = 5 * time.Second

	maxResponseBytes = 16 << 20 // 16 MiB safety cap for buffered reads
	maxDrainBytes    = 64 << 10 // 64 KiB cap when draining a 401 body before retry
)

// StatusError represents a non-2xx HTTP response returned by the local Hub.
type StatusError struct {
	StatusCode int
	Body       string
}

func (e *StatusError) Error() string {
	if e.Body == "" {
		return fmt.Sprintf("hub returned HTTP %d", e.StatusCode)
	}
	return fmt.Sprintf("hub returned HTTP %d: %s", e.StatusCode, e.Body)
}

// Options configures a Client instance.
type Options struct {
	// ListenAddr is the Hub host:port (e.g. "127.0.0.1:3778"). Ignored if BaseURL is set.
	ListenAddr string
	// BaseURL optionally overrides the full base URL (e.g. httptest.Server.URL).
	BaseURL string
	// TokenLoader returns the current Hub auth token. Defaults to config.LoadHubToken.
	TokenLoader func() string
	// Timeout is the default per-request timeout when ctx has no deadline. Defaults to DefaultTimeout.
	Timeout time.Duration
	// Transport optionally overrides the HTTP RoundTripper. Defaults to an isolated
	// loopback transport with Proxy: nil so system HTTP_PROXY cannot hijack localhost calls.
	Transport http.RoundTripper
}

// Client is a thread-safe HTTP client targeting the local AgyMate Hub.
type Client struct {
	baseURL     string
	httpClient  *http.Client
	tokenLoader func() string
	timeout     time.Duration

	mu          sync.RWMutex
	cachedToken string
}

// New creates a Client for the given Hub ListenAddr using default loopback transport
// and config.LoadHubToken.
func New(listenAddr string) *Client {
	return NewWithOptions(Options{ListenAddr: listenAddr})
}

// NewWithOptions creates a Client with custom options (useful for tests or custom timeouts).
func NewWithOptions(opts Options) *Client {
	base := strings.TrimSpace(opts.BaseURL)
	if base == "" {
		base = NormalizeBaseURL(opts.ListenAddr)
	} else {
		base = NormalizeBaseURL(base)
	}

	loader := opts.TokenLoader
	if loader == nil {
		loader = config.LoadHubToken
	}

	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}

	tr := opts.Transport
	if tr == nil {
		tr = NewLoopbackTransport()
	}

	return &Client{
		baseURL:     base,
		httpClient:  &http.Client{Transport: tr},
		tokenLoader: loader,
		timeout:     timeout,
	}
}

// NewLoopbackTransport returns an isolated http.Transport that never uses system proxies.
func NewLoopbackTransport() *http.Transport {
	return &http.Transport{
		Proxy:               nil, // loopback Hub requests must bypass system HTTP_PROXY
		MaxIdleConns:        8,
		MaxIdleConnsPerHost: 8,
		IdleConnTimeout:     30 * time.Second,
	}
}

// NormalizeBaseURL turns a ListenAddr (such as "127.0.0.1:3778") or full base URL
// into a canonical base URL without a trailing slash.
func NormalizeBaseURL(addr string) string {
	s := strings.TrimSpace(addr)
	if s == "" {
		s = DefaultListenAddr
	}
	s = strings.TrimRight(s, "/")
	if strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://") {
		return s
	}
	return "http://" + s
}

// BaseURL returns the normalized base URL of this client.
func (c *Client) BaseURL() string {
	return c.baseURL
}

func (c *Client) resolveURL(pathOrURL string) string {
	p := strings.TrimSpace(pathOrURL)
	if strings.HasPrefix(p, "http://") || strings.HasPrefix(p, "https://") {
		return p
	}
	if p == "" {
		return c.baseURL
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return c.baseURL + p
}

func (c *Client) currentToken() string {
	c.mu.RLock()
	tok := c.cachedToken
	c.mu.RUnlock()
	if tok != "" {
		return tok
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cachedToken != "" {
		return c.cachedToken
	}
	c.cachedToken = strings.TrimSpace(c.tokenLoader())
	return c.cachedToken
}

// refreshToken reloads the token from disk/loader after a 401 response.
// It returns (newToken, true) when a different non-empty token is available to retry.
func (c *Client) refreshToken(failedToken string) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	// Another concurrent goroutine may have already rotated the cached token.
	if c.cachedToken != "" && c.cachedToken != failedToken {
		return c.cachedToken, true
	}

	fresh := strings.TrimSpace(c.tokenLoader())
	c.cachedToken = fresh
	if fresh == "" || fresh == failedToken {
		return fresh, false
	}
	return fresh, true
}

func (c *Client) doOnce(ctx context.Context, method, fullURL string, body []byte, token string) (*http.Response, error) {
	var bodyReader io.Reader
	if body != nil {
		bodyReader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, fullURL, bodyReader)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set(HeaderToken, token)
	}
	return c.httpClient.Do(req)
}

// DoRaw executes an HTTP request against the Hub, automatically attaching X-AgyMate-Token
// and retrying once with a freshly reloaded token if the Hub responds with HTTP 401.
// The caller is responsible for closing resp.Body when err == nil.
func (c *Client) DoRaw(ctx context.Context, method, pathOrURL string, body []byte) (*http.Response, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	var cancel context.CancelFunc
	if _, hasDeadline := ctx.Deadline(); !hasDeadline && c.timeout > 0 {
		ctx, cancel = context.WithTimeout(ctx, c.timeout)
	}

	fullURL := c.resolveURL(pathOrURL)
	tok := c.currentToken()

	resp, err := c.doOnce(ctx, method, fullURL, body, tok)
	if err != nil {
		if cancel != nil {
			cancel()
		}
		return nil, err
	}

	if resp.StatusCode == http.StatusUnauthorized {
		if fresh, changed := c.refreshToken(tok); changed {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxDrainBytes))
			_ = resp.Body.Close()

			resp, err = c.doOnce(ctx, method, fullURL, body, fresh)
			if err != nil {
				if cancel != nil {
					cancel()
				}
				return nil, err
			}
		}
	}

	if cancel != nil {
		resp.Body = &cancelOnCloseBody{ReadCloser: resp.Body, cancel: cancel}
	}
	return resp, nil
}

// GetRaw performs an HTTP GET and returns the raw response body bytes.
// Non-2xx responses return a *StatusError.
func (c *Client) GetRaw(ctx context.Context, path string) ([]byte, error) {
	resp, err := c.DoRaw(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, &StatusError{
			StatusCode: resp.StatusCode,
			Body:       strings.TrimSpace(string(raw)),
		}
	}
	return raw, nil
}

// DoJSON sends an HTTP request with an optional JSON body and decodes a JSON response into out.
// If body is already a []byte or json.RawMessage, it is sent as-is; otherwise it is JSON-marshaled.
// Non-2xx responses return a *StatusError.
func (c *Client) DoJSON(ctx context.Context, method, path string, body any, out any) error {
	var payload []byte
	if body != nil {
		switch b := body.(type) {
		case []byte:
			payload = b
		case json.RawMessage:
			payload = b
		default:
			var err error
			payload, err = json.Marshal(body)
			if err != nil {
				return fmt.Errorf("marshal request body: %w", err)
			}
		}
	}

	resp, err := c.DoRaw(ctx, method, path, payload)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return &StatusError{
			StatusCode: resp.StatusCode,
			Body:       strings.TrimSpace(string(raw)),
		}
	}
	if out != nil && len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("decode response JSON: %w", err)
		}
	}
	return nil
}

// GetJSON performs a JSON GET request and unmarshals the response into out.
func (c *Client) GetJSON(ctx context.Context, path string, out any) error {
	return c.DoJSON(ctx, http.MethodGet, path, nil, out)
}

// PostJSON performs a JSON POST request and optionally unmarshals the response into out.
func (c *Client) PostJSON(ctx context.Context, path string, body any, out any) error {
	return c.DoJSON(ctx, http.MethodPost, path, body, out)
}

// PutJSON performs a JSON PUT request and optionally unmarshals the response into out.
func (c *Client) PutJSON(ctx context.Context, path string, body any, out any) error {
	return c.DoJSON(ctx, http.MethodPut, path, body, out)
}

// Health probes the local Hub's /api/health endpoint.
func (c *Client) Health(ctx context.Context) error {
	_, err := c.GetRaw(ctx, "/api/health")
	return err
}

// IsStatusError reports whether err is a *StatusError and returns it.
func IsStatusError(err error) (*StatusError, bool) {
	var se *StatusError
	if errors.As(err, &se) {
		return se, true
	}
	return nil, false
}

type cancelOnCloseBody struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (c *cancelOnCloseBody) Close() error {
	err := c.ReadCloser.Close()
	c.cancel()
	return err
}
