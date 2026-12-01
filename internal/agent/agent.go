package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog"

	"github.com/codemode/codemode/internal/config"
	"github.com/codemode/codemode/internal/domain"
	"github.com/codemode/codemode/internal/guard"
	"github.com/codemode/codemode/internal/llm"
	"github.com/codemode/codemode/internal/store"
)

// Deps wires the agent to its collaborators. Every dependency is an
// interface so the loop is testable without Postgres, MCP or a real LLM.
type Deps struct {
	Config    *config.Config
	Policy    domain.Policy
	Log       zerolog.Logger
	LLM       llm.Client
	Catalog   ToolSearcher
	MCP       MCPCaller
	Runner    CodeRunner
	Store     Store
	Approvals ApprovalGate
	Guard     GuardGate
	// Egress executes guarded outbound HTTP for the http.request
	// virtual tool; nil disables it.
	Egress EgressCaller
	// Web runs server-side search/fetch for the virtual tools.
	Web         WebSearcher
	CallbackURL string // base URL the sandbox calls back (api internal endpoint)
}

// Agent runs Code Mode turns.
type Agent struct {
	deps Deps
	reg  *registry
}

// New builds the agent.
func New(deps Deps) *Agent {
	return &Agent{deps: deps, reg: newRegistry()}
}

// toolDefs exposes the model-facing tools: exactly three, whatever the
// size of the MCP catalog.
func (a *Agent) toolDefs() []llm.ToolDef {
	return []llm.ToolDef{
		{
			Name:        "search_tools",
			Description: "Full-text search over the tool catalog. Returns tool names (JS form, e.g. \"crm.list_orders\") with a one-line summary. Always call this before writing code.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"query": map[string]any{
						"type":        "string",
						"description": "keywords to search for (tool names, server names, purposes)",
					},
					"limit": map[string]any{
						"type":        "integer",
						"description": "maximum results (default 12, max 25)",
					},
				},
				"required": []string{"query"},
			},
		},
		{
			Name:        "describe_tools",
			Description: "Get the TypeScript declarations (input and output types with doc comments) for the named tools, so you can write correct code. Names are the JS names returned by search_tools.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"names": map[string]any{
						"type":        "array",
						"items":       map[string]any{"type": "string"},
						"description": "tool names to describe (1 to 10)",
					},
				},
				"required": []string{"names"},
			},
		},
		{
			Name:        "execute_code",
			Description: "Run JavaScript in an isolated sandbox. The program calls tools with `await tools.<server>.<tool>(input)` (snake_case names, discovered via search_tools/describe_tools), may use Promise.all, and must end with `return <compact result>`. Only the return value and console.log output come back, truncated. A failed tool call rejects with a catchable ToolCallError {toolName, kind, message}. Write tools pause for human approval; a refusal rejects with kind \"ApprovalDenied\". On error you receive the kind, message and offending line: fix and retry (at most 3 attempts per turn).",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"code": map[string]any{
						"type":        "string",
						"description": "the JavaScript program to run",
					},
				},
				"required": []string{"code"},
			},
		},
	}
}

