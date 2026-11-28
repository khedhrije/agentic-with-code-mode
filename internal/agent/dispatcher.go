package agent

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"github.com/codemode/codemode/internal/catalog"
	"github.com/codemode/codemode/internal/store"
)

// executionState tracks one active sandbox execution so the callback RPC
// can validate the token and route events and audits.
type executionState struct {
	executionID uuid.UUID
	token       string
	conv        *store.Conversation
	emit        Emitter
	dataInBytes atomic.Int64
}

// registry maps one-shot callback tokens to active executions.
type registry struct {
	mu      sync.RWMutex
	byToken map[string]*executionState
}

func newRegistry() *registry { return &registry{byToken: map[string]*executionState{}} }

func (r *registry) register(s *executionState) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.byToken[s.token] = s
}

func (r *registry) unregister(token string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.byToken, token)
}

func (r *registry) lookup(token string) *executionState {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.byToken[token]
}

func randomToken() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return uuid.NewString()
	}
	return hex.EncodeToString(b[:])
}

// DispatchCallback serves the sandbox RPC: it resolves the JS tool name,
// enforces the conversation whitelist, runs the human approval gate for
// write tools, dispatches to MCP and audits everything. It is invoked by
// the /internal/tool-call endpoint with the execution's one-shot token.
func (a *Agent) DispatchCallback(ctx context.Context, token, executionID, jsName string, seq int, args json.RawMessage) (json.RawMessage, *CallbackError) {
	state := a.reg.lookup(token)
	if state == nil {
		return nil, &CallbackError{Kind: ErrKindInternal, Message: "unknown or expired execution token"}
	}
	if state.executionID.String() != executionID {
		return nil, &CallbackError{Kind: ErrKindInternal, Message: "execution token mismatch"}
	}

	entry, ok := a.deps.Catalog.Lookup(jsName)
	if !ok {
		return nil, &CallbackError{Kind: ErrKindUnknownTool,
			Message: fmt.Sprintf("tool %q is not in the catalog; call search_tools and describe_tools first", jsName)}
	}
	if !conversationAllows(state.conv, jsName) {
		return nil, &CallbackError{Kind: ErrKindNotAllowed,
			Message: fmt.Sprintf("tool %q is not whitelisted for this conversation", jsName)}
	}

	if seq == 0 {
		seq = int(state.dataInBytes.Load()) // stable-ish fallback
	}

	// Announce the call.
	_ = state.emit.Emit(ctx, EventToolCall, ToolCallEvent{
		Seq: seq, Tool: jsName, Phase: "start", Args: args,
	})

	start := time.Now()
	status := "ok"
	var approvalID *uuid.UUID
	var cbErr *CallbackError
	var result json.RawMessage

	if !entry.ReadOnly {
		approval, err := a.deps.Approvals.Create(ctx, state.conv.ID, state.executionID, jsName, args)
		if err != nil {
			a.audit(ctx, state, seq, entry, args, 0, time.Since(start), "error", nil, err.Error())
			return nil, &CallbackError{Kind: ErrKindInternal, Message: "approval could not be created: " + err.Error()}
		}
		approvalID = &approval.ID
		_ = state.emit.Emit(ctx, EventApprovalRequired, ApprovalRequiredEvent{
			ApprovalID: approval.ID.String(),
			Tool:       jsName,
			Args:       args,
			ExpiresAt:  approval.ExpiresAt.Format(time.RFC3339),
		})

		outcome, err := a.deps.Approvals.Wait(ctx, approval.ID)
		if err != nil {
			a.audit(ctx, state, seq, entry, args, 0, time.Since(start), "expired", approvalID, "turn aborted while waiting")
			return nil, &CallbackError{Kind: ErrKindInternal, Message: "approval wait interrupted: " + err.Error()}
		}
		switch outcome {
		case "approved":
			// proceed to the tool call
		case "denied":
			a.audit(ctx, state, seq, entry, args, 0, time.Since(start), "denied", approvalID, "denied by user")
			_ = state.emit.Emit(ctx, EventToolCall, ToolCallEvent{
				Seq: seq, Tool: jsName, Phase: "end", DurationMS: ms(time.Since(start)), Error: "ApprovalDenied: refused by the user"})
			return nil, &CallbackError{Kind: ErrKindApprovalDenied, Message: "the user refused this write operation"}
		default: // expired, canceled
			a.audit(ctx, state, seq, entry, args, 0, time.Since(start), "expired", approvalID, outcome)
			_ = state.emit.Emit(ctx, EventToolCall, ToolCallEvent{
				Seq: seq, Tool: jsName, Phase: "end", DurationMS: ms(time.Since(start)), Error: "ApprovalDenied: request " + outcome})
			return nil, &CallbackError{Kind: ErrKindApprovalDenied, Message: "the approval request " + outcome + " before a decision"}
		}
	}

	tr, err := a.deps.MCP.CallTool(ctx, entry.Server, entry.Tool, args)
	if err != nil {
		status = "error"
		cbErr = &CallbackError{Kind: ErrKindRPC, Message: err.Error()}
		a.audit(ctx, state, seq, entry, args, 0, time.Since(start), status, approvalID, cbErr.Message)
	} else if tr.IsError {
		status = "error"
		cbErr = &CallbackError{Kind: ErrKindToolError, Message: tr.Text}
		a.audit(ctx, state, seq, entry, args, len(tr.Text), time.Since(start), status, approvalID, tr.Text)
	} else {
		result = tr.JSON
		if len(result) == 0 {
			result = []byte(strings.TrimSpace(tr.Text))
		}
		state.dataInBytes.Add(int64(len(result)))
		a.audit(ctx, state, seq, entry, args, len(result), time.Since(start), status, approvalID, "")
	}

	ev := ToolCallEvent{Seq: seq, Tool: jsName, Phase: "end", DurationMS: ms(time.Since(start))}
	if cbErr != nil {
		ev.Error = cbErr.Kind + ": " + cbErr.Message
	} else {
		ev.Bytes = int64(len(result))
	}
	_ = state.emit.Emit(ctx, EventToolCall, ev)
	return result, cbErr
}

