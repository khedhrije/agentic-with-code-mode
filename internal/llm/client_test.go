package llm

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestParseStreamAggregates(t *testing.T) {
	sse := strings.Join([]string{
		`: keep-alive`,
		``,
		`data: {"choices":[{"index":0,"delta":{"role":"assistant","content":"Hello"},"finish_reason":null}]}`,
		`data: {"choices":[{"index":0,"delta":{"content":" world"},"finish_reason":null}]}`,
		`data: {"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"search_tools","arguments":"{\"que"}}]},"finish_reason":null}]}`,
		`data: {"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"ry\":\"x\"}"}}]},"finish_reason":null}]}`,
		`data: {"choices":[{"index":0,"delta":{"tool_calls":[{"index":1,"id":"call_2","type":"function","function":{"name":"describe_tools","arguments":"{}"}}]},"finish_reason":null}]}`,
		`data: {"choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`,
		`data: {"choices":[{"index":0,"delta":{},"finish_reason":null}],"usage":{"prompt_tokens":100,"completion_tokens":12,"prompt_cache_hit_tokens":40,"prompt_cache_miss_tokens":60}}`,
		`data: [DONE]`,
	}, "\n") + "\n"

	var tokens []string
	completion, err := parseStream(context.Background(), strings.NewReader(sse), func(d string) { tokens = append(tokens, d) })
	if err != nil {
		t.Fatalf("parseStream: %v", err)
	}
	if completion.Content != "Hello world" {
		t.Errorf("content = %q", completion.Content)
	}
	if strings.Join(tokens, "") != "Hello world" {
		t.Errorf("tokens = %q", tokens)
	}
	if completion.FinishReason != "tool_calls" {
		t.Errorf("finish_reason = %q", completion.FinishReason)
	}
	if len(completion.ToolCalls) != 2 {
		t.Fatalf("tool calls = %d, want 2", len(completion.ToolCalls))
	}
	if completion.ToolCalls[0].ID != "call_1" || completion.ToolCalls[0].Name != "search_tools" {
		t.Errorf("tool call 0 = %+v", completion.ToolCalls[0])
	}
	if completion.ToolCalls[0].Arguments != `{"query":"x"}` {
		t.Errorf("tool call 0 args = %q", completion.ToolCalls[0].Arguments)
	}
	if completion.ToolCalls[1].Name != "describe_tools" || completion.ToolCalls[1].Arguments != "{}" {
		t.Errorf("tool call 1 = %+v", completion.ToolCalls[1])
	}
	if completion.Usage.PromptTokens != 100 || completion.Usage.CacheHitTokens != 40 || completion.Usage.CacheMissTokens != 60 || completion.Usage.CompletionTokens != 12 {
		t.Errorf("usage = %+v", completion.Usage)
	}
}

func TestRealClientAPIError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"message":"Authentication Fails"}}`))
	}))
	defer srv.Close()

	c := &realClient{baseURL: srv.URL, apiKey: "bad", model: "deepseek-flash", http: srv.Client()}
	_, err := c.CreateChatCompletionStream(context.Background(), ChatRequest{Messages: []Message{{Role: RoleUser, Content: "hi"}}}, nil)
	var apiErr *APIError
	if err == nil {
		t.Fatal("expected error")
	}
	if !asAPIError(err, &apiErr) || apiErr.StatusCode != 401 || apiErr.Message != "Authentication Fails" {
		t.Errorf("err = %v (%T)", err, err)
	}
}

func asAPIError(err error, target **APIError) bool {
	apiErr, ok := err.(*APIError)
	if ok {
		*target = apiErr
	}
	return ok
}

func TestRealClientMissingKey(t *testing.T) {
	c := &realClient{baseURL: "http://127.0.0.1:1", apiKey: "", model: "deepseek-flash", http: http.DefaultClient}
	_, err := c.CreateChatCompletionStream(context.Background(), ChatRequest{}, nil)
	if err == nil || !strings.Contains(err.Error(), "API key") {
		t.Errorf("err = %v, want missing key error", err)
	}
}

func TestRealClientStreamEndToEnd(t *testing.T) {
	var gotBody string
	var gotAuth, gotAccept string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		buf := make([]byte, 4096)
		n, _ := r.Body.Read(buf)
		gotBody = string(buf[:n])
		gotAuth = r.Header.Get("Authorization")
		gotAccept = r.Header.Get("Accept")
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"ok\"},\"finish_reason\":null}]}\n\n")
		_, _ = fmt.Fprint(w, "data: {\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":5,\"completion_tokens\":1,\"prompt_cache_hit_tokens\":2,\"prompt_cache_miss_tokens\":3}}\n\n")
		_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	c := &realClient{baseURL: srv.URL, apiKey: "k", model: "deepseek-flash", thinking: true, maxTokens: 512, http: srv.Client()}
	var tokens []string
	completion, err := c.CreateChatCompletionStream(context.Background(), ChatRequest{
		Messages: []Message{{Role: RoleUser, Content: "hi"}},
		Tools:    []ToolDef{{Name: "search_tools", Description: "d", Parameters: map[string]any{"type": "object"}}},
	}, func(d string) { tokens = append(tokens, d) })
	if err != nil {
		t.Fatalf("stream: %v", err)
	}
	if completion.Content != "ok" || completion.FinishReason != "stop" {
		t.Errorf("completion = %+v", completion)
	}
	if strings.Join(tokens, "") != "ok" {
		t.Errorf("tokens = %v", tokens)
	}
	if gotAuth != "Bearer k" || gotAccept != "text/event-stream" {
		t.Errorf("headers auth=%q accept=%q", gotAuth, gotAccept)
	}
	if !strings.Contains(gotBody, `"model":"deepseek-flash"`) ||
		!strings.Contains(gotBody, `"thinking":{"type":"enabled"}`) ||
		!strings.Contains(gotBody, `"include_usage":true`) ||
		!strings.Contains(gotBody, `"name":"search_tools"`) {
		t.Errorf("request body = %s", gotBody)
	}
}

func TestFakeStreaming(t *testing.T) {
	fake := NewFake(Completion{Content: "a b c", FinishReason: "stop"})
	var tokens []string
	completion, err := fake.CreateChatCompletionStream(context.Background(), ChatRequest{Messages: []Message{{Role: RoleUser, Content: "q"}}}, func(d string) { tokens = append(tokens, d) })
	if err != nil {
		t.Fatalf("fake: %v", err)
	}
	if completion.Content != "a b c" {
		t.Errorf("content = %q", completion.Content)
	}
	if strings.Join(tokens, "") != "a b c" {
		t.Errorf("tokens = %v", tokens)
	}
	if fake.RemainingSteps() != 0 {
		t.Errorf("steps left = %d", fake.RemainingSteps())
	}
	if _, err := fake.CreateChatCompletionStream(context.Background(), ChatRequest{}, nil); err == nil {
		t.Errorf("expected error when no steps left")
	}
}
