package store

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// Execution is one sandbox code run (one execute_code tool call attempt).
type Execution struct {
	ID             uuid.UUID       `db:"id" json:"id"`
	ConversationID uuid.UUID       `db:"conversation_id" json:"conversation_id"`
	MessageID      *uuid.UUID      `db:"message_id" json:"message_id,omitempty"`
	Attempt        int             `db:"attempt" json:"attempt"`
	Code           string          `db:"code" json:"code"`
	Status         string          `db:"status" json:"status"`
	ErrorKind      *string         `db:"error_kind" json:"error_kind,omitempty"`
	ErrorMessage   *string         `db:"error_message" json:"error_message,omitempty"`
	ErrorLine      *int            `db:"error_line" json:"error_line,omitempty"`
	Returns        json.RawMessage `db:"return_value" json:"return_value,omitempty"`
	Logs           string          `db:"logs" json:"logs"`
	SandboxInBytes int64           `db:"sandbox_in_bytes" json:"sandbox_in_bytes"`
	LLMOutBytes    int64           `db:"llm_out_bytes" json:"llm_out_bytes"`
	ToolCallCount  int             `db:"tool_call_count" json:"tool_call_count"`
	DurationMS     int             `db:"duration_ms" json:"duration_ms"`
	StartedAt      time.Time       `db:"started_at" json:"started_at"`
	FinishedAt     *time.Time      `db:"finished_at" json:"finished_at,omitempty"`
}

// CreateExecution inserts a running execution and returns it with its id.
func (s *Store) CreateExecution(ctx context.Context, e *Execution) error {
	err := s.DB.GetContext(ctx, e,
		`INSERT INTO app.executions (conversation_id, message_id, attempt, code, status)
		 VALUES ($1, $2, $3, $4, 'running')
		 RETURNING id, conversation_id, message_id, attempt, code, status, started_at`,
		e.ConversationID, e.MessageID, e.Attempt, e.Code)
	if err != nil {
		return fmt.Errorf("create execution: %w", err)
	}
	return nil
}

// ExecutionOutcome completes a running execution.
type ExecutionOutcome struct {
	ID                          uuid.UUID
	Status                      string // ok | error | aborted
	Error                       *RunErrorInfo
	Returns                     json.RawMessage
	Logs                        string
	SandboxInBytes, LLMOutBytes int64
	ToolCallCount               int
	DurationMS                  int
}

// RunErrorInfo describes a failed program.
type RunErrorInfo struct {
	Kind, Message string
	Line          int
}

// FinishExecution completes the execution audit row.
func (s *Store) FinishExecution(ctx context.Context, o *ExecutionOutcome) error {
	if o.Status != "ok" && o.Status != "error" && o.Status != "aborted" {
		return fmt.Errorf("invalid execution status %q", o.Status)
	}
	var kind, msg *string
	var line *int
	if o.Error != nil {
		// Les messages d'erreur peuvent transporter des octets issus du
		// web ou d'un binaire : assainir avant la base (UTF-8 strict).
		cleaned := SanitizeError(o.Error)
		kind, msg = &cleaned.Kind, &cleaned.Message
		if o.Error.Line > 0 {
			line = &o.Error.Line
		}
	}
	res, err := s.DB.ExecContext(ctx, `
		UPDATE app.executions SET
			status = $2, error_kind = $3, error_message = $4, error_line = $5,
			return_value = $6, logs = $7, sandbox_in_bytes = $8, llm_out_bytes = $9,
			tool_call_count = $10, duration_ms = $11, finished_at = now()
		WHERE id = $1 AND status = 'running'`,
		o.ID, o.Status, kind, msg, line, toNullJSON(o.Returns), o.Logs,
		o.SandboxInBytes, o.LLMOutBytes, o.ToolCallCount, o.DurationMS)
	if err != nil {
		return fmt.Errorf("finish execution: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("finish execution %s: not in running state", o.ID)
	}
	return nil
}

// ToolCallAudit is one sandbox -> api tool call record.
type ToolCallAudit struct {
	ID          uuid.UUID       `db:"id" json:"id"`
	ExecutionID uuid.UUID       `db:"execution_id" json:"execution_id"`
	Seq         int             `db:"seq" json:"seq"`
	Server      string          `db:"server" json:"server"`
	ToolName    string          `db:"tool_name" json:"tool_name"`
	Arguments   json.RawMessage `db:"arguments" json:"arguments"`
	ResultBytes int             `db:"result_bytes" json:"result_bytes"`
	DurationMS  int             `db:"duration_ms" json:"duration_ms"`
	Status      string          `db:"status" json:"status"` // ok | error | denied | expired
	ApprovalID  *uuid.UUID      `db:"approval_id" json:"approval_id,omitempty"`
	CreatedAt   time.Time       `db:"created_at" json:"created_at"`
}

// toolCallCols returns nullable jsonb columns through coalesce (see
// messageCols).
const toolCallCols = `id, execution_id, seq, server, tool_name,
	coalesce(arguments, 'null') AS arguments, result_bytes,
	duration_ms, status, approval_id, created_at`

// CreateToolCall records a completed tool call (status ok, error, denied or
// expired).
func (s *Store) CreateToolCall(ctx context.Context, tc *ToolCallAudit) error {
	if tc.Status != "ok" && tc.Status != "error" && tc.Status != "denied" && tc.Status != "expired" {
		return fmt.Errorf("invalid tool call status %q", tc.Status)
	}
	err := s.DB.GetContext(ctx, tc,
		`INSERT INTO app.tool_calls (execution_id, seq, server, tool_name, arguments,
			result_bytes, duration_ms, status, approval_id)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		 RETURNING `+toolCallCols,
		tc.ExecutionID, tc.Seq, tc.Server, tc.ToolName, toNullJSON(tc.Arguments),
		tc.ResultBytes, tc.DurationMS, tc.Status, tc.ApprovalID)
	if err != nil {
		return fmt.Errorf("create tool call: %w", err)
	}
	return nil
}