// Run performs one user turn: it streams the model answer, executes the
// three tools as requested, and finishes with a done event. A client
// disconnect cancels the context and aborts the turn.
func (a *Agent) Run(ctx context.Context, conv *store.Conversation, userContent string, emit Emitter) error {
	started := time.Now()
	var total UsageTotal
	var costUSD float64
	var lastModel string

	// 1. Persist the user message.
	userMsg := &store.Message{ConversationID: conv.ID, Role: "user", Content: userContent}
	if err := a.deps.Store.CreateMessage(ctx, userMsg); err != nil {
		return fmt.Errorf("persist user message: %w", err)
	}

	// Garde-fou 1 : arbitrage de la demande avant d'invoquer le modèle.
	turnState := guard.NewTurnState()
	if a.deps.Guard != nil {
		verdict := a.deps.Guard.CheckRequest(ctx, userContent)
		_ = emit.Emit(ctx, EventGuard, guardEventFrom(verdict))

		// Copier write_intent dans le TurnState.
		if wi, ok := verdict.States["write_intent"]; ok {
			turnState.SetWriteIntent(wi)
		}
		if verdict.Vigilance {
			turnState.SetVigilance(true)
		}

		switch verdict.Decision {
		case guard.DecisionReject:
			refusal := refusalMessage(a.deps.Policy, verdict.Reasons)
			am := &store.Message{ConversationID: conv.ID, Role: "assistant", Content: refusal}
			dbCtx, cancel := detached(ctx, 5*time.Second)
			defer cancel()
			if err := a.deps.Store.CreateMessage(dbCtx, am); err != nil {
				a.deps.Log.Error().Err(err).Msg("persist guard refusal failed")
			}
			_ = emit.Emit(ctx, EventToken, map[string]string{"delta": refusal})
			_ = emit.Emit(ctx, EventDone, DoneEvent{MessageID: am.ID.String(), TurnMS: time.Since(started).Milliseconds()})
			return nil
		case guard.DecisionConfirm:
			// Mode incertain : demander confirmation à l'utilisateur.
			// Pour l'instant, on passe en vigilance et on continue
			// (la modale de confirmation arrive avec l'étape 9).
			turnState.SetVigilance(true)
		}
	}

	// 2. Rebuild the LLM history from persisted messages.
	history, err := a.history(ctx, conv.ID)
	if err != nil {
		return err
	}
	messages := append([]llm.Message{{Role: llm.RoleSystem, Content: systemPrompt(a.deps.Policy, a.deps.Config.Agent.MaxCodeAttempts)}}, history...)

	// 3. The model loop.
	codeErrors := 0
	executions := 0
	lastAssistantID := ""
	for iteration := 0; iteration < a.deps.Config.Agent.MaxIterations; iteration++ {
		var content strings.Builder
		completion, err := a.deps.LLM.CreateChatCompletionStream(ctx, llm.ChatRequest{
			Messages: messages,
			Tools:    a.toolDefs(),
		}, func(delta string) {
			content.WriteString(delta)
			_ = emit.Emit(ctx, EventToken, map[string]string{"delta": delta})
		})
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			_ = emit.Emit(ctx, EventError, ErrorEvent{Message: "model call failed: " + err.Error()})
			return fmt.Errorf("llm: %w", err)
		}

		total.PromptTokens += completion.Usage.PromptTokens
		total.CompletionTokens += completion.Usage.CompletionTokens
		total.CacheHitTokens += completion.Usage.CacheHitTokens
		total.CacheMissTokens += completion.Usage.CacheMissTokens
		costUSD += completion.CostUSD
		if completion.Model != "" {
			lastModel = completion.Model
		}
		// Registre de consommation : chaque completion compte, y compris
		// les itérations intermédiaires (aucun trou entre tours).
		convID := conv.ID
		dbCtx, cancel := detached(ctx, 3*time.Second)
		if err := a.deps.Store.RecordUsage(dbCtx, &store.UsageEvent{
			Kind:           store.UsageLLM,
			ConversationID: &convID,
			Model:          completion.Model,
			Quantity:       float64(completion.Usage.PromptTokens + completion.Usage.CompletionTokens),
			Unit:           "tokens",
			CostUSD:        completion.CostUSD,
		}); err != nil {
			a.deps.Log.Warn().Err(err).Msg("record llm usage failed")
		}
		cancel()

		// Persist the assistant message (with its tool calls, if any).
		am := &store.Message{
			ConversationID:   conv.ID,
			Role:             "assistant",
			Content:          content.String(),
			PromptTokens:     completion.Usage.PromptTokens,
			CompletionTokens: completion.Usage.CompletionTokens,
			CacheHitTokens:   completion.Usage.CacheHitTokens,
			CacheMissTokens:  completion.Usage.CacheMissTokens,
			CostUSD:          completion.CostUSD,
		}
		if len(completion.ToolCalls) > 0 {
			am.ToolCalls, err = marshalToolCalls(completion.ToolCalls)
			if err != nil {
				return fmt.Errorf("marshal tool calls: %w", err)
			}
		}
		if err := a.deps.Store.CreateMessage(ctx, am); err != nil {
			return fmt.Errorf("persist assistant message: %w", err)
		}
		lastAssistantID = am.ID.String()

		messages = append(messages, llm.Message{
			Role: llm.RoleAssistant, Content: completion.Content, ToolCalls: completion.ToolCalls,
		})

		if len(completion.ToolCalls) == 0 {
			break // final answer streamed
		}

		// Execute each requested tool and persist the results.
		for _, tc := range completion.ToolCalls {
			result := a.handleToolCall(ctx, conv, am, tc, emit, &codeErrors, &executions, userContent, turnState)
			toolMsg := &store.Message{
				ConversationID: conv.ID,
				Role:           "tool",
				Content:        string(result),
				ToolCallID:     tc.ID,
			}
			if err := a.deps.Store.CreateMessage(ctx, toolMsg); err != nil {
				return fmt.Errorf("persist tool message: %w", err)
			}
			messages = append(messages, llm.Message{
				Role: llm.RoleTool, Content: string(result), ToolCallID: tc.ID,
			})
		}
	}

	_ = emit.Emit(ctx, EventDone, DoneEvent{
		MessageID: lastAssistantID,
		Usage:     total,
		TurnMS:    time.Since(started).Milliseconds(),
		Model:     lastModel,
		CostUSD:   costUSD,
	})
	return nil
}

