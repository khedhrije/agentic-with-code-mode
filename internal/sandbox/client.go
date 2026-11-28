package sandbox

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

// Client is the api-side Engine: it runs programs by POSTing them to the
// sandbox service and reading the NDJSON stream back. Tool calls do not
// flow through this client: the sandbox service calls the api callback
// endpoint directly, so the Dispatcher passed to Run is ignored (the
// parameter exists so both Engine implementations share one signature).
const (
	clientScanMaxLine = 8 << 20
	clientExtraWait   = 10 * time.Second
)

// Retry policy for execute requests refused before the run started.
const clientMaxAttempts = 3

var clientBackoff = []time.Duration{250 * time.Millisecond, 750 * time.Millisecond}

type Client struct {
	baseURL string
	limits  Limits
	hc      *http.Client
}

var _ Engine = (*Client)(nil)

// NewClient builds the engine for the sandbox service at baseURL
// (for example "http://sandbox:8081"). limits fill any zero field of a
// RunRequest before it is sent.
func NewClient(baseURL string, limits Limits) *Client {
	return &Client{
		baseURL: baseURL,
		limits:  limits,
		hc:      &http.Client{},
	}
}

// Run streams logs to onLog as they arrive and returns the final result.
// The HTTP timeout is the run's wall clock plus a fixed margin.
func (c *Client) Run(ctx context.Context, req RunRequest, dispatch Dispatcher, onLog func(LogLine)) (*RunResult, error) {
	_ = dispatch // tool calls go through the service -> api callback, not this client
	if onLog == nil {
		onLog = func(LogLine) {}
	}
	req.Limits = fillLimits(req.Limits, c.limits)

	payload, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("encode run request: %w", err)
	}

	ctx, cancel := context.WithTimeout(ctx, req.Limits.WallClock+clientExtraWait)
	defer cancel()

	// A 429 (concurrency cap) or a transport blip arrives before the run
	// has started, so retrying the request is safe: nothing has executed.
	var lastErr error
	for attempt := 1; attempt <= clientMaxAttempts; attempt++ {
		httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/v1/execute", bytes.NewReader(payload))
		if err != nil {
			return nil, fmt.Errorf("build execute request: %w", err)
		}
		httpReq.Header.Set("Content-Type", "application/json")

		resp, err := c.hc.Do(httpReq)
		if err == nil {
			if resp.StatusCode != http.StatusOK {
				body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
				_ = resp.Body.Close()
				err = fmt.Errorf("sandbox service returned status %d: %s", resp.StatusCode, string(body))
				if resp.StatusCode == http.StatusTooManyRequests && attempt < clientMaxAttempts {
					lastErr = err
					if werr := sleepCtx(ctx, clientBackoff[attempt-1]); werr != nil {
						return nil, werr
					}
					continue
				}
				return nil, err
			}
			return c.readStream(ctx, resp, onLog)
		}
		lastErr = fmt.Errorf("call sandbox service: %w", err)
		if attempt < clientMaxAttempts && ctx.Err() == nil {
			if werr := sleepCtx(ctx, clientBackoff[attempt-1]); werr != nil {
				return nil, werr
			}
			continue
		}
		return nil, lastErr
	}
	return nil, lastErr
}

// readStream consumes the NDJSON response of a started execution.
func (c *Client) readStream(ctx context.Context, resp *http.Response, onLog func(LogLine)) (*RunResult, error) {
	defer resp.Body.Close()
	var result *RunResult
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 64*1024), clientScanMaxLine)
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var head struct {
			Type string `json:"type"`
		}
		if err := json.Unmarshal(line, &head); err != nil {
			return nil, fmt.Errorf("decode stream line %q: %w", string(line), err)
		}
		switch head.Type {
		case "log":
			var wl wireLogLine
			if err := json.Unmarshal(line, &wl); err != nil {
				return nil, fmt.Errorf("decode log line: %w", err)
			}
			onLog(LogLine{Level: wl.Level, Text: wl.Text})
		case "done":
			var wd wireDone
			if err := json.Unmarshal(line, &wd); err != nil {
				return nil, fmt.Errorf("decode done line: %w", err)
			}
			result = &RunResult{
				OK:      wd.OK,
				Return:  wd.Return,
				Error:   wd.Error,
				Logs:    wd.Logs,
				Metrics: wd.Metrics,
			}
		default:
			return nil, fmt.Errorf("unknown stream record type %q", head.Type)
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read sandbox stream: %w", err)
	}
	if result == nil {
		return nil, fmt.Errorf("sandbox stream ended without a done record")
	}
	return result, nil
}

// Ping checks the service health endpoint.
func (c *Client) Ping(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/healthz", nil)
	if err != nil {
		return fmt.Errorf("build health request: %w", err)
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return fmt.Errorf("sandbox health check: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("sandbox health check: status %d", resp.StatusCode)
	}
	return nil
}

func fillLimits(req, defaults Limits) Limits {
	if req.WallClock <= 0 {
		req.WallClock = defaults.WallClock
	}
	if req.Compute <= 0 {
		req.Compute = defaults.Compute
	}
	if req.MaxToolCalls <= 0 {
		req.MaxToolCalls = defaults.MaxToolCalls
	}
	if req.MaxCodeBytes <= 0 {
		req.MaxCodeBytes = defaults.MaxCodeBytes
	}
	if req.MaxParallelCalls <= 0 {
		req.MaxParallelCalls = defaults.MaxParallelCalls
	}
	if req.MaxDataBytes <= 0 {
		req.MaxDataBytes = defaults.MaxDataBytes
	}
	return req
}

// sleepCtx waits for d or until ctx is done.
func sleepCtx(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}
