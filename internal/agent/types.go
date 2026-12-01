// Package agent implements the Code Mode loop: the model sees exactly three
// tools (search_tools, describe_tools, execute_code). Code runs in the
// sandbox service; each tools.* call inside the program calls back into
// this package through the /internal/tool-call RPC.
package agent

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"

	"github.com/codemode/codemode/internal/catalog"
	"github.com/codemode/codemode/internal/guard"
	"github.com/codemode/codemode/internal/mcpclient"
	"github.com/codemode/codemode/internal/store"
)

// Emitter streams turn events to the client (SSE on the api side).
type Emitter interface {
	Emit(ctx context.Context, event string, payload any) error
}

// CodeRunner executes one program in the sandbox service.
type CodeRunner interface {
	Run(ctx context.Context, req CodeRun, onLog func(LogLine)) (*CodeResult, error)
}

// CodeRun mirrors the sandbox execute contract. Token is the one-shot
// callback credential; the sandbox presents it on every /internal/tool-call.
type CodeRun struct {
	ExecutionID string
	Token       string
	Code        string
	Tools       []string
	CallbackURL string
	Limits      CodeLimits
}

// CodeLimits are enforced inside the sandbox service.
type CodeLimits struct {
	WallClock, Compute time.Duration
	MaxToolCalls       int
	MaxCodeBytes       int
	MaxDataBytes       int64
	MaxParallelCalls   int
}

// LogLine is one console output line from the sandbox.
type LogLine struct {
	Level string `json:"level"`
	Text  string `json:"text"`
}

// CodeError describes a failed program (kind, message, offending line).
type CodeError struct {
	Kind    string `json:"kind"`
	Message string `json:"message"`
	Line    int    `json:"line,omitempty"`
}

// CodeMetrics measure what happened inside the sandbox.
type CodeMetrics struct {
	DurationMS, ComputeMS int64
	ToolCalls             int
	DataInBytes           int64
	DataOutBytes          int64
	LogsBytes             int64
}

// CodeResult is the outcome of one sandbox execution.
type CodeResult struct {
	OK      bool
	Returns json.RawMessage
	Error   *CodeError
	Logs    []LogLine
	Metrics CodeMetrics
}

// Store is the persistence surface the agent needs (implemented by
// *store.Store, faked in tests).
type Store interface {
	GetConversation(ctx context.Context, id uuid.UUID) (*store.Conversation, error)
	CreateMessage(ctx context.Context, m *store.Message) error
	// Egress domain policy for the http.request virtual tool.
	EgressDomainAllowed(ctx context.Context, domain string) (bool, error)
	TrustEgressDomain(ctx context.Context, domain string) error
	// Consumption registry: every metered service records here.
	RecordUsage(ctx context.Context, e *store.UsageEvent) error
	ListMessages(ctx context.Context, conversationID uuid.UUID, limit, offset int) ([]store.Message, int, error)
	CreateExecution(ctx context.Context, e *store.Execution) error
	FinishExecution(ctx context.Context, o *store.ExecutionOutcome) error
	CreateToolCall(ctx context.Context, tc *store.ToolCallAudit) error
}

// ToolSearcher is the catalog surface the agent needs.
type ToolSearcher interface {
	Search(ctx context.Context, query string, limit int) ([]catalog.Hit, error)
	Describe(names []string) (string, error)
	Lookup(jsName string) (catalog.Entry, bool)
	Entries() []catalog.Entry
}

// MCPCaller dispatches one MCP tool call.
type MCPCaller interface {
	CallTool(ctx context.Context, server, tool string, args json.RawMessage) (*mcpclient.ToolResult, error)
}

// EgressResponse is the guarded HTTP result handed to the sandbox.
type EgressResponse struct {
	Status     int               `json:"status"`
	StatusText string            `json:"status_text"`
	Headers    map[string]string `json:"headers"`
	Body       string            `json:"body"`
}

// EgressCaller performs one guarded outbound HTTP request. The
// implementation enforces SSRF protection and size limits; the domain
// policy and approvals are decided by the dispatcher.
type EgressCaller interface {
	Do(ctx context.Context, method, url string, headers map[string]string, body []byte) (*EgressResponse, error)
}

// WebSearcher is the server-side web capability: search queries and
// page fetches, returned as raw JSON.
type WebSearcher interface {
	Search(ctx context.Context, query string, count int) (json.RawMessage, error)
	Fetch(ctx context.Context, url string) (json.RawMessage, error)
}

// ApprovalGate is the human-validation surface.
type ApprovalGate interface {
	Create(ctx context.Context, conversationID, executionID uuid.UUID, tool string, args []byte) (*store.Approval, error)
	Wait(ctx context.Context, id uuid.UUID) (string, error)
}

// GuardGate is the full arbitration surface (all 5 gates).
// Porte 1 (demande) and porte 2b (code JEV) are called by the agent loop.
// Porte 2a (statique) and porte 3 (résultat) are called by handleExecute.
// Porte 4 (appel d'outil) is called by DispatchCallback.
type GuardGate interface {
	CheckRequest(ctx context.Context, userMessage string) guard.Verdict
	CheckCode(ctx context.Context, userMessage, code string, tools []guard.ToolInfo, turn *guard.TurnState) guard.Verdict
	CheckCodeWithContext(ctx context.Context, userMessage, code string, tools []guard.ToolInfo, turn *guard.TurnState, discoveryContext string) guard.Verdict
	CheckCodeFull(ctx context.Context, userMessage, code string, tools []guard.ToolInfo, turn *guard.TurnState, discoveryContext, assistantContext string) guard.Verdict
	CheckStatic(code string, tools map[string]guard.ToolInfo, turn *guard.TurnState) guard.Verdict
	CheckResult(ctx context.Context, userMessage string, result json.RawMessage, turn *guard.TurnState) guard.Verdict
	CheckToolCall(check *guard.ToolCallCheck, toolName string, isWrite bool, argsValid bool) guard.ToolCallResult
	Redact(data []byte) guard.RedactionResult
	BuildBilan(calls []guard.CallRecord, aborted bool) *guard.Bilan
	InjectBilan(payload json.RawMessage, bilan *guard.Bilan) json.RawMessage
}

