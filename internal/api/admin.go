// Administration des modèles IA. Les fournisseurs viennent du registre
// déclaré en code (config) : cette API ne fait que les exposer en
// lecture. Les clés API sont masquées dans les réponses.

package api

import (
	"net/http"
	"strings"

	"github.com/codemode/codemode/internal/store"
	"github.com/gin-gonic/gin"
)

// providerSummary is one code-declared provider, key masked.
type providerSummary struct {
	Name         string `json:"name"`
	BaseURL      string `json:"base_url"`
	APIKeyMasked string `json:"api_key_masked"`
}

type modelView struct {
	store.LLMModel
	IsActive bool `json:"is_active"`
}

// handleAdminLLM returns the provider registry (read-only, from code),
// the models and the active model id.
func (s *Server) handleAdminLLM(c *gin.Context) {
	models, err := s.store.ListLLMModels(c.Request.Context())
	if err != nil {
		internalError(c, s.log, err, "admin llm models")
		return
	}
	active, err := s.store.ActiveLLMModelID(c.Request.Context())
	if err != nil {
		internalError(c, s.log, err, "admin llm active")
		return
	}

	providers := make([]providerSummary, 0, len(s.cfg.LLM.Providers))
	for _, p := range s.cfg.LLM.Providers {
		providers = append(providers, providerSummary{
			Name: p.Name, BaseURL: p.BaseURL, APIKeyMasked: maskKey(p.APIKey),
		})
	}
	outModels := make([]modelView, 0, len(models))
	for _, m := range models {
		outModels = append(outModels, modelView{LLMModel: m, IsActive: m.ID == active})
	}

	c.JSON(http.StatusOK, gin.H{
		"providers":    providers,
		"models":       outModels,
		"active_model": active,
	})
}

// handleListLLMModels is the chat-side selector feed: enabled models
// and the active model.
func (s *Server) handleListLLMModels(c *gin.Context) {
	models, err := s.store.ListLLMModels(c.Request.Context())
	if err != nil {
		internalError(c, s.log, err, "llm models")
		return
	}
	active, err := s.store.ActiveLLMModelID(c.Request.Context())
	if err != nil {
		internalError(c, s.log, err, "llm models active")
		return
	}
	enabled := make([]modelView, 0, len(models))
	for _, m := range models {
		if m.Enabled {
			enabled = append(enabled, modelView{LLMModel: m, IsActive: m.ID == active})
		}
	}
	c.JSON(http.StatusOK, gin.H{"models": enabled, "active_model": active})
}

// modelBody uses pointers so absent fields keep their stored value
// (PATCH semantics). Prices are USD per 1M tokens, off-peak base.
type modelBody struct {
	Provider       string   `json:"provider"`
	ModelID        string   `json:"model_id"`
	Label          *string  `json:"label"`
	MaxTokens      *int     `json:"max_tokens"`
	Enabled        *bool    `json:"enabled"`
	PriceInputHit  *float64 `json:"price_input_hit"`
	PriceInputMiss *float64 `json:"price_input_miss"`
	PriceOutput    *float64 `json:"price_output"`
	PeakMultiplier *float64 `json:"peak_multiplier"`
}

func nonNeg(f *float64) *float64 {
	if f == nil || *f < 0 {
		return nil
	}
	return f
}

// validProvider checks the provider name against the code registry.
func (s *Server) validProvider(name string) bool {
	for _, p := range s.cfg.LLM.Providers {
		if p.Name == name {
			return true
		}
	}
	return false
}

