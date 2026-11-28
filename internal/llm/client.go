package llm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/codemode/codemode/internal/config"
)

// Client streams chat completions from a DeepSeek-compatible endpoint.
type realClient struct {
	baseURL   string
	apiKey    string
	model     string
	thinking  bool
	maxTokens int
	http      *http.Client
}

// NewClient builds the real client from configuration.
func NewClient(cfg config.LLMConfig) Client {
	return newRealClient(cfg.BaseURL, cfg.APIKey, cfg.Model, cfg.MaxTokens).withThinking(cfg.Thinking)
}

// newRealClient builds the client from explicit parts (dynamic
// administration path shares one http transport).
func newRealClient(baseURL, apiKey, model string, maxTokens int) *realClient {
	return &realClient{
		baseURL:   strings.TrimRight(baseURL, "/"),
		apiKey:    apiKey,
		model:     model,
		maxTokens: maxTokens,
		http:      sharedHTTP,
	}
}

// withThinking returns a copy of the client with reasoning enabled.
func (c *realClient) withThinking(on bool) *realClient {
	cp := *c
	cp.thinking = on
	return &cp
}

// sharedHTTP backs every real client: no timeout (bounded by the
// request context), shared connection pool.
var sharedHTTP = &http.Client{Timeout: 0}

// wire types for the request body (OpenAI-compatible, DeepSeek extensions).

type wireRequest struct {
	Model         string        `json:"model"`
	Messages      []wireMessage `json:"messages"`
	Tools         []wireTool    `json:"tools,omitempty"`
	ToolChoice    string        `json:"tool_choice,omitempty"`
	Stream        bool          `json:"stream"`
	StreamOptions *wireStream   `json:"stream_options,omitempty"`
	Thinking      *wireThinking `json:"thinking,omitempty"`
	MaxTokens     int           `json:"max_tokens,omitempty"`
}

type wireStream struct {
	IncludeUsage bool `json:"include_usage"`
}

type wireThinking struct {
	Type string `json:"type"` // "enabled" or "disabled"
}

type wireMessage struct {
	Role       string          `json:"role"`
	Content    string          `json:"content"`
	ToolCalls  []wireToolCallE `json:"tool_calls,omitempty"`
	ToolCallID string          `json:"tool_call_id,omitempty"`
}

type wireToolCallE struct {
	ID       string       `json:"id"`
	Type     string       `json:"type"`
	Function wireFunction `json:"function"`
}

type wireFunction struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type wireTool struct {
	Type     string       `json:"type"`
	Function wireToolSpec `json:"function"`
}

type wireToolSpec struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters,omitempty"`
}

// wire types for the streamed response.

type wireChunk struct {
	Choices []wireChoice `json:"choices"`
	Usage   *wireUsage   `json:"usage"`
}

type wireChoice struct {
	Delta        wireDelta `json:"delta"`
	FinishReason string    `json:"finish_reason"`
}

type wireDelta struct {
	Content          string         `json:"content"`
	ReasoningContent string         `json:"reasoning_content"`
	ToolCalls        []wireToolCall `json:"tool_calls"`
}

type wireToolCall struct {
	Index    int          `json:"index"`
	ID       string       `json:"id"`
	Type     string       `json:"type"`
	Function wireFunction `json:"function"`
}

type wireUsage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	PromptCacheHit   int `json:"prompt_cache_hit_tokens"`
	PromptCacheMiss  int `json:"prompt_cache_miss_tokens"`
}

type wireErrorBody struct {
	Error wireErrorDetail `json:"error"`
}

type wireErrorDetail struct {
	Message string `json:"message"`
}

// CreateChatCompletionStream performs a streamed chat completion. Deltas of
// the textual content are forwarded to onToken as they arrive; the returned
// Completion aggregates content, tool calls and usage. Tool call arguments
// are concatenated across chunks, keyed by the delta index.
//
// Transient failures (429, 5xx, transport errors) are retried with backoff
// BEFORE any token is streamed: a retry is only safe while no data has
// been delivered, so failures mid-stream are never retried.
func (c *realClient) CreateChatCompletionStream(ctx context.Context, req ChatRequest, onToken func(delta string)) (*Completion, error) {
	if c.apiKey == "" {
		return nil, fmt.Errorf("llm: API key is not configured (APP_LLM_API_KEY)")
	}

	body, err := json.Marshal(c.buildRequest(req))
	if err != nil {
		return nil, fmt.Errorf("llm: encode request: %w", err)
	}

	var lastErr error
	for attempt := 1; attempt <= llmMaxAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("llm: cancelled: %w", err)
		}
		resp, err := c.post(ctx, body)
		if err == nil {
			return parseStream(ctx, resp.Body, onToken)
		}
		lastErr = err
		if !retryableLLMError(err) || attempt == llmMaxAttempts {
			return nil, err
		}
		wait := llmBackoff[attempt-1]
		if ra, ok := retryAfter(err); ok && ra > 0 {
			wait = min(ra, llmMaxRetryWait)
		}
		if err := sleepCtx(ctx, wait); err != nil {
			return nil, err
		}
	}
	return nil, lastErr
}

