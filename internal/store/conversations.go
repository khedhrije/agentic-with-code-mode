package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// ErrNotFound is returned when a row does not exist.
var ErrNotFound = errors.New("not found")

// Conversation is a chat thread. AllowedTools is nil for "all catalog
// tools" and an empty non-nil list for "none".
type Conversation struct {
	ID           uuid.UUID  `db:"id" json:"id"`
	Title        string     `db:"title" json:"title"`
	Model        string     `db:"model" json:"model"`
	AllowedTools StringList `db:"allowed_tools" json:"allowed_tools"`
	CreatedAt    time.Time  `db:"created_at" json:"created_at"`
	UpdatedAt    time.Time  `db:"updated_at" json:"updated_at"`
}

const conversationCols = "id, title, model, allowed_tools, created_at, updated_at"

// CreateConversation inserts a new conversation and returns it.
func (s *Store) CreateConversation(ctx context.Context, title, model string, allowed []string) (*Conversation, error) {
	var c Conversation
	err := s.DB.GetContext(ctx, &c,
		`INSERT INTO app.conversations (title, model, allowed_tools)
		 VALUES ($1, $2, $3)
		 RETURNING `+conversationCols,
		title, model, StringList(allowed))
	if err != nil {
		return nil, wrapDB("create conversation", err)
	}
	return &c, nil
}

// ListConversations returns a page of conversations, most recently active
// first. Returns the items and the total count for pagination metadata.
func (s *Store) ListConversations(ctx context.Context, limit, offset int) ([]Conversation, int, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	if offset < 0 {
		offset = 0
	}
	var total int
	if err := s.DB.GetContext(ctx, &total, "SELECT count(*) FROM app.conversations"); err != nil {
		return nil, 0, wrapDB("count conversations", err)
	}
	var cs []Conversation
	err := s.DB.SelectContext(ctx, &cs,
		`SELECT `+conversationCols+` FROM app.conversations
		 ORDER BY updated_at DESC LIMIT $1 OFFSET $2`, limit, offset)
	if err != nil {
		return nil, 0, wrapDB("list conversations", err)
	}
	return cs, total, nil
}

// GetConversation fetches one conversation.
func (s *Store) GetConversation(ctx context.Context, id uuid.UUID) (*Conversation, error) {
	var c Conversation
	err := s.DB.GetContext(ctx, &c,
		`SELECT `+conversationCols+` FROM app.conversations WHERE id = $1`, id)
	if err != nil {
		return nil, wrapDB("get conversation", err)
	}
	return &c, nil
}

// DeleteConversation removes a conversation and its messages (cascade).
func (s *Store) DeleteConversation(ctx context.Context, id uuid.UUID) error {
	res, err := s.DB.ExecContext(ctx,
		`DELETE FROM app.conversations WHERE id = $1`, id)
	if err != nil {
		return wrapDB("delete conversation", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func wrapDB(op string, err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("%s: %w", op, ErrNotFound)
	}
	return fmt.Errorf("%s: %w", op, err)
}

// UpdateConversationModel stamps the model actually used by the latest
// turn, so the header badge reflects reality instead of the value
// recorded at creation.
func (s *Store) UpdateConversationModel(ctx context.Context, id uuid.UUID, model string) error {
	_, err := s.DB.ExecContext(ctx,
		`UPDATE app.conversations SET model = $1 WHERE id = $2`, model, id)
	if err != nil {
		return wrapDB("update conversation model", err)
	}
	return nil
}

// ConversationCost returns the accumulated LLM cost of a conversation
// (sum over assistant messages).
func (s *Store) ConversationCost(ctx context.Context, id uuid.UUID) (float64, error) {
	var cost float64
	err := s.DB.GetContext(ctx, &cost,
		`SELECT coalesce(sum(cost_usd), 0) FROM app.messages
		 WHERE conversation_id = $1 AND role = 'assistant'`, id)
	if err != nil {
		return 0, wrapDB("conversation cost", err)
	}
	return cost, nil
}
