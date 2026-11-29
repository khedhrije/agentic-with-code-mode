// Package sandbox executes model-generated JavaScript inside an isolated
// engine with hard limits (time, compute, memory, data, tool calls) and
// streams logs and results back to the caller.
//
// Two Engine implementations exist:
//
//   - NewLocalEngine: goja + an event loop, used by the sandbox service.
//   - NewClient: an HTTP client for the api service, delegating execution
//     to the remote sandbox service.
//
// The Engine contract is identical on both sides so callers can switch
// between in-process execution (tests, development) and the sandboxed
// service (production) without changing their code.
package sandbox

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
)

// RunError kinds reported in RunResult.Error.Kind. Program failures are
// always part of RunResult (Run only returns a Go error for infrastructure
// problems).
const (
	// ErrSyntax is a parse failure of the submitted code.
	ErrSyntax = "syntax"
	// ErrException is a runtime JavaScript exception, including uncaught
	// rejections from tool calls.
	ErrException = "exception"
	// ErrTimeout means the wall clock limit was exceeded.
	ErrTimeout = "timeout"
	// ErrComputeLimit means the compute budget (wall clock minus time spent
	// waiting on tools and sleeps) was exceeded.
	ErrComputeLimit = "compute-limit"
	// ErrMemoryLimit is a best-effort process allocation trip line; the
	// container memory limit remains the real boundary.
	ErrMemoryLimit = "memory-limit"
	// ErrDataLimit means the cumulative size of tool results exceeded the
	// data budget.
	ErrDataLimit = "data-limit"
	// ErrOutputLimit means the program logged more than 2000 lines or
	// 200 KiB of text.
	ErrOutputLimit = "output-limit"
	// ErrTooManyCalls means the tool call budget was exceeded. It is
	// normally delivered as a catchable ToolCallError rejection, not a
	// run error.
	ErrTooManyCalls = "too-many-calls"
	// ErrInvalidReturn means the return value could not be serialized to
	// JSON (function, cycle, ...).
	ErrInvalidReturn = "invalid-return"
	// ErrAborted means the caller cancelled the context.
	ErrAborted = "aborted"
)

// ToolError kinds produced by dispatchers (the api side maps MCP and
// approval failures onto these).
const (
	// ToolErrKindTool is a tool-level failure (the tool ran and failed, or
	// the arguments were rejected).
	ToolErrKindTool = "tool-error"
	// ToolErrKindApprovalDenied means a required approval was denied or
	// expired.
	ToolErrKindApprovalDenied = "ApprovalDenied"
	// ToolErrKindRPC means the callback transport to the api failed.
	ToolErrKindRPC = "rpc"
)

// Limits are the execution limits enforced by the engine. Zero values mean
// "no limit of this kind" only for MaxDataBytes (0 disables the data
// trip line); every other field must be positive, which the HTTP server
// validates before starting a run.
type Limits struct {
	WallClock        time.Duration
	Compute          time.Duration
	MaxToolCalls     int
	MaxCodeBytes     int
	MaxParallelCalls int
	MaxDataBytes     int64
	// ToolCallTimeout bounds ONE tool call round trip. It must cover
	// the human approval wait (the callback blocks until decided), so
	// the api sizes it from the approval TTL. Zero falls back to 60s.
	ToolCallTimeout time.Duration
}

// wireLimits is the JSON form: durations travel as milliseconds.
type wireLimits struct {
	WallClockMS       int64 `json:"wall_clock_ms"`
	ComputeMS         int64 `json:"compute_ms"`
	MaxToolCalls      int   `json:"max_tool_calls"`
	MaxCodeBytes      int   `json:"max_code_bytes"`
	MaxParallelCalls  int   `json:"max_parallel_calls"`
	MaxDataBytes      int64 `json:"max_data_bytes"`
	ToolCallTimeoutMS int64 `json:"tool_call_timeout_ms"`
}

// MarshalJSON encodes durations as milliseconds.
func (l Limits) MarshalJSON() ([]byte, error) {
	return json.Marshal(wireLimits{
		WallClockMS:      l.WallClock.Milliseconds(),
		ComputeMS:        l.Compute.Milliseconds(),
		MaxToolCalls:     l.MaxToolCalls,
		MaxCodeBytes:     l.MaxCodeBytes,
		MaxParallelCalls: l.MaxParallelCalls,
		MaxDataBytes:     l.MaxDataBytes,
	})
}

