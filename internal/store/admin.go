// Administration des modèles IA. Les fournisseurs sont déclarés en code
// (registre de config) ; ici on gère les modèles rattachés à un
// fournisseur par son nom, et le pointeur de modèle actif.

package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"database/sql"

	"github.com/google/uuid"
)

// LLMModel is one model of a code-declared provider. Prices are USD
// per 1M tokens, off-peak base; the peak multiplier is applied during
// peak windows.
type LLMModel struct {
	ID             uuid.UUID `db:"id" json:"id"`
	Provider       string    `db:"provider" json:"provider"`
	ModelID        string    `db:"model_id" json:"model_id"`
	Label          string    `db:"label" json:"label"`
	Enabled        bool      `db:"enabled" json:"enabled"`
	MaxTokens      int       `db:"max_tokens" json:"max_tokens"`
	PriceInputHit  float64   `db:"price_input_hit" json:"price_input_hit"`
	PriceInputMiss float64   `db:"price_input_miss" json:"price_input_miss"`
	PriceOutput    float64   `db:"price_output" json:"price_output"`
	PeakMultiplier float64   `db:"peak_multiplier" json:"peak_multiplier"`
	CreatedAt      time.Time `db:"created_at" json:"created_at"`
}

const modelCols = `id, provider, model_id, label, enabled, max_tokens,
	price_input_hit, price_input_miss, price_output, peak_multiplier, created_at`

// ListLLMModels returns all models, grouped read order (provider, name).
func (s *Store) ListLLMModels(ctx context.Context) ([]LLMModel, error) {
	var out []LLMModel
	err := s.DB.SelectContext(ctx, &out,
		`SELECT `+modelCols+` FROM app.llm_models ORDER BY provider, model_id`)
	if err != nil {
		return nil, wrapDB("list llm models", err)
	}
	return out, nil
}

// CreateLLMModel inserts a model under a provider name.
func (s *Store) CreateLLMModel(ctx context.Context, m *LLMModel) error {
	err := s.DB.GetContext(ctx, m,
		`INSERT INTO app.llm_models (provider, model_id, label, enabled, max_tokens,
		   price_input_hit, price_input_miss, price_output, peak_multiplier)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9) RETURNING `+modelCols,
		m.Provider, m.ModelID, m.Label, m.Enabled, m.MaxTokens,
		m.PriceInputHit, m.PriceInputMiss, m.PriceOutput, m.PeakMultiplier)
	if err != nil {
		return wrapDB("create llm model", err)
	}
	return nil
}

// UpdateLLMModel patches a model (label, enabled, max_tokens).
// ModelPatch patches the editable fields of a model. Nil keeps the
// stored value.
type ModelPatch struct {
	Label          *string
	Enabled        *bool
	MaxTokens      *int
	PriceInputHit  *float64
	PriceInputMiss *float64
	PriceOutput    *float64
	PeakMultiplier *float64
}

func (s *Store) UpdateLLMModel(ctx context.Context, id uuid.UUID, p ModelPatch) (*LLMModel, error) {
	var m LLMModel
	err := s.DB.GetContext(ctx, &m,
		`UPDATE app.llm_models SET
		   label = COALESCE($2, label),
		   enabled = COALESCE($3, enabled),
		   max_tokens = COALESCE($4, max_tokens),
		   price_input_hit = COALESCE($5, price_input_hit),
		   price_input_miss = COALESCE($6, price_input_miss),
		   price_output = COALESCE($7, price_output),
		   peak_multiplier = COALESCE($8, peak_multiplier)
		 WHERE id = $1 RETURNING `+modelCols,
		id, p.Label, p.Enabled, p.MaxTokens,
		p.PriceInputHit, p.PriceInputMiss, p.PriceOutput, p.PeakMultiplier)
	if err != nil {
		return nil, wrapDB("update llm model", err)
	}
	return &m, nil
}

// DeleteLLMModel removes a model. Clears the active pointer when needed
// (ON DELETE SET NULL on the settings row).
func (s *Store) DeleteLLMModel(ctx context.Context, id uuid.UUID) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM app.llm_models WHERE id = $1`, id)
	if err != nil {
		return wrapDB("delete llm model", err)
	}
	return nil
}

// SetActiveLLMModel points the unique settings row at a model.
func (s *Store) SetActiveLLMModel(ctx context.Context, id uuid.UUID) error {
	_, err := s.DB.ExecContext(ctx,
		`INSERT INTO app.llm_settings (id, active_model, updated_at)
		 VALUES (1, $1, now())
		 ON CONFLICT (id) DO UPDATE SET active_model = $1, updated_at = now()`,
		id)
	if err != nil {
		return wrapDB("set active llm model", err)
	}
	return nil
}

// ActiveLLMModelID returns the active model id, or the zero uuid when
// none is set.
func (s *Store) ActiveLLMModelID(ctx context.Context) (uuid.UUID, error) {
	var id uuid.NullUUID
	err := s.DB.GetContext(ctx, &id,
		`SELECT active_model FROM app.llm_settings WHERE id = 1`)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return uuid.UUID{}, nil
		}
		return uuid.UUID{}, wrapDB("active llm model id", err)
	}
	return id.UUID, nil
}

// GetLLMModel returns one model by id.
func (s *Store) GetLLMModel(ctx context.Context, id uuid.UUID) (*LLMModel, error) {
	var m LLMModel
	err := s.DB.GetContext(ctx, &m,
		`SELECT `+modelCols+` FROM app.llm_models WHERE id = $1`, id)
	if err != nil {
		return nil, wrapDB("get llm model", err)
	}
	return &m, nil
}

// ResolveLLMModel returns the model to use: the requested id when
// provided and enabled, else the active model. sql.ErrNoRows when
// nothing usable is found.
func (s *Store) ResolveLLMModel(ctx context.Context, requested uuid.UUID) (*LLMModel, error) {
	var zero uuid.UUID
	if requested != zero {
		var m LLMModel
		err := s.DB.GetContext(ctx, &m,
			`SELECT `+modelCols+` FROM app.llm_models WHERE id = $1 AND enabled`, requested)
		if err != nil {
			return nil, fmt.Errorf("resolve llm model: %w", err)
		}
		return &m, nil
	}
	var m LLMModel
	err := s.DB.GetContext(ctx, &m,
		`SELECT m.id, m.provider, m.model_id, m.label, m.enabled, m.max_tokens,
		        m.price_input_hit, m.price_input_miss, m.price_output, m.peak_multiplier, m.created_at
		 FROM app.llm_settings s
		 JOIN app.llm_models m ON m.id = s.active_model AND m.enabled
		 WHERE s.id = 1`)
	if err != nil {
		return nil, fmt.Errorf("resolve llm model: %w", err)
	}
	return &m, nil
}
