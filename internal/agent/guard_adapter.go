package agent

import (
	"context"
	"encoding/json"

	"github.com/codemode/codemode/internal/guard"
)

// GuardServiceAdapter adapts *guard.Service to the GuardGate interface.
// The service already has the right method names; this adapter bridges
// the signature differences (old vs new interface).
type GuardServiceAdapter struct {
	*guard.Service
	config *guard.Config
}

// NewGuardServiceAdapter builds the adapter with the guard config.
func NewGuardServiceAdapter(service *guard.Service, config *guard.Config) *GuardServiceAdapter {
	return &GuardServiceAdapter{Service: service, config: config}
}

// Ensure the adapter satisfies the interface.
var _ GuardGate = (*GuardServiceAdapter)(nil)

func (a *GuardServiceAdapter) CheckStatic(code string, tools map[string]guard.ToolInfo, turn *guard.TurnState) guard.Verdict {
	report := guard.AnalyzeCode(code, tools)
	return guard.DecideGate2a(report, turn, a.config)
}

func (a *GuardServiceAdapter) CheckCodeWithContext(ctx context.Context, userMessage, code string, tools []guard.ToolInfo, turn *guard.TurnState, discoveryContext string) guard.Verdict {
	return a.Service.CheckCodeWithContext(ctx, userMessage, code, tools, turn, discoveryContext)
}

func (a *GuardServiceAdapter) CheckCodeFull(ctx context.Context, userMessage, code string, tools []guard.ToolInfo, turn *guard.TurnState, discoveryContext, assistantContext string) guard.Verdict {
	return a.Service.CheckCodeFull(ctx, userMessage, code, tools, turn, discoveryContext, assistantContext)
}

func (a *GuardServiceAdapter) CheckResult(ctx context.Context, userMessage string, result json.RawMessage, turn *guard.TurnState) guard.Verdict {
	return a.Service.CheckResult(ctx, userMessage, []byte(result), turn)
}

func (a *GuardServiceAdapter) CheckToolCall(check *guard.ToolCallCheck, toolName string, isWrite bool, argsValid bool) guard.ToolCallResult {
	return check.Check(toolName, isWrite, argsValid)
}

func (a *GuardServiceAdapter) Redact(data []byte) guard.RedactionResult {
	return guard.Redact(data)
}

func (a *GuardServiceAdapter) BuildBilan(calls []guard.CallRecord, aborted bool) *guard.Bilan {
	return guard.BuildBilan(calls, aborted)
}

func (a *GuardServiceAdapter) InjectBilan(payload json.RawMessage, bilan *guard.Bilan) json.RawMessage {
	return guard.InjectBilan(payload, bilan)
}