// UnmarshalJSON decodes millisecond durations.
func (l *Limits) UnmarshalJSON(data []byte) error {
	var w wireLimits
	if err := json.Unmarshal(data, &w); err != nil {
		return fmt.Errorf("limits: %w", err)
	}
	*l = Limits{
		WallClock:        time.Duration(w.WallClockMS) * time.Millisecond,
		Compute:          time.Duration(w.ComputeMS) * time.Millisecond,
		MaxToolCalls:     w.MaxToolCalls,
		MaxCodeBytes:     w.MaxCodeBytes,
		MaxParallelCalls: w.MaxParallelCalls,
		MaxDataBytes:     w.MaxDataBytes,
		ToolCallTimeout:  time.Duration(w.ToolCallTimeoutMS) * time.Millisecond,
	}
	return nil
}

// CallbackConfig describes the RPC endpoint the sandbox service calls back
// on the api service to execute a tool. The token is single use and scoped
// to one execution.
type CallbackConfig struct {
	URL   string `json:"url"`
	Token string `json:"token"`
}

// RunRequest is one program execution.
type RunRequest struct {
	ExecutionID string         `json:"execution_id"`
	Code        string         `json:"code"`
	Tools       []string       `json:"tools"`
	Limits      Limits         `json:"limits"`
	Callback    CallbackConfig `json:"callback"`
}

// LogLine is one console output line, streamed while the program runs.
type LogLine struct {
	Level string `json:"level"`
	Text  string `json:"text"`
}

// RunError describes a program failure. Line is the 1-based line in the
// model's code (the wrapper offset is already corrected), 0 when unknown.
type RunError struct {
	Kind    string `json:"kind"`
	Message string `json:"message"`
	Line    int    `json:"line"`
}

// Metrics reports how much of every budget the run consumed.
type Metrics struct {
	DurationMS   int64 `json:"duration_ms"`
	ComputeMS    int64 `json:"compute_ms"`
	ToolCalls    int64 `json:"tool_calls"`
	DataInBytes  int64 `json:"data_in_bytes"`
	DataOutBytes int64 `json:"data_out_bytes"`
	LogsBytes    int64 `json:"logs_bytes"`
}

// RunResult is the outcome of one execution. OK is true only when the
// program returned a JSON-serializable value; every program failure is
// reported through Error, never through Run's Go error.
type RunResult struct {
	OK      bool            `json:"ok"`
	Return  json.RawMessage `json:"return,omitempty"`
	Error   *RunError       `json:"error,omitempty"`
	Logs    []LogLine       `json:"logs"`
	Metrics Metrics         `json:"metrics"`
}

// ToolError is a tool call failure as seen by the engine. Kind is one of
// the ToolErrKind* constants (or "too-many-calls").
type ToolError struct {
	Tool    string
	Kind    string
	Message string
}

// Error implements error so ToolError can travel through error chains.
func (e *ToolError) Error() string {
	return fmt.Sprintf("tool %s: %s: %s", e.Tool, e.Kind, e.Message)
}

// Dispatcher executes one tool call. The api implementation performs the
// MCP round trip and approval checks; the sandbox service implementation
// forwards the call over HTTP to the api callback endpoint.
type Dispatcher interface {
	CallTool(ctx context.Context, jsName string, args json.RawMessage) (json.RawMessage, *ToolError)
}

// Engine runs one program under the requested limits. onLog is called
// synchronously (from the engine's event loop goroutine) for every
// console output line; it must return quickly.
//
// Run never returns a Go error for a program failure: those are part of
// the returned RunResult. A non-nil error means the engine itself could
// not run the program (broken dispatcher wiring, terminated event loop).
//
// Note for the HTTP client implementation: the dispatch argument is only
// used by the local engine. When the engine is remote, the sandbox
// service calls the api back over HTTP, so the caller-side dispatcher is
// ignored.
type Engine interface {
	Run(ctx context.Context, req RunRequest, dispatch Dispatcher, onLog func(LogLine)) (*RunResult, error)
}