// GuardConfig holds the guard's tuning.
type GuardConfig = guard.Config

// SSE event payloads -------------------------------------------------------

// SearchHitEvent is one entry of the tool_search event.
type SearchHitEvent struct {
	Name    string `json:"name"`
	Summary string `json:"summary"`
}

// ToolSearchEvent reports a catalog search performed by the model.
type ToolSearchEvent struct {
	Query      string           `json:"query"`
	Results    []SearchHitEvent `json:"results"`
	DurationMS int64            `json:"duration_ms"`
}

// ToolDescribeEvent reports TypeScript declarations delivered to the model.
type ToolDescribeEvent struct {
	Names []string `json:"names"`
	Bytes int      `json:"bytes"`
}

// CodeEvent reports a program submitted to the sandbox.
type CodeEvent struct {
	Code    string `json:"code"`
	Attempt int    `json:"attempt"`
}

// ToolCallEvent reports one tools.* call made inside the sandbox.
type ToolCallEvent struct {
	Seq        int             `json:"seq"`
	Tool       string          `json:"tool"`
	Phase      string          `json:"phase"`
	Args       json.RawMessage `json:"args,omitempty"`
	DurationMS int64           `json:"duration_ms,omitempty"`
	Bytes      int64           `json:"bytes,omitempty"`
	Error      string          `json:"error,omitempty"`
}

// MetricsEvent compares sandbox volume to model volume.
type MetricsEvent struct {
	SandboxInBytes int64 `json:"sandbox_in_bytes"`
	LLMOutBytes    int64 `json:"llm_out_bytes"`
	ToolCalls      int   `json:"tool_calls"`
	DurationMS     int64 `json:"duration_ms"`
}

// ExecutionResultEvent reports the outcome of one program execution.
type ExecutionResultEvent struct {
	OK      bool            `json:"ok"`
	Attempt int             `json:"attempt"`
	Return  json.RawMessage `json:"return,omitempty"`
	Error   *CodeError      `json:"error,omitempty"`
	Logs    []string        `json:"logs"`
	Metrics MetricsEvent    `json:"metrics"`
}

// ApprovalRequiredEvent asks the user to validate a write tool call.
type ApprovalRequiredEvent struct {
	ApprovalID string          `json:"approval_id"`
	Tool       string          `json:"tool"`
	Args       json.RawMessage `json:"args"`
	ExpiresAt  string          `json:"expires_at"`
}

// GuardEvent reports one arbitration gate verdict.
type GuardEvent struct {
	Gate          string             `json:"gate"`
	Decision      string             `json:"decision"`
	Reasons       []string           `json:"reasons,omitempty"`
	Probabilities map[string]float64 `json:"probabilities,omitempty"`
	Degraded      bool               `json:"degraded"`
	Vigilance     bool               `json:"vigilance,omitempty"`
	Notices       []guard.Notice     `json:"notices,omitempty"`
	LatencyMS     int64              `json:"latency_ms,omitempty"`
}

// ErrorEvent reports a turn-level failure.
type ErrorEvent struct {
	Message string `json:"message"`
}

// UsageTotal aggregates token usage over one turn.
type UsageTotal struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	CacheHitTokens   int `json:"cache_hit_tokens"`
	CacheMissTokens  int `json:"cache_miss_tokens"`
}

// DoneEvent closes a turn.
type DoneEvent struct {
	MessageID string     `json:"message_id,omitempty"`
	Usage     UsageTotal `json:"usage"`
	TurnMS    int64      `json:"turn_ms"`
	// Model is the resolved model id of the last completion, and
	// CostUSD the accumulated cost of the turn.
	Model   string  `json:"model,omitempty"`
	CostUSD float64 `json:"cost_usd,omitempty"`
}

// SSE event names.
const (
	EventToken            = "token"
	EventToolSearch       = "tool_search"
	EventToolDescribe     = "tool_describe"
	EventCode             = "code"
	EventToolCall         = "tool_call"
	EventExecutionResult  = "execution_result"
	EventApprovalRequired = "approval_required"
	EventGuard            = "guard"
	EventError            = "error"
	EventDone             = "done"
)

// Tool call kinds for CallbackError.
const (
	ErrKindUnknownTool    = "unknown-tool"
	ErrKindInvalidArgs    = "invalid-args"
	ErrKindNotAllowed     = "not-allowed"
	ErrKindToolError      = "tool-error"
	ErrKindApprovalDenied = "ApprovalDenied"
	ErrKindRPC            = "rpc"
	ErrKindInternal       = "internal"
)

// CallbackError is returned to the sandbox callback RPC. The wire form is
// {"error":{"kind","message"}} and rejects the tools.* promise in the VM
// with a ToolCallError carrying the same kind and message.
type CallbackError struct {
	Kind    string
	Message string
}

func (e *CallbackError) Error() string { return e.Kind + ": " + e.Message }
