package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/codemode/codemode/internal/approval"
	"github.com/codemode/codemode/internal/store"
)

type decideApprovalReq struct {
	Decision string `json:"decision" binding:"required"`
}

// handleDecideApproval answers POST /api/approvals/:id with
// {"decision":"approve"|"deny"}. It unblocks the sandbox program waiting
// on the approval gate.
func (s *Server) handleDecideApproval(c *gin.Context) {
	id, ok := parseUUID(c, c.Param("id"))
	if !ok {
		return
	}
	var req decideApprovalReq
	if err := c.ShouldBindJSON(&req); err != nil {
		badRequest(c, "invalid body: "+err.Error())
		return
	}
	approve := false
	switch strings.ToLower(req.Decision) {
	case "approve", "approved", "yes":
		approve = true
	case "deny", "denied", "no":
	default:
		badRequest(c, "decision must be approve or deny")
		return
	}

	_, err := s.approvals.Decide(c.Request.Context(), id, approve)
	switch {
	case err == nil:
		c.Status(http.StatusNoContent)
	case approval.IsAlreadyDecided(err):
		c.JSON(http.StatusConflict, gin.H{"error": "approval already decided or expired"})
	case errors.Is(err, store.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "approval not found"})
	default:
		internalError(c, s.log, err, "decide approval")
	}
}