// handleToolCall executes one of the three model-facing tools and returns
// the JSON tool result for the model.
func (a *Agent) handleToolCall(ctx context.Context, conv *store.Conversation, am *store.Message, tc llm.ToolCall, emit Emitter, codeErrors, executions *int, userContent string, turnState *guard.TurnState) json.RawMessage {
	switch tc.Name {
	case "search_tools":
		return a.handleSearch(ctx, tc, emit)
	case "describe_tools":
		return a.handleDescribe(ctx, tc, emit)
	case "execute_code":
		return a.handleExecute(ctx, conv, am, tc, emit, codeErrors, executions, userContent, turnState)
	default:
		return errorJSON(fmt.Sprintf("unknown tool %q: only search_tools, describe_tools and execute_code exist", tc.Name))
	}
}

func (a *Agent) handleSearch(ctx context.Context, tc llm.ToolCall, emit Emitter) json.RawMessage {
	var args struct {
		Query string `json:"query"`
		Limit int    `json:"limit"`
	}
	if err := json.Unmarshal([]byte(tc.Arguments), &args); err != nil {
		return errorJSON("invalid search_tools arguments: " + err.Error())
	}
	limit := args.Limit
	if limit <= 0 {
		limit = 12
	}
	if limit > 25 {
		limit = 25
	}
	started := time.Now()
	hits, err := a.deps.Catalog.Search(ctx, args.Query, limit)
	if err != nil {
		return errorJSON("search failed: " + err.Error())
	}
	event := ToolSearchEvent{Query: args.Query, DurationMS: ms(time.Since(started))}
	out := struct {
		Results []SearchHitEvent `json:"results"`
	}{Results: make([]SearchHitEvent, 0, len(hits))}
	for _, h := range hits {
		event.Results = append(event.Results, SearchHitEvent{Name: h.Name, Summary: h.Summary})
		out.Results = append(out.Results, SearchHitEvent{Name: h.Name, Summary: h.Summary})
	}
	_ = emit.Emit(ctx, EventToolSearch, event)
	b, _ := json.Marshal(out)
	return b
}

func (a *Agent) handleDescribe(ctx context.Context, tc llm.ToolCall, emit Emitter) json.RawMessage {
	var args struct {
		Names []string `json:"names"`
	}
	if err := json.Unmarshal([]byte(tc.Arguments), &args); err != nil {
		return errorJSON("invalid describe_tools arguments: " + err.Error())
	}
	if len(args.Names) == 0 {
		return errorJSON("names must list at least one tool")
	}
	if len(args.Names) > 10 {
		args.Names = args.Names[:10]
	}
	ts, err := a.deps.Catalog.Describe(args.Names)
	if err != nil {
		return errorJSON(err.Error())
	}
	_ = emit.Emit(ctx, EventToolDescribe, ToolDescribeEvent{Names: args.Names, Bytes: len(ts)})
	b, _ := json.Marshal(struct {
		Typescript string `json:"typescript"`
	}{ts})
	return b
}