func (s *Server) handleCreateModel(c *gin.Context) {
	var body modelBody
	if err := c.ShouldBindJSON(&body); err != nil {
		badRequest(c, "invalid body: "+err.Error())
		return
	}
	body.Provider = strings.TrimSpace(body.Provider)
	body.ModelID = strings.TrimSpace(body.ModelID)
	if !s.validProvider(body.Provider) {
		badRequest(c, "provider inconnu : les fournisseurs sont déclarés en code")
		return
	}
	if body.ModelID == "" {
		badRequest(c, "model_id is required")
		return
	}
	maxTokens := 8192
	if body.MaxTokens != nil && *body.MaxTokens > 0 {
		maxTokens = *body.MaxTokens
	}
	label := ""
	if body.Label != nil {
		label = strings.TrimSpace(*body.Label)
	}
	m := &store.LLMModel{
		Provider: body.Provider, ModelID: body.ModelID,
		Label: label, Enabled: true, MaxTokens: maxTokens,
		PriceInputHit: 0, PriceInputMiss: 0, PriceOutput: 0, PeakMultiplier: 2,
	}
	if v := nonNeg(body.PriceInputHit); v != nil {
		m.PriceInputHit = *v
	}
	if v := nonNeg(body.PriceInputMiss); v != nil {
		m.PriceInputMiss = *v
	}
	if v := nonNeg(body.PriceOutput); v != nil {
		m.PriceOutput = *v
	}
	if v := nonNeg(body.PeakMultiplier); v != nil && *v >= 1 {
		m.PeakMultiplier = *v
	}
	if err := s.store.CreateLLMModel(c.Request.Context(), m); err != nil {
		internalError(c, s.log, err, "create model")
		return
	}
	c.JSON(http.StatusCreated, gin.H{"model": m})
}

func (s *Server) handleUpdateModel(c *gin.Context) {
	id, ok := parseUUID(c, c.Param("id"))
	if !ok {
		return
	}
	var body modelBody
	if err := c.ShouldBindJSON(&body); err != nil {
		badRequest(c, "invalid body: "+err.Error())
		return
	}
	// Le modèle par défaut ne peut pas être désactivé : il doit rester
	// disponible pour le chat sans sélection.
	if body.Enabled != nil && !*body.Enabled {
		active, err := s.store.ActiveLLMModelID(c.Request.Context())
		if err == nil && active == id {
			badRequest(c, "le modèle par défaut ne peut pas être désactivé ; définissez d'abord un autre modèle par défaut")
			return
		}
	}
	m, err := s.store.UpdateLLMModel(c.Request.Context(), id, store.ModelPatch{
		Label:          body.Label,
		Enabled:        body.Enabled,
		MaxTokens:      body.MaxTokens,
		PriceInputHit:  nonNeg(body.PriceInputHit),
		PriceInputMiss: nonNeg(body.PriceInputMiss),
		PriceOutput:    nonNeg(body.PriceOutput),
		PeakMultiplier: nonNeg(body.PeakMultiplier),
	})
	if err != nil {
		internalError(c, s.log, err, "update model")
		return
	}
	c.JSON(http.StatusOK, gin.H{"model": m})
}

func (s *Server) handleDeleteModel(c *gin.Context) {
	id, ok := parseUUID(c, c.Param("id"))
	if !ok {
		return
	}
	if err := s.store.DeleteLLMModel(c.Request.Context(), id); err != nil {
		internalError(c, s.log, err, "delete model")
		return
	}
	c.JSON(http.StatusOK, gin.H{"deleted": true})
}

func (s *Server) handleActivateModel(c *gin.Context) {
	id, ok := parseUUID(c, c.Param("id"))
	if !ok {
		return
	}
	m, err := s.store.GetLLMModel(c.Request.Context(), id)
	if err != nil {
		internalError(c, s.log, err, "activate model")
		return
	}
	if !m.Enabled {
		badRequest(c, "cannot activate a disabled model")
		return
	}
	if err := s.store.SetActiveLLMModel(c.Request.Context(), id); err != nil {
		internalError(c, s.log, err, "activate model")
		return
	}
	c.JSON(http.StatusOK, gin.H{"active_model": id})
}

// maskKey returns a display-safe version of an API key.
func maskKey(key string) string {
	if key == "" {
		return ""
	}
	if len(key) <= 8 {
		return "••••"
	}
	return key[:4] + "…" + key[len(key)-4:]
}
