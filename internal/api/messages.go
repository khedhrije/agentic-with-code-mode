package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/codemode/codemode/internal/agent"
	"github.com/codemode/codemode/internal/llm"
	"github.com/codemode/codemode/internal/store"
)

type postMessageReq struct {
	Content string `json:"content" binding:"required"`
	// ModelID is the model picked in the chat selector; empty means
	// the active model from the administration.
	ModelID string `json:"model_id"`
}

// sseEmitter turns agent turn events into SSE frames on the response.
// It is invoked from the turn goroutine AND from sandbox callback
// goroutines (tool_call events for parallel Promise.all calls), so writes
// are serialized by a mutex: net/http ResponseWriters are not safe for
// concurrent use, and interleaved frames corrupt the chunked stream.
type sseEmitter struct {
	c  *gin.Context
	mu sync.Mutex
}

// Emit writes one SSE event and flushes it to the client.
func (e *sseEmitter) Emit(ctx context.Context, event string, payload any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("marshal event %s: %w", event, err)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if _, err := fmt.Fprintf(e.c.Writer, "event: %s\ndata: %s\n\n", event, data); err != nil {
		return err
	}
	e.c.Writer.Flush()
	return nil
}

// handleMessageTurn streams one agent turn as SSE. It is mounted OUTSIDE
// the 30 s request-timeout group: a turn may last minutes (approvals,
// long-running code) and is bounded by the request context instead.
func (s *Server) handleMessageTurn(c *gin.Context) {
	id, ok := parseUUID(c, c.Param("id"))
	if !ok {
		return
	}

	var req postMessageReq
	if err := c.ShouldBindJSON(&req); err != nil {
		badRequest(c, "invalid body: "+err.Error())
		return
	}

	// One turn at a time per conversation: a second concurrent turn would
	// interleave history reads and message writes.
	if _, loaded := s.turns.LoadOrStore(id, struct{}{}); loaded {
		c.JSON(http.StatusConflict, gin.H{"error": "a turn is already running for this conversation"})
		return
	}
	defer s.turns.Delete(id)

	ctx, cancel := context.WithCancel(c.Request.Context())
	defer cancel()

	// Modèle sélectionné côté chat : validé (activé) puis porté par le
	// contexte jusqu'au client LLM dynamique. Invalide → erreur nette.
	// La conversation est estampillée avec le modèle réellement utilisé.
	if req.ModelID != "" {
		modelUUID, err := uuid.Parse(req.ModelID)
		if err != nil {
			badRequest(c, "model_id must be a uuid")
			return
		}
		if _, err := s.store.ResolveLLMModel(ctx, modelUUID); err != nil {
			badRequest(c, "model inconnu ou désactivé")
			return
		}
		ctx = llm.WithModel(ctx, req.ModelID)
		if m, err := s.store.ResolveLLMModel(ctx, modelUUID); err == nil {
			_ = s.store.UpdateConversationModel(ctx, id, m.ModelID)
		}
	} else if active, err := s.store.ActiveLLMModelID(ctx); err == nil {
		if m, err := s.store.ResolveLLMModel(ctx, active); err == nil {
			_ = s.store.UpdateConversationModel(ctx, id, m.ModelID)
		}
	}

	conv, err := s.store.GetConversation(ctx, id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "conversation not found"})
			return
		}
		internalError(c, s.log, err, "get conversation")
		return
	}

	c.Writer.Header().Set("Content-Type", "text/event-stream")
	c.Writer.Header().Set("Cache-Control", "no-cache")
	c.Writer.Header().Set("Connection", "keep-alive")
	c.Writer.Header().Set("X-Accel-Buffering", "no")
	c.Writer.WriteHeader(http.StatusOK)
	c.Writer.Flush()

	emit := &sseEmitter{c: c}
	err = s.agent.Run(ctx, conv, req.Content, emit)

	// On abort (client disconnected or turn canceled), release any
	// approval still pending for this conversation.
	if ctx.Err() != nil {
		if n, cerr := s.approvals.CancelPending(context.Background(), conv.ID); cerr != nil {
			s.log.Warn().Err(cerr).Msg("cancel pending approvals failed")
		} else if n > 0 {
			s.log.Info().Int("canceled", n).Msg("pending approvals canceled after turn abort")
		}
	}
	if err != nil {
		if ctx.Err() != nil {
			s.log.Info().Msg("turn aborted: client disconnected")
			return
		}
		s.log.Error().Err(err).Str("request_id", requestIDFrom(c)).Msg("agent turn failed")
		_ = emit.Emit(context.Background(), agent.EventError, agent.ErrorEvent{Message: "turn failed: " + err.Error()})
	}
}

// handleListMessages returns one page of the conversation history.
// The frontend loads older messages by scrolling up.
func (s *Server) handleListMessages(c *gin.Context) {
	id, ok := parseUUID(c, c.Param("id"))
	if !ok {
		return
	}
	limit, offset := paginationParams(c, 50, 200)
	msgs, total, err := s.store.ListMessages(c.Request.Context(), id, limit, offset)
	if err != nil {
		internalError(c, s.log, err, "list messages")
		return
	}
	if msgs == nil {
		msgs = []store.Message{}
	}
	c.JSON(http.StatusOK, gin.H{
		"messages": msgs,
		"total":    total,
		"limit":    limit,
		"offset":   offset,
	})
}
