// Package llm is a thin DeepSeek client (OpenAI-compatible chat completions)
// with streaming and function calling. The wire format follows the current
// DeepSeek API: https://api-docs.deepseek.com/api/create-chat-completion
package llm

import (
	"context"
	"encoding/json"
	"strconv"
)

// Role is a chat message role.
type Role string

const (
	RoleSystem    Role = "system"
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
	RoleTool      Role = "tool"
)

// ToolCall is a function call emitted by the model.
type ToolCall struct {
	ID        string
	Name      string
	Arguments string // raw JSON object string
}

// Message is one entry of the conversation sent to the model.
type Message struct {
	Role       Role
	Content    string
	ToolCalls  []ToolCall // assistant messages only
	ToolCallID string     // tool messages only
}

// ToolDef declares one callable function to the model.
type ToolDef struct {
	Name        string
	Description string
	Parameters  map[string]any // JSON schema; nil means no parameters
}

// Usage carries the token accounting returned by the API.
type Usage struct {
	PromptTokens     int
	CompletionTokens int
	CacheHitTokens   int
	CacheMissTokens  int
}

// ChatRequest is a completion request.
type ChatRequest struct {
	Messages []Message
	Tools    []ToolDef
}

// Completion is the aggregated result of one streamed completion.
type Completion struct {
	Content      string
	ToolCalls    []ToolCall
	FinishReason string
	Usage        Usage
	// Model is the resolved model id (dynamic administration path).
	Model string
	// CostUSD is the computed cost of this completion, from the
	// model's prices and the peak/off-peak window. 0 when unknown.
	CostUSD float64
}

// Client streams chat completions from a DeepSeek-compatible endpoint.
type Client interface {
	CreateChatCompletionStream(ctx context.Context, req ChatRequest, onToken func(delta string)) (*Completion, error)
}

// APIError is a non-2xx response from the LLM endpoint. RetryAfter is the
// server's Retry-After hint in seconds, 0 when absent.
type APIError struct {
	StatusCode int
	Message    string
	Body       string
	RetryAfter int
}

func (e *APIError) Error() string {
	return "llm api status " + strconv.Itoa(e.StatusCode) + ": " + e.Message
}

// marshalArgs is a helper for tests and the fake client.
func marshalArgs(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "{}"
	}
	return string(b)
}
