package sandbox

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// TestClientRetryOn429: the sandbox service rejects the first execute
// request with 429 (concurrency cap); the client must retry and succeed.
// The 429 arrives before anything executed, so the retry is safe.
func TestClientRetryOn429(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		if calls == 1 {
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = fmt.Fprint(w, "too many concurrent executions")
			return
		}
		w.Header().Set("Content-Type", "application/x-ndjson")
		_, _ = fmt.Fprint(w, `{"type":"done","ok":true,"return":{"n":1},"logs":[],"metrics":{"duration_ms":5,"compute_ms":5,"tool_calls":0,"data_in_bytes":0,"data_out_bytes":9,"logs_bytes":0}}`+"\n")
	}))
	defer srv.Close()

	// Backoff raccourci pour le test.
	origBackoff := clientBackoff
	clientBackoff = []time.Duration{5 * time.Millisecond, 5 * time.Millisecond}
	defer func() { clientBackoff = origBackoff }()

	c := NewClient(srv.URL, Limits{WallClock: 5 * time.Second, Compute: time.Second, MaxToolCalls: 5, MaxCodeBytes: 1024, MaxDataBytes: 1 << 20, MaxParallelCalls: 2})
	res, err := c.Run(context.Background(), RunRequest{
		ExecutionID: "retry-429",
		Code:        "return 1;",
		Tools:       []string{},
		Limits:      Limits{WallClock: 5 * time.Second, Compute: time.Second, MaxToolCalls: 5, MaxCodeBytes: 1024, MaxDataBytes: 1 << 20, MaxParallelCalls: 2},
		Callback:    CallbackConfig{URL: "http://unused", Token: "t"},
	}, nil, nil)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if calls != 2 {
		t.Errorf("attempts = %d, want 2", calls)
	}
	if !res.OK || string(res.Return) != `{"n":1}` {
		t.Errorf("result = %+v", res)
	}
}

// TestClient429Exhausted: three 429 in a row surface the error.
func TestClient429Exhausted(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = fmt.Fprint(w, "too many concurrent executions")
	}))
	defer srv.Close()

	origBackoff := clientBackoff
	clientBackoff = []time.Duration{5 * time.Millisecond, 5 * time.Millisecond}
	defer func() { clientBackoff = origBackoff }()

	c := NewClient(srv.URL, Limits{})
	_, err := c.Run(context.Background(), RunRequest{
		ExecutionID: "retry-429-ko",
		Code:        "return 1;",
		Limits:      Limits{WallClock: 5 * time.Second, Compute: time.Second, MaxToolCalls: 5, MaxCodeBytes: 1024, MaxDataBytes: 1 << 20, MaxParallelCalls: 2},
		Callback:    CallbackConfig{URL: "http://unused", Token: "t"},
	}, nil, nil)
	if err == nil {
		t.Fatal("expected error")
	}
	if calls != 3 {
		t.Errorf("attempts = %d, want 3", calls)
	}
}
