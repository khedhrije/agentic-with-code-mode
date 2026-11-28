package store

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// Approval is a human-validation request for a write tool call.
type Approval struct {
	ID             uuid.UUID       `db:"id" json:"id"`
	ConversationID uuid.UUID       `db:"conversation_id" json:"conversation_id"`
	ExecutionID    *uuid.UUID      `db:"execution_id" json:"execution_id,omitempty"`
	ToolName       string          `db:"tool_name" json:"tool_name"`
	Arguments      json.RawMessage `db:"arguments" json:"arguments"`
	Status         string          `db:"status" json:"status"`
	ExpiresAt      time.Time       `db:"expires_at" json:"expires_at"`
	DecidedAt      *time.Time      `db:"decided_at" json:"decided_at,omitempty"`
	CreatedAt      time.Time       `db:"created_at" json:"created_at"`
}

// approvalCols returns nullable jsonb columns through coalesce (see
// messageCols).
const approvalCols = `id, conversation_id, execution_id, tool_name,
	coalesce(arguments, 'null') AS arguments,
	status, expires_at, decided_at, created_at`

// CreateApproval inserts a pending approval.
func (s *Store) CreateApproval(ctx context.Context, a *Approval) error {
	err := s.DB.GetContext(ctx, a,
		`INSERT INTO app.approvals (conversation_id, execution_id, tool_name, arguments,
			status, expires_at)
		 VALUES ($1, $2, $3, $4, 'pending', $5)
		 RETURNING `+approvalCols,
		a.ConversationID, a.ExecutionID, a.ToolName, toNullJSON(a.Arguments), a.ExpiresAt)
	if err != nil {
		return fmt.Errorf("create approval: %w", err)
	}
	return nil
}

// GetApproval fetches one approval.
func (s *Store) GetApproval(ctx context.Context, id uuid.UUID) (*Approval, error) {
	var a Approval
	err := s.DB.GetContext(ctx, &a,
		`SELECT `+approvalCols+` FROM app.approvals WHERE id = $1`, id)
	if err != nil {
		return nil, wrapDB("get approval", err)
	}
	return &a, nil
}

// DecideApproval applies a decision (approve or deny) to a pending
// approval. Returns ErrNotFound when the approval no longer exists and
// ErrAlreadyDecided when it is not pending anymore.
var ErrAlreadyDecided = fmt.Errorf("approval already decided")

func (s *Store) DecideApproval(ctx context.Context, id uuid.UUID, decision string) (*Approval, error) {
	if decision != "approved" && decision != "denied" {
		return nil, fmt.Errorf("invalid decision %q: use approve or deny", decision)
	}
	var a Approval
	err := s.DB.GetContext(ctx, &a, `
		UPDATE app.approvals SET status = $2, decided_at = now()
		WHERE id = $1 AND status = 'pending'
		RETURNING `+approvalCols, id, decision)
	if err != nil {
		if isNoRows(err) {
			existing, gerr := s.GetApproval(ctx, id)
			if gerr != nil {
				return nil, wrapDB("decide approval", gerr)
			}
			return existing, ErrAlreadyDecided
		}
		return nil, fmt.Errorf("decide approval: %w", err)
	}
	return &a, nil
}

// SetApprovalStatus force-updates a status (expired, canceled).
func (s *Store) SetApprovalStatus(ctx context.Context, id uuid.UUID, status string) error {
	if status != "expired" && status != "canceled" {
		return fmt.Errorf("invalid approval status %q", status)
	}
	_, err := s.DB.ExecContext(ctx, `
		UPDATE app.approvals SET status = $2, decided_at = now()
		WHERE id = $1 AND status = 'pending'`, id, status)
	if err != nil {
		return fmt.Errorf("set approval status: %w", err)
	}
	return nil
}

// ExpirePendingApprovals flips overdue pending approvals to expired and
// returns their ids.
func (s *Store) ExpirePendingApprovals(ctx context.Context, now time.Time) ([]uuid.UUID, error) {
	var ids []uuid.UUID
	err := s.DB.SelectContext(ctx, &ids, `
		UPDATE app.approvals SET status = 'expired', decided_at = now()
		WHERE status = 'pending' AND expires_at < $1
		RETURNING id`, now)
	if err != nil {
		return nil, fmt.Errorf("expire approvals: %w", err)
	}
	return ids, nil
}

// CancelPendingApprovalsByConversation cancels every pending approval of a
// conversation (turn aborted). Returns the canceled ids.
func (s *Store) CancelPendingApprovalsByConversation(ctx context.Context, conversationID uuid.UUID) ([]uuid.UUID, error) {
	var ids []uuid.UUID
	err := s.DB.SelectContext(ctx, &ids, `
		UPDATE app.approvals SET status = 'canceled', decided_at = now()
		WHERE status = 'pending' AND conversation_id = $1
		RETURNING id`, conversationID)
	if err != nil {
		return nil, fmt.Errorf("cancel approvals: %w", err)
	}
	return ids, nil
}
