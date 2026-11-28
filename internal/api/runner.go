package api

import (
	"context"

	"github.com/codemode/codemode/internal/agent"
	"github.com/codemode/codemode/internal/sandbox"
)

// SandboxRunner adapts the sandbox HTTP client (sandbox.Engine) to the
// agent.CodeRunner interface. The dispatcher argument of the remote engine
// is unused: the sandbox service calls the api back over HTTP.
type SandboxRunner struct {
	engine   sandbox.Engine
	defaults sandbox.Limits
}

// NewSandboxRunner builds the adapter with default limits used to fill any
// zero field of a request.
func NewSandboxRunner(engine sandbox.Engine, defaults sandbox.Limits) *SandboxRunner {
	return &SandboxRunner{engine: engine, defaults: defaults}
}

// Run implements agent.CodeRunner.
func (r *SandboxRunner) Run(ctx context.Context, req agent.CodeRun, onLog func(agent.LogLine)) (*agent.CodeResult, error) {
	var logFn func(sandbox.LogLine)
	if onLog != nil {
		logFn = func(l sandbox.LogLine) { onLog(agent.LogLine{Level: l.Level, Text: l.Text}) }
	}
	res, err := r.engine.Run(ctx, sandbox.RunRequest{
		ExecutionID: req.ExecutionID,
		Code:        req.Code,
		Tools:       req.Tools,
		Limits: sandbox.Limits{
			WallClock:        req.Limits.WallClock,
			Compute:          req.Limits.Compute,
			MaxToolCalls:     req.Limits.MaxToolCalls,
			MaxCodeBytes:     req.Limits.MaxCodeBytes,
			MaxDataBytes:     req.Limits.MaxDataBytes,
			MaxParallelCalls: req.Limits.MaxParallelCalls,
		},
		Callback: sandbox.CallbackConfig{URL: req.CallbackURL, Token: req.Token},
	}, nil, logFn)
	if err != nil {
		return nil, err
	}
	return sandboxResultToAgent(res), nil
}

func sandboxResultToAgent(res *sandbox.RunResult) *agent.CodeResult {
	out := &agent.CodeResult{
		OK:      res.OK,
		Returns: res.Return,
		Logs:    make([]agent.LogLine, 0, len(res.Logs)),
		Metrics: agent.CodeMetrics{
			DurationMS:   res.Metrics.DurationMS,
			ComputeMS:    res.Metrics.ComputeMS,
			ToolCalls:    int(res.Metrics.ToolCalls),
			DataInBytes:  res.Metrics.DataInBytes,
			DataOutBytes: res.Metrics.DataOutBytes,
			LogsBytes:    res.Metrics.LogsBytes,
		},
	}
	for _, l := range res.Logs {
		out.Logs = append(out.Logs, agent.LogLine{Level: l.Level, Text: l.Text})
	}
	if res.Error != nil {
		out.Error = &agent.CodeError{Kind: res.Error.Kind, Message: res.Error.Message, Line: res.Error.Line}
	}
	return out
}
