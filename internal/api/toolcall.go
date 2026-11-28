package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

// callbackRequest is the body posted by the sandbox service for every
// tools.* call made inside a running program.
type callbackRequest struct {
	ExecutionID string          `json:"execution_id"`
	Seq         int             `json:"seq"`
	Tool        string          `json:"tool"`
	Arguments   json.RawMessage `json:"arguments"`
}

type callbackErrorBody struct {
	Kind    string `json:"kind"`
	Message string `json:"message"`
}

type callbackResponse struct {
	OK     bool               `json:"ok"`
	Result json.RawMessage    `json:"result,omitempty"`
	Bytes  int                `json:"bytes,omitempty"`
	Error  *callbackErrorBody `json:"error,omitempty"`
}

// handleToolCallCallback answers POST /internal/tool-call: the sandbox's
// only door back into the api. Authenticated by the execution's one-shot
// token (Authorization: Bearer <token>). Write tools may block here for
// the whole approval TTL, hence the long per-request context and the
// absence of the generic request timeout middleware.
func (s *Server) handleToolCallCallback(c *gin.Context) {
	token := bearerToken(c.GetHeader("Authorization"))
	if token == "" {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "missing bearer token"})
		return
	}

	var req callbackRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": "invalid body: " + err.Error()})
		return
	}
	if req.Tool == "" || req.ExecutionID == "" {
		c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": "tool and execution_id are required"})
		return
	}

	// Approvals can block up to the TTL; leave margin for the MCP call.
	ctx, cancel := context.WithTimeout(c.Request.Context(), s.cfg.Approval.TTL+30*time.Second)
	defer cancel()

	result, cbErr := s.agent.DispatchCallback(ctx, token, req.ExecutionID, req.Tool, req.Seq, req.Arguments)
	if cbErr != nil {
		c.JSON(http.StatusOK, callbackResponse{OK: false, Error: &callbackErrorBody{
			Kind:    cbErr.Kind,
			Message: cbErr.Message,
		}})
		return
	}
	c.JSON(http.StatusOK, callbackResponse{OK: true, Result: result, Bytes: len(result)})
}

func bearerToken(header string) string {
	prefix := "Bearer "
	if len(header) > len(prefix) && strings.EqualFold(header[:len(prefix)], prefix) {
		return strings.TrimSpace(header[len(prefix):])
	}
	return ""
}
