package api

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/codemode/codemode/internal/store"
)

type createConversationReq struct {
	Title        *string   `json:"title"`
	Model        *string   `json:"model"`
	AllowedTools *[]string `json:"allowed_tools"`
}

func (s *Server) handleCreateConversation(c *gin.Context) {
	var req createConversationReq
	if err := c.ShouldBindJSON(&req); err != nil {
		badRequest(c, "invalid body: "+err.Error())
		return
	}

	title := "New conversation"
	if req.Title != nil && *req.Title != "" {
		title = trimTo(*req.Title, 200)
	}
	// Par défaut : le modèle actif de l'administration (repli config).
	model := s.cfg.LLM.Model
	if active, err := s.store.ActiveLLMModelID(c.Request.Context()); err == nil {
		if m, err := s.store.GetLLMModel(c.Request.Context(), active); err == nil {
			model = m.ModelID
		}
	}
	if req.Model != nil && *req.Model != "" {
		model = *req.Model
	}
	var allowed []string
	if req.AllowedTools != nil {
		allowed = *req.AllowedTools
	}

	conv, err := s.store.CreateConversation(c.Request.Context(), title, model, allowed)
	if err != nil {
		internalError(c, s.log, err, "create conversation")
		return
	}
	c.JSON(http.StatusCreated, conv)
}

func (s *Server) handleListConversations(c *gin.Context) {
	limit, offset := paginationParams(c, 20, 100)
	convs, total, err := s.store.ListConversations(c.Request.Context(), limit, offset)
	if err != nil {
		internalError(c, s.log, err, "list conversations")
		return
	}
	if convs == nil {
		convs = []store.Conversation{}
	}
	c.JSON(http.StatusOK, gin.H{
		"conversations": convs,
		"total":         total,
		"limit":         limit,
		"offset":        offset,
	})
}

func (s *Server) handleGetConversation(c *gin.Context) {
	id, ok := parseUUID(c, c.Param("id"))
	if !ok {
		return
	}
	conv, err := s.store.GetConversation(c.Request.Context(), id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "conversation not found"})
			return
		}
		internalError(c, s.log, err, "get conversation")
		return
	}
	cost, err := s.store.ConversationCost(c.Request.Context(), id)
	if err != nil {
		cost = 0 // coût indicatif : ne pas faire échouer le détail
	}
	c.JSON(http.StatusOK, gin.H{"conversation": conv, "cost_usd": cost})
}

// handlePatchConversation toggles the pinned state.
func (s *Server) handlePatchConversation(c *gin.Context) {
	id, ok := parseUUID(c, c.Param("id"))
	if !ok {
		return
	}
	var body struct {
		Pinned *bool `json:"pinned"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		badRequest(c, "invalid body: "+err.Error())
		return
	}
	if body.Pinned == nil {
		badRequest(c, "pinned is required")
		return
	}
	if err := s.store.SetConversationPinned(c.Request.Context(), id, *body.Pinned); err != nil {
		internalError(c, s.log, err, "pin conversation")
		return
	}
	c.JSON(http.StatusOK, gin.H{"id": id, "pinned": *body.Pinned})
}

func (s *Server) handleDeleteConversation(c *gin.Context) {
	id, ok := parseUUID(c, c.Param("id"))
	if !ok {
		return
	}
	if err := s.store.DeleteConversation(c.Request.Context(), id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "conversation not found"})
			return
		}
		internalError(c, s.log, err, "delete conversation")
		return
	}
	c.Status(http.StatusNoContent)
}

func parseUUID(c *gin.Context, raw string) (uuid.UUID, bool) {
	id, err := uuid.Parse(raw)
	if err != nil {
		badRequest(c, "invalid uuid")
		return uuid.Nil, false
	}
	return id, true
}

func badRequest(c *gin.Context, msg string) {
	c.JSON(http.StatusBadRequest, gin.H{"error": msg})
}

func trimTo(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

// paginationParams reads limit and offset from query params with defaults.
func paginationParams(c *gin.Context, defLimit, maxLimit int) (limit, offset int) {
	limit = defLimit
	if raw := c.Query("limit"); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil && v > 0 && v <= maxLimit {
			limit = v
		}
	}
	offset = 0
	if raw := c.Query("offset"); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil && v >= 0 {
			offset = v
		}
	}
	return limit, offset
}
