package sandbox

import (
	"context"
	"encoding/json"
	"runtime/pprof"
	"strings"
	"sync"
	"testing"
	"time"
)

// slowDispatcher blocks each call for the given duration.
type slowDispatcher struct {
	mu       sync.Mutex
	delay    time.Duration
	inFlight int
}

func (d *slowDispatcher) CallTool(ctx context.Context, jsName string, _ json.RawMessage) (json.RawMessage, *ToolError) {
	d.mu.Lock()
	d.inFlight++
	d.mu.Unlock()
	defer func() {
		d.mu.Lock()
		d.inFlight--
		d.mu.Unlock()
	}()
	select {
	case <-time.After(d.delay):
		return json.RawMessage(`{"ok":true}`), nil
	case <-ctx.Done():
		return nil, &ToolError{Tool: jsName, Kind: "rpc", Message: ctx.Err().Error()}
	}
}

// TestRunCancelDuringInFlightCalls reproduces the production hang: the Run
// context is canceled while several tool calls are awaiting. Run must
// return an "aborted" result promptly, not hang for minutes.
func TestRunCancelDuringInFlightCalls(t *testing.T) {
	d := &slowDispatcher{delay: 10 * time.Second}
	ctx, cancel := context.WithCancel(context.Background())
	engine := NewLocalEngine()
	req := RunRequest{
		ExecutionID: "test-exec-cancel",
		Code: `
			const ids = [1,2,3,4,5,6,7,8];
			const results = await Promise.all(ids.map(i => tools.crm.slow({id: i})));
			return {n: results.length};
		`,
		Tools: []string{"crm.slow"},
		Limits: Limits{
			WallClock:        60 * time.Second,
			Compute:          60 * time.Second, // budgets off: only the cancel matters
			MaxToolCalls:     200,
			MaxCodeBytes:     65536,
			MaxDataBytes:     1 << 20,
			MaxParallelCalls: 8,
		},
		Callback: CallbackConfig{URL: "unused", Token: "unused"},
	}

	done := make(chan *RunResult, 1)
	errCh := make(chan error, 1)
	go func() {
		res, err := engine.Run(ctx, req, d, func(LogLine) {})
		if err != nil {
			errCh <- err
			return
		}
		done <- res
	}()

	time.Sleep(500 * time.Millisecond) // les 8 appels sont en vol
	cancel()

	select {
	case res := <-done:
		if res.OK {
			t.Fatalf("expected an aborted failure, got OK")
		}
		t.Logf("returned, kind=%q msg=%q", res.Error.Kind, res.Error.Message)
		if res.Error.Kind != ErrAborted {
			t.Errorf("kind = %q, want %q", res.Error.Kind, ErrAborted)
		}
	case err := <-errCh:
		t.Fatalf("Run error: %v", err)
	case <-time.After(5 * time.Second):
		buf := &strings.Builder{}
		_ = pprof.Lookup("goroutine").WriteTo(buf, 1)
		for _, block := range strings.Split(buf.String(), "\n\n") {
			if strings.Contains(block, "local.go") || strings.Contains(block, "eventloop") {
				t.Logf("BLOCKED:\n%s", block)
			}
		}
		t.Fatalf("Run did not return within 5s after cancel — engine hang reproduced")
	}
}
