// Package approval implements the human-validation gate for write tools:
// a write tool call suspends the sandbox program until the user approves
// or refuses (or the request expires).
package approval

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog"

	"github.com/codemode/codemode/internal/store"
)

// Service creates approvals and blocks on their decision. Waiting is
// implemented by polling the store (300 ms) so decisions survive process
// restarts and need no in-memory channel bookkeeping.
type Service struct {
	st  *store.Store
	ttl time.Duration
	log zerolog.Logger
}

// New builds the approval service.
func New(st *store.Store, ttl time.Duration, log zerolog.Logger) *Service {
	return &Service{st: st, ttl: ttl, log: log}
}

// Decision outcomes.
const (
	OutcomeApproved = "approved"
	OutcomeDenied   = "denied"
	OutcomeExpired  = "expired"
	OutcomeCanceled = "canceled"
)

// Create registers a pending approval for a write tool call.
func (s *Service) Create(ctx context.Context, conversationID, executionID uuid.UUID, tool string, args []byte) (*store.Approval, error) {
	a := &store.Approval{
		ConversationID: conversationID,
		ExecutionID:    &executionID,
		ToolName:       tool,
		Arguments:      args,
		ExpiresAt:      time.Now().Add(s.ttl),
	}
	if err := s.st.CreateApproval(ctx, a); err != nil {
		return nil, err
	}
	return a, nil
}

// Wait blocks until the approval is decided, expires, or ctx is done.
func (s *Service) Wait(ctx context.Context, id uuid.UUID) (string, error) {
	ticker := time.NewTicker(300 * time.Millisecond)
	defer ticker.Stop()
	for {
		a, err := s.st.GetApproval(ctx, id)
		if err != nil {
			return "", fmt.Errorf("approval wait: %w", err)
		}
		if a.Status != "pending" {
			return a.Status, nil
		}
		if time.Now().After(a.ExpiresAt) {
			if err := s.st.SetApprovalStatus(ctx, id, "expired"); err != nil {
				return "", err
			}
			return OutcomeExpired, nil
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-ticker.C:
		}
	}
}

// Decide records the human decision (approve or deny).
func (s *Service) Decide(ctx context.Context, id uuid.UUID, approve bool) (*store.Approval, error) {
	decision := "denied"
	if approve {
		decision = "approved"
	}
	a, err := s.st.DecideApproval(ctx, id, decision)
	if err != nil {
		return nil, err
	}
	s.log.Info().Str("approval_id", id.String()).Str("decision", decision).Msg("approval decided")
	return a, nil
}

// CancelPending cancels every pending approval of a conversation and
// returns how many were canceled (called when a turn aborts).
func (s *Service) CancelPending(ctx context.Context, conversationID uuid.UUID) (int, error) {
	ids, err := s.st.CancelPendingApprovalsByConversation(ctx, conversationID)
	if err != nil {
		return 0, err
	}
	return len(ids), nil
}

// Sweep expires overdue pending approvals; run periodically.
func (s *Service) Sweep(ctx context.Context) (int, error) {
	ids, err := s.st.ExpirePendingApprovals(ctx, time.Now())
	if err != nil {
		return 0, err
	}
	return len(ids), nil
}

// IsAlreadyDecided reports whether a Decide call hit a non-pending
// approval.
func IsAlreadyDecided(err error) bool { return errors.Is(err, store.ErrAlreadyDecided) }
