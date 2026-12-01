// Endpoints de consommation (page Profil).

package api

import (
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/codemode/codemode/internal/store"
)

// handleGetUsage returns the consumption aggregates: per service, per
// llm model, and the overall total. hours=0 means all history.
func (s *Server) handleGetUsage(c *gin.Context) {
	hours := 0
	if raw := c.Query("hours"); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil && v >= 0 {
			hours = v
		}
	}
	since := time.Unix(0, 0).UTC()
	if hours > 0 {
		since = time.Now().Add(-time.Duration(hours) * time.Hour)
	}

	totals, err := s.store.UsageSince(c.Request.Context(), since)
	if err != nil {
		internalError(c, s.log, err, "usage totals")
		return
	}
	byModel, err := s.store.UsageByModel(c.Request.Context(), since)
	if err != nil {
		internalError(c, s.log, err, "usage by model")
		return
	}
	total, err := s.store.UsageTotal(c.Request.Context(), since)
	if err != nil {
		internalError(c, s.log, err, "usage total")
		return
	}
	if totals == nil {
		totals = []store.UsageTotals{}
	}
	if byModel == nil {
		byModel = []store.UsageByModel{}
	}
	c.JSON(http.StatusOK, gin.H{
		"since":    since,
		"totals":   totals,
		"by_model": byModel,
		"total":    total,
	})
}