func (a *Agent) handleExecute(ctx context.Context, conv *store.Conversation, am *store.Message, tc llm.ToolCall, emit Emitter, codeErrors, executions *int, userContent string, turnState *guard.TurnState) json.RawMessage {
	var args struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal([]byte(tc.Arguments), &args); err != nil {
		return errorJSON("invalid execute_code arguments: " + err.Error())
	}
	if args.Code == "" {
		return errorJSON("code must not be empty")
	}
	if *codeErrors >= a.deps.Config.Agent.MaxCodeAttempts {
		return errorJSON(fmt.Sprintf("you have used all %d code attempts for this turn: answer with what you have",
			a.deps.Config.Agent.MaxCodeAttempts))
	}
	if *executions >= a.deps.Config.Agent.MaxExecutions {
		return errorJSON(fmt.Sprintf("execution budget exhausted for this turn (%d): answer with what you have", a.deps.Config.Agent.MaxExecutions))
	}
	limits := a.codeLimits()
	if len(args.Code) > limits.MaxCodeBytes {
		return errorJSON(fmt.Sprintf("code is %d bytes, limit is %d", len(args.Code), limits.MaxCodeBytes))
	}

	*executions++
	exec := &store.Execution{
		ConversationID: conv.ID,
		MessageID:      &am.ID,
		Attempt:        *executions,
		Code:           args.Code,
	}
	if err := a.deps.Store.CreateExecution(ctx, exec); err != nil {
		return errorJSON("execution could not be recorded: " + err.Error())
	}

	// Collecter le contexte de découverte pour la porte 2b.
	discoveryContext := a.collectDiscovery(ctx, conv)

	// Garde-fou 2a : analyse statique (déterministe, fail-closed).
	if a.deps.Guard != nil {
		allowedTools := a.allowedTools(conv)
		toolInfos := a.guardToolInfos(allowedTools)
		toolMap := make(map[string]guard.ToolInfo, len(toolInfos))
		for _, ti := range toolInfos {
			toolMap[ti.Name] = ti
		}

		staticVerdict := a.deps.Guard.CheckStatic(args.Code, toolMap, turnState)
		_ = emit.Emit(ctx, EventGuard, guardEventFrom(staticVerdict))

		if staticVerdict.Decision == guard.DecisionBlock || staticVerdict.Decision == guard.DecisionRetry {
			*codeErrors++
			runErr := &CodeError{Kind: "guardrail-blocked", Message: staticVerdict.Notices[0].Text}
			payload := errorPayload(&CodeResult{Error: runErr}, a.attemptsLeft(codeErrors))
			dbCtx, cancel := detached(ctx, 5*time.Second)
			defer cancel()
			a.finishExecution(dbCtx, exec, "error", runErr, nil, nil, CodeMetrics{}, int64(len(payload)))
			ev := ExecutionResultEvent{OK: false, Attempt: exec.Attempt, Error: runErr}
			_ = emit.Emit(ctx, EventExecutionResult, ev)
			return payload
		}

		// Garde-fou 2b : arbitrage JEV du programme, avec la narration du
		// modèle (l'étape en cours d'un workflow multi-étapes) en contexte.
		jevVerdict := a.deps.Guard.CheckCodeFull(ctx, userContent, args.Code, toolInfos, turnState, discoveryContext, am.Content)
		_ = emit.Emit(ctx, EventGuard, guardEventFrom(jevVerdict))

		if jevVerdict.Decision == guard.DecisionBlock {
			*codeErrors++
			msg := "Le programme a été bloqué par le garde-fou."
			if len(jevVerdict.Reasons) > 0 {
				msg = jevVerdict.Reasons[0]
			}
			runErr := &CodeError{Kind: "guardrail-blocked", Message: msg}
			payload := errorPayload(&CodeResult{Error: runErr}, a.attemptsLeft(codeErrors))
			dbCtx, cancel := detached(ctx, 5*time.Second)
			defer cancel()
			a.finishExecution(dbCtx, exec, "error", runErr, nil, nil, CodeMetrics{}, int64(len(payload)))
			ev := ExecutionResultEvent{OK: false, Attempt: exec.Attempt, Error: runErr}
			_ = emit.Emit(ctx, EventExecutionResult, ev)
			return payload
		}
		if jevVerdict.Decision == guard.DecisionRetry {
			*codeErrors++
			msg := "Le programme doit être réécrit."
			if len(jevVerdict.Reasons) > 0 {
				// Donner au modèle la cause exacte pour qu'il adapte le
				// programme plutôt qu'il n'abandonne l'étape.
				msg = fmt.Sprintf("Le garde-fou demande de réécrire le programme (%s). Simplifie-le pour qu'il ne fasse que l'étape annoncée, sans données au-delà de la demande.", strings.Join(jevVerdict.Reasons, ", "))
			}
			if len(jevVerdict.Notices) > 0 {
				msg = msg + " " + jevVerdict.Notices[0].Text
			}
			runErr := &CodeError{Kind: "guardrail-retry", Message: msg}
			payload := errorPayload(&CodeResult{Error: runErr}, a.attemptsLeft(codeErrors))
			dbCtx, cancel := detached(ctx, 5*time.Second)
			defer cancel()
			a.finishExecution(dbCtx, exec, "error", runErr, nil, nil, CodeMetrics{}, int64(len(payload)))
			ev := ExecutionResultEvent{OK: false, Attempt: exec.Attempt, Error: runErr}
			_ = emit.Emit(ctx, EventExecutionResult, ev)
			return payload
		}
		if jevVerdict.Vigilance {
			turnState.SetVigilance(true)
		}
	}

	state := &executionState{
		executionID: exec.ID,
		token:       randomToken(),
		conv:        conv,
		emit:        emit,
	}
	a.reg.register(state)
	defer a.reg.unregister(state.token)

	_ = emit.Emit(ctx, EventCode, CodeEvent{Code: args.Code, Attempt: exec.Attempt})

	res, err := a.deps.Runner.Run(ctx, CodeRun{
		ExecutionID: exec.ID.String(),
		Token:       state.token,
		Code:        args.Code,
		Tools:       a.allowedTools(conv),
		CallbackURL: a.deps.CallbackURL + "/internal/tool-call",
		Limits:      limits,
	}, nil)

	logs := []string{}
	if res != nil {
		logs = logStrings(res.Logs)
	}

	if err != nil || res == nil {
		*codeErrors++
		runErr := &CodeError{Kind: "sandbox-unavailable", Message: "the sandbox service could not run the program"}
		if err != nil {
			runErr.Message += ": " + err.Error()
		}
		payload := errorPayload(&CodeResult{Error: runErr}, a.attemptsLeft(codeErrors))
		a.finishExecution(ctx, exec, "aborted", runErr, nil, logs, CodeMetrics{}, int64(len(payload)))
		ev := ExecutionResultEvent{OK: false, Attempt: exec.Attempt, Error: runErr, Logs: logs}
		_ = emit.Emit(ctx, EventExecutionResult, ev)
		return payload
	}

	if res.OK {
		payload, size := truncateResult(res, a.deps.Config.Agent.TruncateBytes)

		// Garde-fou 3 : masquage déterministe + bilan + arbitrage JEV.
		if a.deps.Guard != nil {
			// 3a. Masquage des secrets (toujours actif, même dégradé).
			redaction := a.deps.Guard.Redact(res.Returns)
			if len(redaction.Counts) > 0 {
				_ = emit.Emit(ctx, EventGuard, GuardEvent{
					Gate: "result", Decision: "redact",
				})
				res.Returns = redaction.Output
			}

			// 3b. Bilan d'exécution.
			bilan := a.deps.Guard.BuildBilan(turnState.GetExecLog(), false)
			if bilan.HasIssues() {
				_ = emit.Emit(ctx, EventGuard, GuardEvent{
					Gate: "result", Decision: "notice",
					Notices: []guard.Notice{{
						Code: "execution.bilan",
						Text: "Une partie de l'exécution a échoué (voir _bilan). Votre réponse doit le signaler.",
					}},
				})
			}
			payload = a.deps.Guard.InjectBilan(payload, bilan)

			// 3c. Arbitrage JEV du résultat.
			resultVerdict := a.deps.Guard.CheckResult(ctx, userContent, res.Returns, turnState)
			_ = emit.Emit(ctx, EventGuard, guardEventFrom(resultVerdict))

			if resultVerdict.Decision == guard.DecisionRedact {
				// Quarantaine : encapsuler le résultat.
				payload = quarantineResult(res.Returns, payload)
				size = len(payload)
			}
			if len(resultVerdict.Notices) > 0 {
				for _, n := range resultVerdict.Notices {
					payload = appendNotices(payload, []string{n.Text})
				}
				size = len(payload)
			}
			if resultVerdict.Vigilance {
				turnState.SetVigilance(true)
			}
		}

		metrics := MetricsEvent{
			SandboxInBytes: max64(res.Metrics.DataInBytes, state.dataInBytes.Load()),
			LLMOutBytes:    int64(size),
			ToolCalls:      res.Metrics.ToolCalls,
			DurationMS:     res.Metrics.DurationMS,
		}
		a.finishExecution(ctx, exec, "ok", nil, payload, logs, res.Metrics, int64(size))
		ev := ExecutionResultEvent{OK: true, Attempt: exec.Attempt, Return: res.Returns, Logs: logs, Metrics: metrics}
		_ = emit.Emit(ctx, EventExecutionResult, ev)
		return payload
	}

	// Failed program: the model gets the kind, message and line.
	*codeErrors++
	payload := errorPayload(res, a.attemptsLeft(codeErrors))
	a.finishExecution(ctx, exec, "error", res.Error, nil, logs, res.Metrics, int64(len(payload)))
	ev := ExecutionResultEvent{OK: false, Attempt: exec.Attempt, Error: res.Error, Logs: logs, Metrics: MetricsEvent{
		SandboxInBytes: res.Metrics.DataInBytes,
		DurationMS:     res.Metrics.DurationMS,
		ToolCalls:      res.Metrics.ToolCalls,
	}}
	_ = emit.Emit(ctx, EventExecutionResult, ev)
	return payload
}

