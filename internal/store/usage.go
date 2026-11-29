// Registre de consommation : quantités et coûts de chaque service
// metered, avec les agrégations de restitution.

package store

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// UsageKind identifies the metered service.
const (
	UsageLLM       = "llm"
	UsageWebSearch = "web_search"
	UsageWebFetch  = "web_fetch"
	UsageTTS       = "tts"
	UsageASR       = "asr"
)

// UsageEvent is one metered consumption.
type UsageEvent struct {
	Kind           string     `db:"kind" json:"kind"`
	ConversationID *uuid.UUID `db:"conversation_id" json:"conversation_id"`
	Model          string     `db:"model" json:"model"`
	Quantity       float64    `db:"quantity" json:"quantity"`
	Unit           string     `db:"unit" json:"unit"`
	CostUSD        float64    `db:"cost_usd" json:"cost_usd"`
}

// RecordUsage appends one consumption event. Failures are the caller's
// to log, never to fail a turn for.
func (s *Store) RecordUsage(ctx context.Context, e *UsageEvent) error {
	_, err := s.DB.ExecContext(ctx,
		`INSERT INTO app.usage_events (kind, conversation_id, model, quantity, unit, cost_usd)
		 VALUES ($1, $2, $3, $4, $5, $6)`,
		e.Kind, e.ConversationID, e.Model, e.Quantity, e.Unit, e.CostUSD)
	if err != nil {
		return wrapDB("record usage", err)
	}
	return nil
}

// UsageTotals aggregates consumption per kind over a period.
type UsageTotals struct {
	Kind     string  `db:"kind" json:"kind"`
	Quantity float64 `db:"quantity" json:"quantity"`
	Unit     string  `db:"unit" json:"unit"`
	CostUSD  float64 `db:"cost_usd" json:"cost_usd"`
	Events   int64   `db:"events" json:"events"`
}

// UsageSince returns per-kind totals since the given time (zero time =
// all history).
func (s *Store) UsageSince(ctx context.Context, since time.Time) ([]UsageTotals, error) {
	var out []UsageTotals
	err := s.DB.SelectContext(ctx, &out,
		`SELECT kind, sum(quantity) AS quantity, max(unit) AS unit,
		        sum(cost_usd) AS cost_usd, count(*) AS events
		 FROM app.usage_events
		 WHERE ($1::timestamptz = '1970-01-01' OR created_at >= $1)
		 GROUP BY kind ORDER BY sum(cost_usd) DESC`, since)
	if err != nil {
		return nil, wrapDB("usage since", err)
	}
	return out, nil
}

// UsageByModel aggregates the llm consumption per model since a time.
type UsageByModel struct {
	Model    string  `db:"model" json:"model"`
	Quantity float64 `db:"quantity" json:"quantity"`
	CostUSD  float64 `db:"cost_usd" json:"cost_usd"`
}

func (s *Store) UsageByModel(ctx context.Context, since time.Time) ([]UsageByModel, error) {
	var out []UsageByModel
	err := s.DB.SelectContext(ctx, &out,
		`SELECT model, sum(quantity) AS quantity, sum(cost_usd) AS cost_usd
		 FROM app.usage_events
		 WHERE kind = 'llm'
		   AND ($1::timestamptz = '1970-01-01' OR created_at >= $1)
		 GROUP BY model ORDER BY sum(cost_usd) DESC`, since)
	if err != nil {
		return nil, wrapDB("usage by model", err)
	}
	return out, nil
}

// UsageTotal is the overall cost since a time.
func (s *Store) UsageTotal(ctx context.Context, since time.Time) (float64, error) {
	var total float64
	err := s.DB.GetContext(ctx, &total,
		`SELECT coalesce(sum(cost_usd), 0) FROM app.usage_events
		 WHERE ($1::timestamptz = '1970-01-01' OR created_at >= $1)`, since)
	if err != nil {
		return 0, wrapDB("usage total", err)
	}
	return total, nil
}

// ConversationCost returns the accumulated consumption of a
// conversation, all metered services included.
func (s *Store) ConversationCost(ctx context.Context, id uuid.UUID) (float64, error) {
	var total float64
	err := s.DB.GetContext(ctx, &total,
		`SELECT coalesce(sum(cost_usd), 0) FROM app.usage_events
		 WHERE conversation_id = $1`, id)
	if err != nil {
		return 0, wrapDB("conversation cost", err)
	}
	return total, nil
}
