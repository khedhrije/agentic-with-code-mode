package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// ToolCallRow is the JSON shape persisted for assistant tool calls
// (OpenAI-compatible nesting, ready to replay into the LLM history).
type ToolCallRow struct {
	ID       string           `json:"id"`
	Type     string           `json:"type"`
	Function ToolCallFunction `json:"function"`
}
type ToolCallFunction struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

// Message is one conversation entry (user, assistant or tool result).
type Message struct {
	ID               uuid.UUID       `db:"id" json:"id"`
	ConversationID   uuid.UUID       `db:"conversation_id" json:"conversation_id"`
	Role             string          `db:"role" json:"role"`
	Content          string          `db:"content" json:"content"`
	ToolCalls        json.RawMessage `db:"tool_calls" json:"tool_calls,omitempty"`
	ToolCallID       string          `db:"tool_call_id" json:"tool_call_id,omitempty"`
	PromptTokens     int             `db:"prompt_tokens" json:"prompt_tokens"`
	CompletionTokens int             `db:"completion_tokens" json:"completion_tokens"`
	CacheHitTokens   int             `db:"cache_hit_tokens" json:"cache_hit_tokens"`
	CacheMissTokens  int             `db:"cache_miss_tokens" json:"cache_miss_tokens"`
	CostUSD          float64         `db:"cost_usd" json:"cost_usd"`
	CreatedAt        time.Time       `db:"created_at" json:"created_at"`
}

// messageCols returns nullable columns through coalesce so they always
// scan into their Go types (NULL jsonb becomes the JSON literal null,
// NULL text becomes "").
const messageCols = `id, conversation_id, role, content,
	coalesce(tool_calls, 'null') AS tool_calls, coalesce(tool_call_id, '') AS tool_call_id,
	prompt_tokens, completion_tokens, cache_hit_tokens, cache_miss_tokens, cost_usd, created_at`

// CreateMessage inserts a message and returns it with id and timestamps.
func (s *Store) CreateMessage(ctx context.Context, m *Message) error {
	if m.Role != "user" && m.Role != "assistant" && m.Role != "tool" {
		return fmt.Errorf("invalid message role %q", m.Role)
	}
	err := s.DB.GetContext(ctx, m,
		`INSERT INTO app.messages (conversation_id, role, content, tool_calls, tool_call_id,
			prompt_tokens, completion_tokens, cache_hit_tokens, cache_miss_tokens, cost_usd)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		 RETURNING `+messageCols,
		m.ConversationID, m.Role, m.Content, toNullJSON(m.ToolCalls), m.ToolCallID,
		m.PromptTokens, m.CompletionTokens, m.CacheHitTokens, m.CacheMissTokens, m.CostUSD)
	if err != nil {
		return fmt.Errorf("create message: %w", err)
	}
	if _, err := s.DB.ExecContext(ctx,
		`UPDATE app.conversations SET updated_at = now() WHERE id = $1`, m.ConversationID); err != nil {
		return fmt.Errorf("touch conversation: %w", err)
	}
	return nil
}

// ListMessages returns one page of the conversation history, oldest first.
// Returns the items and the total count.
func (s *Store) ListMessages(ctx context.Context, conversationID uuid.UUID, limit, offset int) ([]Message, int, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	var total int
	if err := s.DB.GetContext(ctx, &total,
		"SELECT count(*) FROM app.messages WHERE conversation_id = $1", conversationID); err != nil {
		return nil, 0, fmt.Errorf("count messages: %w", err)
	}
	var out []Message
	err := s.DB.SelectContext(ctx, &out,
		`SELECT `+messageCols+` FROM app.messages
		 WHERE conversation_id = $1 ORDER BY created_at, id LIMIT $2 OFFSET $3`,
		conversationID, limit, offset)
	if err != nil {
		return nil, 0, fmt.Errorf("list messages: %w", err)
	}
	return out, total, nil
}

// toNullJSON keeps empty raw messages as SQL NULL.
func toNullJSON(b json.RawMessage) any {
	if len(b) == 0 {
		return nil
	}
	return []byte(b)
}

func isNoRows(err error) bool { return errors.Is(err, sql.ErrNoRows) }