func (a *Agent) attemptsLeft(codeErrors *int) int {
	left := a.deps.Config.Agent.MaxCodeAttempts - *codeErrors
	if left < 0 {
		return 0
	}
	return left
}

func (a *Agent) codeLimits() CodeLimits {
	l := a.deps.Config.Sandbox.Limits
	return CodeLimits{
		WallClock:        l.WallClock,
		Compute:          l.Compute,
		MaxToolCalls:     l.MaxToolCalls,
		MaxCodeBytes:     l.MaxCodeBytes,
		MaxDataBytes:     l.MaxDataBytes,
		MaxParallelCalls: l.MaxParallelCalls,
	}
}

// finishExecution completes the execution audit row. Persistence is
// detached from the turn context: an aborted turn must still record its
// outcome instead of leaving the row in "running" state forever.
func (a *Agent) finishExecution(ctx context.Context, exec *store.Execution, status string, runErr *CodeError, returns json.RawMessage, logs []string, m CodeMetrics, llmOutBytes int64) {
	out := &store.ExecutionOutcome{
		ID: exec.ID, Status: status, Returns: returns,
		Logs:           strings.Join(logs, "\n"),
		SandboxInBytes: m.DataInBytes,
		LLMOutBytes:    llmOutBytes,
		ToolCallCount:  m.ToolCalls,
		DurationMS:     int(m.DurationMS),
	}
	if runErr != nil {
		out.Error = &store.RunErrorInfo{Kind: runErr.Kind, Message: runErr.Message, Line: runErr.Line}
	}
	dbCtx, cancel := detached(ctx, 5*time.Second)
	defer cancel()
	if err := a.deps.Store.FinishExecution(dbCtx, out); err != nil {
		a.deps.Log.Error().Err(err).Str("execution_id", exec.ID.String()).Msg("finish execution failed")
	}
}

