package sandbox

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestServerClientRoundTrip exercises the whole HTTP path: the api-side
// Client, the sandbox Server with its NDJSON stream, and the
// httpDispatcher calling back into a fake api service.
func TestServerClientRoundTrip(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	apiCalls := 0
	var lastAuth, lastTool, lastExec string

	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/internal/tool-call" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		var body struct {
			ExecutionID string          `json:"execution_id"`
			Seq         int64           `json:"seq"`
			Tool        string          `json:"tool"`
			Arguments   json.RawMessage `json:"arguments"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		mu.Lock()
		apiCalls++
		lastAuth = r.Header.Get("Authorization")
		lastTool, lastExec = body.Tool, body.ExecutionID
		mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		if body.Tool == "crm.echo" {
			var in struct {
				Name string `json:"name"`
			}
			_ = json.Unmarshal(body.Arguments, &in)
			fmt.Fprintf(w, `{"ok":true,"result":{"hello":%s},"bytes":18}`, mustJSON(in.Name))
			return
		}
		fmt.Fprint(w, `{"ok":false,"error":{"kind":"tool-error","message":"unknown tool"}}`)
	}))
	defer api.Close()

	engine := NewLocalEngine()
	srv := httptest.NewServer(NewServer(engine, 2).Handler())
	defer srv.Close()

	if err := NewClient(srv.URL, Limits{}).Ping(context.Background()); err != nil {
		t.Fatalf("ping: %v", err)
	}

	client := NewClient(srv.URL, testLimits())
	req := RunRequest{
		ExecutionID: "exec-42",
		Code: `
var r = await tools.crm.echo({ name: "world" });
console.log("calling back worked");
return r.hello;
`,
		Tools:  []string{"crm.echo"},
		Limits: testLimits(),
		Callback: CallbackConfig{
			URL:   api.URL + "/internal/tool-call",
			Token: "one-shot-token",
		},
	}

	var logs []LogLine
	res, err := client.Run(context.Background(), req, nil, func(l LogLine) {
		logs = append(logs, l)
	})
	if err != nil {
		t.Fatalf("client run: %v", err)
	}
	if !res.OK {
		t.Fatalf("expected success, got %+v", res.Error)
	}
	if string(res.Return) != `"world"` {
		t.Fatalf("return = %s, want \"world\"", string(res.Return))
	}
	if len(logs) != 1 || logs[0].Text != "calling back worked" {
		t.Fatalf("logs = %+v, want one streamed log line", logs)
	}
	if len(res.Logs) != 1 {
		t.Fatalf("result logs = %+v", res.Logs)
	}
	if res.Metrics.ToolCalls != 1 {
		t.Fatalf("metrics tool calls = %d, want 1", res.Metrics.ToolCalls)
	}

	mu.Lock()
	defer mu.Unlock()
	if apiCalls != 1 {
		t.Fatalf("api callback calls = %d, want 1", apiCalls)
	}
	if lastAuth != "Bearer one-shot-token" {
		t.Fatalf("callback authorization = %q", lastAuth)
	}
	if lastTool != "crm.echo" || lastExec != "exec-42" {
		t.Fatalf("callback tool/exec = %q/%q", lastTool, lastExec)
	}
}

func TestServerValidation(t *testing.T) {
	t.Parallel()
	engine := NewLocalEngine()
	srv := NewServer(engine, 4)

	// Oversized code is rejected with 413.
	bigReq := RunRequest{
		ExecutionID: "exec-big",
		Code:        strings.Repeat("x", 1000),
		Tools:       []string{"crm.echo"},
		Limits:      Limits{WallClock: time.Second, Compute: time.Second, MaxToolCalls: 5, MaxCodeBytes: 100, MaxParallelCalls: 2},
		Callback:    CallbackConfig{URL: "http://api:8080/internal/tool-call", Token: "t"},
	}
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/execute", bodyFor(t, bigReq)))
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized code status = %d, want 413", rec.Code)
	}

	// Malformed JSON is rejected with 400.
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/execute", strings.NewReader("{not json")))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("malformed body status = %d, want 400", rec.Code)
	}

	// Missing callback token is rejected with 400.
	noToken := validRequest(t)
	noToken.Callback.Token = ""
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/execute", bodyFor(t, noToken)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("missing token status = %d, want 400", rec.Code)
	}
}

// TestServerConcurrencyLimit: with a single execution slot, a second
// concurrent run is rejected with 429 while the first one is still
// waiting on its tool callback.
func TestServerConcurrencyLimit(t *testing.T) {
	t.Parallel()

	release := make(chan struct{})
	var called sync.Once
	apiCalled := make(chan struct{})

	blockedAPI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		called.Do(func() { close(apiCalled) })
		<-release
		fmt.Fprint(w, `{"ok":true,"result":{},"bytes":2}`)
	}))
	defer blockedAPI.Close()

	engine := NewLocalEngine()
	limitedHandler := NewServer(engine, 1).Handler()
	limited := httptest.NewServer(limitedHandler)
	defer limited.Close()

	done := make(chan struct{})
	go func() {
		defer close(done)
		client := NewClient(limited.URL, testLimits())
		if _, err := client.Run(context.Background(), RunRequest{
			ExecutionID: "exec-block",
			Code:        "return await tools.crm.wait({});",
			Tools:       []string{"crm.wait"},
			Limits:      testLimits(),
			Callback:    CallbackConfig{URL: blockedAPI.URL + "/internal/tool-call", Token: "t"},
		}, nil, nil); err != nil {
			t.Errorf("blocked run failed: %v", err)
		}
	}()

	// The first run occupies the slot and blocks inside its tool call.
	select {
	case <-apiCalled:
	case <-time.After(3 * time.Second):
		t.Fatal("the first run never reached its tool callback")
	}

	req := validRequest(t)
	req.Callback.URL = blockedAPI.URL + "/internal/tool-call"
	rec := httptest.NewRecorder()
	limitedHandler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/execute", bodyFor(t, req)))
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("concurrent limit status = %d, want 429", rec.Code)
	}

	close(release)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the first run did not finish after release")
	}
}

func validRequest(t *testing.T) RunRequest {
	t.Helper()
	return RunRequest{
		ExecutionID: "exec-ok",
		Code:        "return 1;",
		Tools:       []string{"crm.echo"},
		Limits:      testLimits(),
		Callback:    CallbackConfig{URL: "http://api:8080/internal/tool-call", Token: "t"},
	}
}

func bodyFor(t *testing.T, req RunRequest) io.Reader {
	t.Helper()
	data, err := json.Marshal(req)
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}
	return strings.NewReader(string(data))
}
