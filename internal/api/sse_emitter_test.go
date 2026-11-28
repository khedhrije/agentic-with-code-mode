package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"
)

// TestSseEmitterConcurrentEmit guards the write serialization: sandbox
// callbacks emit tool_call events from parallel goroutines. Run with
// -race: without the mutex the recorder (and any real ResponseWriter)
// would be corrupted by interleaved writes.
func TestSseEmitterConcurrentEmit(t *testing.T) {
	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/stream", nil)

	e := &sseEmitter{c: c}
	const goroutines = 16
	const perGoroutine = 20

	var wg sync.WaitGroup
	for g := 0; g < goroutines; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < perGoroutine; i++ {
				if err := e.Emit(context.Background(), "tool_call",
					map[string]any{"seq": g, "i": i}); err != nil {
					t.Errorf("Emit: %v", err)
					return
				}
			}
		}(g)
	}
	wg.Wait()

	body := rec.Body.String()
	frames := strings.Count(body, "event: tool_call\n")
	if frames != goroutines*perGoroutine {
		t.Errorf("frames = %d, want %d (stream corrupted)", frames, goroutines*perGoroutine)
	}
	// Every frame must be well formed: a data line with a closing brace.
	lines := 0
	for _, line := range strings.Split(body, "\n") {
		if strings.HasPrefix(line, "data: {") && strings.HasSuffix(line, "}") {
			lines++
		}
	}
	if lines != goroutines*perGoroutine {
		t.Errorf("well-formed data lines = %d, want %d", lines, goroutines*perGoroutine)
	}
}