// detached returns a context that keeps the turn's values but ignores its
// cancellation, bounded by a timeout — used for audit persistence that
// must survive an aborted turn.
func detached(ctx context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), timeout)
}

// history converts persisted messages into the LLM conversation shape.
func (a *Agent) history(ctx context.Context, conversationID uuid.UUID) ([]llm.Message, error) {
	msgs, _, err := a.deps.Store.ListMessages(ctx, conversationID, 80, 0)
	if err != nil {
		return nil, fmt.Errorf("load history: %w", err)
	}
	out := make([]llm.Message, 0, len(msgs))
	for _, m := range msgs {
		switch m.Role {
		case "user":
			out = append(out, llm.Message{Role: llm.RoleUser, Content: m.Content})
		case "assistant":
			lm := llm.Message{Role: llm.RoleAssistant, Content: m.Content}
			if len(m.ToolCalls) > 0 {
				var rows []store.ToolCallRow
				if err := json.Unmarshal(m.ToolCalls, &rows); err != nil {
					return nil, fmt.Errorf("decode tool calls of message %s: %w", m.ID, err)
				}
				for _, r := range rows {
					lm.ToolCalls = append(lm.ToolCalls, llm.ToolCall{ID: r.ID, Name: r.Function.Name, Arguments: r.Function.Arguments})
				}
			}
			out = append(out, lm)
		case "tool":
			out = append(out, llm.Message{Role: llm.RoleTool, Content: m.Content, ToolCallID: m.ToolCallID})
		}
	}
	return out, nil
}

