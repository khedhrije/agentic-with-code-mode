package api

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/codemode/codemode/internal/catalog"
)

const (
	toolsDefaultLimit = 100
	toolsMaxLimit     = 500
	describeMaxNames  = 25
)

// toolView is one entry of GET /api/tools.
type toolView struct {
	Name        string `json:"name"`
	Server      string `json:"server"`
	Tool        string `json:"tool"`
	Title       string `json:"title"`
	Description string `json:"description"`
	ReadOnly    bool   `json:"read_only"`
}

// handleListTools answers GET /api/tools: the whole catalog without q,
// search results with q.
func (s *Server) handleListTools(c *gin.Context) {
	limit := toolsDefaultLimit
	if raw := c.Query("limit"); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v < 1 {
			badRequest(c, "limit must be a positive integer")
			return
		}
		if v > toolsMaxLimit {
			v = toolsMaxLimit
		}
		limit = v
	}

	params := c.Request.URL.Query()
	if !params.Has("q") {
		s.listAllTools(c, limit)
		return
	}
	query := strings.TrimSpace(params.Get("q"))
	if query == "" {
		badRequest(c, "q must not be empty")
		return
	}

	hits, err := s.cat.Search(c.Request.Context(), query, limit)
	if err != nil {
		internalError(c, s.log, err, "search tools")
		return
	}
	views := make([]toolView, 0, len(hits))
	for _, h := range hits {
		views = append(views, s.toolView(h))
	}
	c.JSON(http.StatusOK, gin.H{"tools": views})
}

// listAllTools answers the unfiltered tool list.
func (s *Server) listAllTools(c *gin.Context, limit int) {
	entries := s.cat.Entries()
	if len(entries) > limit {
		entries = entries[:limit]
	}
	views := make([]toolView, 0, len(entries))
	for _, e := range entries {
		views = append(views, toolView{
			Name:        e.JSName,
			Server:      e.Server,
			Tool:        e.Tool,
			Title:       e.Title,
			Description: e.Description,
			ReadOnly:    e.ReadOnly,
		})
	}
	c.JSON(http.StatusOK, gin.H{"tools": views})
}

// toolView resolves a search hit into a full tool view.
func (s *Server) toolView(h catalog.Hit) toolView {
	if e, ok := s.cat.Lookup(h.Name); ok {
		return toolView{
			Name:        e.JSName,
			Server:      e.Server,
			Tool:        e.Tool,
			Title:       e.Title,
			Description: e.Description,
			ReadOnly:    e.ReadOnly,
		}
	}
	return toolView{
		Name:        h.Name,
		Server:      h.Server,
		Tool:        h.Tool,
		Description: h.Summary,
	}
}

// handleDescribeTools answers GET /api/tools/describe?names=a,b with the
// TypeScript declarations of the requested tools.
func (s *Server) handleDescribeTools(c *gin.Context) {
	var names []string
	for _, n := range strings.Split(c.Query("names"), ",") {
		if n = strings.TrimSpace(n); n != "" {
			names = append(names, n)
		}
	}
	if len(names) == 0 {
		badRequest(c, "names is required")
		return
	}
	if len(names) > describeMaxNames {
		badRequest(c, fmt.Sprintf("at most %d names per request", describeMaxNames))
		return
	}

	entries, missing := s.cat.Resolve(names)
	if len(missing) > 0 {
		badRequest(c, fmt.Sprintf("unknown tools: %s — call search_tools first",
			strings.Join(missing, ", ")))
		return
	}
	resolved := make([]string, 0, len(entries))
	for _, e := range entries {
		resolved = append(resolved, e.JSName)
	}
	c.JSON(http.StatusOK, gin.H{
		"typescript": catalog.GenerateTypeScript(entries),
		"names":      resolved,
	})
}
