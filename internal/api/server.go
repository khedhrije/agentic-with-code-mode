// Package api hosts the Gin HTTP surface of the api service: middlewares,
// routes and handlers. The agent SSE stream lands here in a later step.
package api

import (
	"context"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"

	"github.com/codemode/codemode/internal/agent"
	"github.com/codemode/codemode/internal/approval"
	"github.com/codemode/codemode/internal/catalog"
	"github.com/codemode/codemode/internal/config"
	"github.com/codemode/codemode/internal/store"
	"github.com/codemode/codemode/internal/voice"
)

// Pinger is a readiness dependency (database, sandbox, ...).
type Pinger interface {
	Ping(ctx context.Context) error
}

// Server wires the HTTP layer together.
type Server struct {
	cfg       *config.Config
	log       zerolog.Logger
	store     *store.Store
	cat       *catalog.Catalog
	agent     *agent.Agent
	approvals *approval.Service
	voice     *voice.Client
	health    *healthChecker

	// turns guards against two concurrent turns on the same conversation
	// (double submit): the second gets a 409 instead of interleaved writes.
	turns sync.Map // conversation uuid -> struct{}
}

// New builds the server. Readiness deps beyond the store are registered
// with AddHealthCheck.
func New(cfg *config.Config, log zerolog.Logger, st *store.Store, cat *catalog.Catalog, ag *agent.Agent, appr *approval.Service, vc *voice.Client) *Server {
	s := &Server{cfg: cfg, log: log, store: st, cat: cat, agent: ag, approvals: appr, voice: vc}
	s.health = newHealthChecker()
	s.health.add("database", st)
	return s
}

// AddHealthCheck registers a readiness dependency.
func (s *Server) AddHealthCheck(name string, p Pinger) {
	s.health.add(name, p)
}

// Router builds the Gin engine with all middlewares and routes.
func (s *Server) Router() *gin.Engine {
	if s.cfg.Env == "prod" {
		gin.SetMode(gin.ReleaseMode)
	}

	r := gin.New()
	r.Use(
		s.requestID(),
		s.requestLogger(),
		s.recovery(),
		s.cors(),
	)

	r.GET("/healthz", s.handleHealthz)
	r.GET("/readyz", s.handleReadyz)

	api := r.Group("/api")
	api.Use(s.requestTimeout(30 * time.Second))
	{
		api.GET("/tools", s.handleListTools)
		api.GET("/tools/describe", s.handleDescribeTools)

		convs := api.Group("/conversations")
		{
			convs.POST("", s.handleCreateConversation)
			convs.GET("", s.handleListConversations)
			convs.GET("/:id", s.handleGetConversation)
			convs.PATCH("/:id", s.handlePatchConversation)
			convs.DELETE("/:id", s.handleDeleteConversation)
			convs.GET("/:id/messages", s.handleListMessages)
		}
		api.POST("/approvals/:id", s.handleDecideApproval)

		api.GET("/llm/models", s.handleListLLMModels)
		api.GET("/usage", s.handleGetUsage)

		admin := api.Group("/admin")
		{
			admin.GET("/llm", s.handleAdminLLM)
			admin.POST("/llm/models", s.handleCreateModel)
			admin.PATCH("/llm/models/:id", s.handleUpdateModel)
			admin.DELETE("/llm/models/:id", s.handleDeleteModel)
			admin.POST("/llm/models/:id/activate", s.handleActivateModel)
			admin.PATCH("/voice", s.handleUpdateVoiceSettings)
		}
	}

	// The SSE turn stream is mounted OUTSIDE the 30 s timeout group:
	// turns may last minutes (streaming, code execution, approvals) and
	// are bounded by the request context instead.
	stream := r.Group("/api")
	{
		stream.POST("/conversations/:id/messages", s.handleMessageTurn)
	}

	// Voice endpoints: synthesis streams for as long as it synthesizes,
	// dictation uploads whole recordings — both outside the 30 s group.
	voiceGroup := r.Group("/api/voice", s.requestTimeout(120*time.Second))
	{
		voiceGroup.GET("/settings", s.handleGetVoiceSettings)
		voiceGroup.POST("/tts", s.handleVoiceTTS)
		voiceGroup.POST("/asr", s.handleVoiceASR)
	}

	// The sandbox RPC callback: authenticated by the one-shot execution
	// token, may block for the whole approval TTL.
	r.POST("/internal/tool-call", s.handleToolCallCallback)

	return r
}

// handleHealthz answers 200 as long as the process is alive.
func (s *Server) handleHealthz(c *gin.Context) {
	c.JSON(200, gin.H{"status": "ok"})
}

func (s *Server) handleReadyz(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 3*time.Second)
	defer cancel()
	if problems := s.health.check(ctx); len(problems) > 0 {
		c.JSON(503, gin.H{"status": "unavailable", "problems": problems})
		return
	}
	c.JSON(200, gin.H{"status": "ok"})
}