// audit persists one tool call row; audit failures are logged, never fatal
// for the turn. The write uses a context detached from the turn so an
// abort (client disconnect) still leaves the audit trail complete.
func (a *Agent) audit(ctx context.Context, state *executionState, seq int, entry catalog.Entry, args json.RawMessage, resultBytes int, dur time.Duration, status string, approvalID *uuid.UUID, message string) {
	tc := &store.ToolCallAudit{
		ExecutionID: state.executionID,
		Seq:         seq,
		Server:      entry.Server,
		ToolName:    entry.Tool,
		Arguments:   args,
		ResultBytes: resultBytes,
		DurationMS:  int(dur.Milliseconds()),
		Status:      status,
		ApprovalID:  approvalID,
	}
	dbCtx, cancel := detached(ctx, 5*time.Second)
	defer cancel()
	if err := a.deps.Store.CreateToolCall(dbCtx, tc); err != nil {
		a.deps.Log.Error().Err(err).Str("execution_id", state.executionID.String()).Msg("audit tool call failed")
	}
	if status == "error" && message != "" {
		a.deps.Log.Warn().Str("tool", entry.JSName).Str("status", status).Msg(message)
	}
}

// conversationAllows applies the per-conversation whitelist (nil = all).
func conversationAllows(conv *store.Conversation, jsName string) bool {
	if conv.AllowedTools == nil {
		return true
	}
	for _, n := range conv.AllowedTools {
		if n == jsName {
			return true
		}
	}
	return false
}

func ms(d time.Duration) int64 { return d.Milliseconds() }

// allowedTools computes the tool list for one execution.
func (a *Agent) allowedTools(conv *store.Conversation) []string {
	entries := a.deps.Catalog.Entries()
	if conv.AllowedTools == nil {
		out := make([]string, 0, len(entries))
		for _, e := range entries {
			out = append(out, e.JSName)
		}
		return out
	}
	allowed := make([]string, 0, len(conv.AllowedTools))
	for _, name := range conv.AllowedTools {
		if _, ok := a.deps.Catalog.Lookup(name); ok {
			allowed = append(allowed, name)
		}
	}
	return allowed
}