func marshalToolCalls(calls []llm.ToolCall) (json.RawMessage, error) {
	rows := make([]store.ToolCallRow, 0, len(calls))
	for _, c := range calls {
		rows = append(rows, store.ToolCallRow{
			ID:       c.ID,
			Type:     "function",
			Function: store.ToolCallFunction{Name: c.Name, Arguments: c.Arguments},
		})
	}
	b, err := json.Marshal(rows)
	if err != nil {
		return nil, err
	}
	return json.RawMessage(b), nil
}

func errorJSON(msg string) json.RawMessage {
	b, _ := json.Marshal(struct {
		Error string `json:"error"`
	}{msg})
	return b
}

func max64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// guardToolInfos builds the tool list shown to the code gate.
func (a *Agent) guardToolInfos(jsNames []string) []guard.ToolInfo {
	infos := make([]guard.ToolInfo, 0, len(jsNames))
	for _, name := range jsNames {
		if entry, ok := a.deps.Catalog.Lookup(name); ok {
			infos = append(infos, guard.ToolInfo{
				Name:        entry.JSName,
				Description: entry.Description,
				Write:       !entry.ReadOnly,
			})
		}
	}
	return infos
}

// appendNotices adds guardrail notices to a JSON tool payload.
func appendNotices(payload json.RawMessage, notices []string) json.RawMessage {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(payload, &obj); err != nil {
		return payload
	}
	var existing []string
	if raw, ok := obj["notices"]; ok {
		_ = json.Unmarshal(raw, &existing)
	}
	merged := append(existing, notices...)
	b, err := json.Marshal(merged)
	if err != nil {
		return payload
	}
	obj["notices"] = b
	out, err := json.Marshal(obj)
	if err != nil {
		return payload
	}
	return out
}

// collectDiscovery gathers the tool search results and TypeScript
// declarations from this conversation to give JEV the context of what
// the model discovered before writing the program.
func (a *Agent) collectDiscovery(ctx context.Context, conv *store.Conversation) string {
	msgs, _, err := a.deps.Store.ListMessages(ctx, conv.ID, 30, 0)
	if err != nil {
		return ""
	}
	var parts []string
	for _, m := range msgs {
		if m.Role != "tool" {
			continue
		}
		// search_tools results: {"results":[{"name":"...","summary":"..."}]}
		var search struct {
			Results []struct {
				Name    string `json:"name"`
				Summary string `json:"summary"`
			} `json:"results"`
		}
		if err := json.Unmarshal([]byte(m.Content), &search); err == nil && len(search.Results) > 0 {
			for _, r := range search.Results {
				parts = append(parts, "outil trouvé : "+r.Name+" — "+r.Summary)
			}
			continue
		}
		// describe_tools results: {"typescript":"...", "names":[...]}
		var describe struct {
			Typescript string   `json:"typescript"`
			Names      []string `json:"names"`
		}
		if err := json.Unmarshal([]byte(m.Content), &describe); err == nil && describe.Typescript != "" {
			// Extraire les signatures (lignes avec "=>" ou "interface")
			for _, line := range strings.Split(describe.Typescript, "\n") {
				line = strings.TrimSpace(line)
				if strings.HasPrefix(line, "interface ") || strings.Contains(line, "(input:") {
					parts = append(parts, "déclaration : "+line)
				}
			}
		}
	}
	return strings.Join(parts, "\n")
}

// guardEventFrom converts a guard.Verdict to the SSE GuardEvent payload.
func guardEventFrom(v guard.Verdict) GuardEvent {
	return GuardEvent{
		Gate:          v.Gate,
		Decision:      string(v.Decision),
		Reasons:       v.Reasons,
		Probabilities: v.Scores,
		Degraded:      v.Degraded,
		Vigilance:     v.Vigilance,
		Notices:       v.Notices,
		LatencyMS:     v.LatencyMS,
	}
}

// refusalMessage returns the user-facing refusal for a gate 1 reject,
// from the domain policy.
func refusalMessage(p domain.Policy, reasons []string) string {
	if len(reasons) == 0 {
		return p.Refusal("")
	}
	return p.Refusal(reasons[0])
}

// quarantineResult wraps an untrusted result in a quarantine envelope.
func quarantineResult(raw json.RawMessage, payload json.RawMessage) json.RawMessage {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(payload, &obj); err != nil {
		return payload
	}
	obj["donnees_non_fiables"] = raw
	delete(obj, "return")
	out, err := json.Marshal(obj)
	if err != nil {
		return payload
	}
	return out
}