// post sends one completion request and returns the open 200 response.
func (c *realClient) post(ctx context.Context, body []byte) (*http.Response, error) {
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("llm: build request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "text/event-stream")
	httpReq.Header.Set("Authorization", "Bearer "+c.apiKey)

	resp, err := c.http.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("llm: call: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		defer func() { _ = resp.Body.Close }()
		apiErr := c.apiError(resp)
		return nil, apiErr
	}
	return resp, nil
}

// Retry policy for transient LLM failures.

const (
	llmMaxAttempts  = 3
	llmMaxRetryWait = 30 * time.Second
)

var llmBackoff = []time.Duration{500 * time.Millisecond, 2 * time.Second}

// retryableLLMError reports whether the failure is worth retrying.
func retryableLLMError(err error) bool {
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		return apiErr.StatusCode == http.StatusTooManyRequests ||
			apiErr.StatusCode >= 500
	}
	// Transport errors (connection reset, timeouts before a response).
	var netErr net.Error
	return errors.As(err, &netErr) || errors.Is(err, io.EOF) || errors.Is(err, syscall.ECONNRESET)
}

// retryAfter extracts a Retry-After hint carried by APIError.
func retryAfter(err error) (time.Duration, bool) {
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.RetryAfter <= 0 {
		return 0, false
	}
	return time.Duration(apiErr.RetryAfter) * time.Second, true
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

func (c *realClient) buildRequest(req ChatRequest) wireRequest {
	out := wireRequest{
		Model:         c.model,
		Stream:        true,
		ToolChoice:    "auto",
		StreamOptions: &wireStream{IncludeUsage: true},
		MaxTokens:     c.maxTokens,
	}
	// DeepSeek: "required" and named tool choices are rejected in thinking
	// mode; "auto" works in both modes. Thinking is off by default for
	// faster agent turns.
	thinkType := "disabled"
	if c.thinking {
		thinkType = "enabled"
	}
	out.Thinking = &wireThinking{Type: thinkType}

	for _, m := range req.Messages {
		wm := wireMessage{Role: string(m.Role), Content: m.Content, ToolCallID: m.ToolCallID}
		for _, tc := range m.ToolCalls {
			wm.ToolCalls = append(wm.ToolCalls, wireToolCallE{
				ID:       tc.ID,
				Type:     "function",
				Function: wireFunction{Name: tc.Name, Arguments: tc.Arguments},
			})
		}
		out.Messages = append(out.Messages, wm)
	}
	for _, t := range req.Tools {
		out.Tools = append(out.Tools, wireTool{
			Type:     "function",
			Function: wireToolSpec{Name: t.Name, Description: t.Description, Parameters: t.Parameters},
		})
	}
	return out
}

func (c *realClient) apiError(resp *http.Response) error {
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
	var eb wireErrorBody
	msg := string(raw)
	if err := json.Unmarshal(raw, &eb); err == nil && eb.Error.Message != "" {
		msg = eb.Error.Message
	}
	retryAfter, _ := strconv.Atoi(resp.Header.Get("Retry-After"))
	return &APIError{StatusCode: resp.StatusCode, Message: msg, Body: string(raw), RetryAfter: retryAfter}
}

// parseStream reads an SSE body, aggregating the completion. Keep-alive
// comment lines (": keep-alive") and the terminating "data: [DONE]" are
// handled per the DeepSeek streaming contract.
func parseStream(ctx context.Context, r io.Reader, onToken func(delta string)) (*Completion, error) {
	completion := &Completion{}
	toolArgs := map[int]*strings.Builder{}
	toolSeen := map[int]*ToolCall{}

	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)

	for scanner.Scan() {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("llm: stream cancelled: %w", err)
		}
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, ":") {
			continue // separator or keep-alive comment
		}
		data, ok := strings.CutPrefix(line, "data:")
		if !ok {
			continue
		}
		data = strings.TrimSpace(data)
		if data == "[DONE]" {
			break
		}

		var chunk wireChunk
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			return nil, fmt.Errorf("llm: decode chunk %q: %w", truncate(data, 120), err)
		}

		if chunk.Usage != nil {
			completion.Usage = Usage{
				PromptTokens:     chunk.Usage.PromptTokens,
				CompletionTokens: chunk.Usage.CompletionTokens,
				CacheHitTokens:   chunk.Usage.PromptCacheHit,
				CacheMissTokens:  chunk.Usage.PromptCacheMiss,
			}
		}

		for _, choice := range chunk.Choices {
			if choice.FinishReason != "" {
				completion.FinishReason = choice.FinishReason
			}
			if choice.Delta.Content != "" && onToken != nil {
				onToken(choice.Delta.Content)
			}
			completion.Content += choice.Delta.Content

			for _, tc := range choice.Delta.ToolCalls {
				if tc.ID != "" {
					seen := &ToolCall{ID: tc.ID, Name: tc.Function.Name}
					toolSeen[tc.Index] = seen
					toolArgs[tc.Index] = &strings.Builder{}
				}
				if seen, ok := toolSeen[tc.Index]; ok && tc.Function.Name != "" && seen.Name == "" {
					seen.Name = tc.Function.Name
				}
				if b, ok := toolArgs[tc.Index]; ok {
					b.WriteString(tc.Function.Arguments)
				}
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("llm: read stream: %w", err)
	}

	// Assemble tool calls ordered by index.
	for i := 0; i < len(toolSeen); i++ {
		tc, ok := toolSeen[i]
		if !ok {
			continue
		}
		args := ""
		if b, ok := toolArgs[i]; ok {
			args = b.String()
		}
		if args == "" {
			args = "{}"
		}
		completion.ToolCalls = append(completion.ToolCalls, ToolCall{
			ID:        tc.ID,
			Name:      tc.Name,
			Arguments: args,
		})
	}
	return completion, nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}
