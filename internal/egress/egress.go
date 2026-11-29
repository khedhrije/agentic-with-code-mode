// Package egress is the outbound adapter behind the virtual tools:
// http.request (guarded HTTP to any domain), web.search and web.fetch
// (DeepSeek server-side search). The sandbox has no network of its
// own: every outbound byte flows through here, where the policy and
// the SSRF checks apply.
package egress

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Limits for one outbound request.
const (
	MaxBodyBytes  = 256 << 10 // 256 KiB response body cap
	RequestBudget = 30 * time.Second
)

// ErrBlocked reports a request rejected before it left (SSRF, scheme).
var ErrBlocked = errors.New("egress blocked")

// Client executes guarded HTTP calls and web search.
type Client struct {
	searchBase string
	searchKey  string
	http       *http.Client
}

// New builds the client. searchBase/searchKey are the DeepSeek
// endpoint credentials used for web.search and web.fetch.
func New(searchBase, searchKey string) *Client {
	return &Client{
		searchBase: strings.TrimRight(searchBase, "/"),
		searchKey:  searchKey,
		http: &http.Client{
			Timeout: RequestBudget,
			// No redirect following: a 3xx is returned as-is with its
			// Location header, so the program (and the audit) sees the
			// real endpoint.
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
}

// Response is the guarded HTTP result handed back to the sandbox.
type Response struct {
	Status     int               `json:"status"`
	StatusText string            `json:"status_text"`
	Headers    map[string]string `json:"headers"`
	Body       string            `json:"body"`
}

// Do executes one outbound request after SSRF validation. The domain
// policy and approvals are decided by the caller (agent): this layer
// only guarantees the request itself is safe to attempt.
func (c *Client) Do(ctx context.Context, method, rawURL string, headers map[string]string, body []byte) (*Response, error) {
	if method == "" {
		method = http.MethodGet
	}
	method = strings.ToUpper(method)
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
	default:
		return nil, fmt.Errorf("method %q not allowed", method)
	}

	parsed, err := url.Parse(rawURL)
	if err != nil {
		return nil, fmt.Errorf("invalid url: %w", err)
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return nil, fmt.Errorf("%w: scheme %q", ErrBlocked, parsed.Scheme)
	}
	if parsed.User != nil {
		return nil, fmt.Errorf("%w: credentials in url", ErrBlocked)
	}
	if err := checkHost(parsed.Hostname()); err != nil {
		return nil, err
	}

	var reader io.Reader
	if len(body) > 0 {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, rawURL, reader)
	if err != nil {
		return nil, fmt.Errorf("build request: %w", err)
	}
	for k, v := range headers {
		switch strings.ToLower(k) {
		case "host", "content-length", "transfer-encoding", "connection":
			continue // hop-by-hop or protected headers
		}
		req.Header.Set(k, v)
	}
	if req.Header.Get("Content-Type") == "" && len(body) > 0 {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("User-Agent", "codemode-agent/1.0")

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("egress request: %w", err)
	}
	defer resp.Body.Close()

	out := &Response{
		Status:     resp.StatusCode,
		StatusText: resp.Status,
		Headers:    map[string]string{},
	}
	for k, v := range resp.Header {
		out.Headers[k] = strings.Join(v, ", ")
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, MaxBodyBytes))
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}
	out.Body = string(data)
	return out, nil
}

// checkHost rejects private, loopback, link-local and non-routable
// destinations (SSRF guard) — the sandbox must never reach internal
// services through the egress door.
func checkHost(host string) error {
	ips, err := net.LookupIP(host)
	if err != nil {
		return fmt.Errorf("resolve host: %w", err)
	}
	for _, ip := range ips {
		if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() ||
			ip.IsLinkLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast() {
			return fmt.Errorf("%w: host %s resolves to a private address", ErrBlocked, host)
		}
	}
	return nil
}

// Search runs one web query through the DeepSeek Search API and
// returns the raw results JSON (title, url, snippet, summary…).
func (c *Client) Search(ctx context.Context, query string, count int) (json.RawMessage, error) {
	if strings.TrimSpace(query) == "" {
		return nil, errors.New("empty query")
	}
	if count < 1 || count > 10 {
		count = 5
	}
	payload, err := json.Marshal(map[string]any{
		"query":        query,
		"count":        count,
		"need_content": false,
	})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		c.searchBase+"/v1/tools/search", bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.searchKey)
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("web search: %w", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, MaxBodyBytes))
	if err != nil {
		return nil, fmt.Errorf("web search: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("web search: %s: %s", resp.Status, truncate(data, 200))
	}
	return json.RawMessage(data), nil
}

// Fetch reads one web page as Markdown through the DeepSeek Fetch API.
func (c *Client) Fetch(ctx context.Context, rawURL string) (json.RawMessage, error) {
	if strings.TrimSpace(rawURL) == "" {
		return nil, errors.New("empty url")
	}
	payload, err := json.Marshal(map[string]string{"url": rawURL})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		c.searchBase+"/v1/tools/fetch", bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.searchKey)
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("web fetch: %w", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, MaxBodyBytes))
	if err != nil {
		return nil, fmt.Errorf("web fetch: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("web fetch: %s: %s", resp.Status, truncate(data, 200))
	}
	return json.RawMessage(data), nil
}

func truncate(b []byte, max int) string {
	if len(b) > max {
		return string(b[:max]) + "…"
	}
	return string(b)
}
