// Command api runs the api service: Gin HTTP server, agent loop,
// MCP client, catalog and persistence.
package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog"

	"github.com/codemode/codemode/internal/agent"
	"github.com/codemode/codemode/internal/api"
	"github.com/codemode/codemode/internal/approval"
	"github.com/codemode/codemode/internal/catalog"
	"github.com/codemode/codemode/internal/config"
	"github.com/codemode/codemode/internal/domain"
	"github.com/codemode/codemode/internal/egress"
	"github.com/codemode/codemode/internal/guard"
	"github.com/codemode/codemode/internal/jev"
	"github.com/codemode/codemode/internal/llm"
	"github.com/codemode/codemode/internal/mcpclient"
	"github.com/codemode/codemode/internal/sandbox"
	"github.com/codemode/codemode/internal/store"
	"github.com/codemode/codemode/internal/voice"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "fatal:", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	log := newLogger(cfg)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := cfg.RequireDSN(); err != nil {
		return err
	}
	st, err := store.New(ctx, cfg.DB)
	if err != nil {
		return fmt.Errorf("init store: %w", err)
	}
	defer st.Close()
	log.Info().Msg("database ready, migrations applied")

	manager := mcpclient.New(log, cfg.MCP.Servers)
	defer manager.Close()
	if err := connectMCP(ctx, log, manager); err != nil {
		return fmt.Errorf("connect mcp servers: %w", err)
	}

	cat := catalog.New(st.DB)
	n, err := syncCatalog(ctx, log, cat, manager)
	if err != nil {
		return fmt.Errorf("sync tool catalog: %w", err)
	}
	log.Info().Int("tools", n).Msg("tool catalog synced")

	// Agent stack: LLM client, sandbox runner, approval gate.
	if cfg.LLM.APIKey == "" {
		log.Warn().Msg("APP_LLM_API_KEY is empty: chat turns will fail until a key is set")
	}
	// Client LLM : le registre des fournisseurs est déclaré en code ;
	// le modèle vient de l'administration (actif) ou du sélecteur du
	// chat (surcharge par tour portée par le contexte).
	seedLLMAdmin(ctx, log, st, cfg)
	llmClient := llm.NewDynamicClient(llm.NewClient(cfg.LLM), func(ctx context.Context) (llm.ActiveModel, error) {
		var requested uuid.UUID
		if raw := llm.ModelFrom(ctx); raw != "" {
			id, err := uuid.Parse(raw)
			if err != nil {
				return llm.ActiveModel{}, err
			}
			requested = id
		}
		m, err := st.ResolveLLMModel(ctx, requested)
		if err != nil {
			return llm.ActiveModel{}, err
		}
		for _, p := range cfg.LLM.Providers {
			if p.Name == m.Provider {
				return llm.ActiveModel{
					Provider: p.Name, BaseURL: p.BaseURL, APIKey: p.APIKey,
					ModelID: m.ModelID, MaxTokens: m.MaxTokens,
					PriceInputHit:  m.PriceInputHit,
					PriceInputMiss: m.PriceInputMiss,
					PriceOutput:    m.PriceOutput,
					PeakMultiplier: m.PeakMultiplier,
				}, nil
			}
		}
		return llm.ActiveModel{}, fmt.Errorf("provider %q absent du registre", m.Provider)
	})

	// Outils vocaux (TTS/ASR) : les identifiants viennent du
	// fournisseur deepseek du registre (repli : premier fournisseur).
	voiceBase, voiceKey := "", ""
	for _, p := range cfg.LLM.Providers {
		if voiceBase == "" || p.Name == "deepseek" {
			voiceBase, voiceKey = p.BaseURL, p.APIKey
		}
	}
	voiceClient := voice.New(voiceBase, voiceKey)
	if !voiceClient.Available() {
		log.Warn().Msg("voice tools disabled: no provider with an API key")
	}

	// Acquisition de capacité : egress HTTP garanti + recherche web
	// (adaptateurs derrière les outils virtuels http.request / web.*).
	egressClient := egress.New(voiceBase, voiceKey)
	webSearcher := egressClient

	sbxLimits := sandboxLimits(cfg)
	runner := api.NewSandboxRunner(sandbox.NewClient(cfg.Sandbox.URL, sbxLimits), sbxLimits)

	// Garde-fous JEV : trois portes (demande, code, résultat).
	guardEnabled := cfg.Guard.Enabled && cfg.Guard.APIKey != ""
	if cfg.Guard.Enabled && cfg.Guard.APIKey == "" {
		log.Warn().Msg("APP_GUARD_API_KEY is empty: guardrails are disabled")
	}
	jevClient := jev.New(cfg.Guard.BaseURL, cfg.Guard.APIKey, cfg.Guard.Model, cfg.Guard.Timeout)
	guardConfig := guard.DefaultConfig()
	guardJudge := guard.NewJudge(jevClient, guardConfig, log)

	// Politique métier : le périmètre et la voix viennent du domaine,
	// surchargeables par APP_DOMAIN_* sans toucher au code.
	policy := domain.DefaultPolicy()
	if cfg.Domain.Scope != "" {
		policy.DomainScope = cfg.Domain.Scope
	}
	if cfg.Domain.Examples != "" {
		policy.DomainExamples = cfg.Domain.Examples
	}
	if cfg.Domain.Identity != "" {
		policy.Identity = cfg.Domain.Identity
	}

	guardSvc := guard.NewService(guardJudge, guardEnabled, guardConfig, policy, log)

	appr := approval.New(st, cfg.Approval.TTL, log)
	go sweepApprovals(ctx, log, appr)

	ag := agent.New(agent.Deps{
		Config:      cfg,
		Policy:      policy,
		Log:         log,
		Egress:      egressAdapter{inner: egressClient},
		Web:         webSearcher,
		LLM:         llmClient,
		Catalog:     cat,
		MCP:         manager,
		Runner:      runner,
		Store:       st,
		Approvals:   appr,
		Guard:       agent.NewGuardServiceAdapter(guardSvc, guardConfig),
		CallbackURL: cfg.Sandbox.CallbackURL,
	})

	srv := api.New(cfg, log, st, cat, ag, appr, voiceClient)
	srv.AddHealthCheck("mcp", manager)
	srv.AddHealthCheck("sandbox", api.NewHTTPPinger(cfg.Sandbox.URL+"/healthz"))

	httpSrv := &http.Server{
		Addr:              fmt.Sprintf(":%d", cfg.HTTP.Port),
		Handler:           srv.Router(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second,
		// WriteTimeout is disabled: the SSE message stream stays open for
		// the whole agent turn and is bounded by request contexts instead.
		WriteTimeout: 0,
		IdleTimeout:  120 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		log.Info().Int("port", cfg.HTTP.Port).Msg("api listening")
		errCh <- httpSrv.ListenAndServe()
	}()

	select {
	case err := <-errCh:
		if !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("http server: %w", err)
		}
	case <-ctx.Done():
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := httpSrv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("shutdown: %w", err)
	}
	log.Info().Msg("api stopped")
	return nil
}

// connectMCP dials every configured MCP server. The compose stack waits
// for healthy servers before starting the api, but a few spaced retries
// absorb slow starts.
func connectMCP(ctx context.Context, log zerolog.Logger, m *mcpclient.Manager) error {
	var lastErr error
	for attempt := 1; attempt <= 3; attempt++ {
		if err := m.Connect(ctx); err != nil {
			lastErr = err
			log.Warn().Err(err).Int("attempt", attempt).Msg("mcp connect failed")
			if attempt == 3 {
				break
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(2 * time.Second):
			}
			continue
		}
		return nil
	}
	return lastErr
}

// syncCatalog replaces the tool catalog with the tools reported by the
// servers, retrying a few times before giving up.
func syncCatalog(ctx context.Context, log zerolog.Logger, cat *catalog.Catalog, m *mcpclient.Manager) (int, error) {
	var lastErr error
	for attempt := 1; attempt <= 5; attempt++ {
		tools, err := m.ListTools(ctx)
		if err != nil {
			lastErr = fmt.Errorf("list tools: %w", err)
		} else if n, err := cat.Sync(ctx, tools); err == nil {
			return n, nil
		} else {
			lastErr = err
		}
		log.Warn().Err(lastErr).Int("attempt", attempt).Msg("catalog sync failed")
		if attempt == 5 {
			break
		}
		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
	return 0, lastErr
}

// sandboxLimits converts the config limits into the sandbox contract.
func sandboxLimits(cfg *config.Config) sandbox.Limits {
	l := cfg.Sandbox.Limits
	return sandbox.Limits{
		WallClock:        l.WallClock,
		Compute:          l.Compute,
		MaxToolCalls:     l.MaxToolCalls,
		MaxCodeBytes:     l.MaxCodeBytes,
		MaxDataBytes:     l.MaxDataBytes,
		MaxParallelCalls: l.MaxParallelCalls,
		// Un appel peut bloquer sur une approbation humaine : le budget
		// couvre le TTL d'approbation complet plus une marge d'exécution.
		ToolCallTimeout: cfg.Approval.TTL + 60*time.Second,
	}
}

// sweepApprovals expires overdue pending approvals in the background.
func sweepApprovals(ctx context.Context, log zerolog.Logger, appr *approval.Service) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if n, err := appr.Sweep(ctx); err != nil {
				log.Warn().Err(err).Msg("approval sweep failed")
			} else if n > 0 {
				log.Info().Int("expired", n).Msg("approvals expired")
			}
		}
	}
}

func newLogger(cfg *config.Config) zerolog.Logger {
	level, err := zerolog.ParseLevel(cfg.LogLevel)
	if err != nil {
		level = zerolog.InfoLevel
	}
	zerolog.SetGlobalLevel(level)
	var log zerolog.Logger
	if cfg.Env == "dev" {
		log = zerolog.New(zerolog.ConsoleWriter{Out: os.Stdout, TimeFormat: time.TimeOnly}).
			With().Timestamp().Logger()
	} else {
		log = zerolog.New(os.Stdout).With().Timestamp().Logger()
	}
	return log
}

// seedLLMAdmin populates the model table on first boot with the
// configuration model, attached to its code-declared provider, and
// activates it. Later boots never overwrite manual changes.
func seedLLMAdmin(ctx context.Context, log zerolog.Logger, st *store.Store, cfg *config.Config) {
	existing, err := st.ListLLMModels(ctx)
	if err != nil {
		log.Warn().Err(err).Msg("llm admin seed: list models failed")
		return
	}
	if len(existing) > 0 {
		return // already administered
	}
	if len(cfg.LLM.Providers) == 0 || cfg.LLM.Model == "" {
		return
	}
	p := cfg.LLM.Providers[0]
	seeded := knownPricing(cfg.LLM.Model)
	m := &store.LLMModel{
		Provider: p.Name, ModelID: cfg.LLM.Model, Label: cfg.LLM.Model,
		Enabled: true, MaxTokens: cfg.LLM.MaxTokens,
		PriceInputHit: seeded.hit, PriceInputMiss: seeded.miss,
		PriceOutput: seeded.out, PeakMultiplier: 2,
	}
	if err := st.CreateLLMModel(ctx, m); err != nil {
		log.Warn().Err(err).Msg("llm admin seed: model failed")
		return
	}
	if err := st.SetActiveLLMModel(ctx, m.ID); err != nil {
		log.Warn().Err(err).Msg("llm admin seed: activate failed")
		return
	}
	log.Info().Str("provider", p.Name).Str("model", m.ModelID).Msg("llm admin seeded from configuration")
}

// knownPricing returns the published off-peak prices (USD per 1M
// tokens) for known model ids, so freshly seeded models compute costs
// immediately. Unknown ids get zero prices (cost shown as unknown).
func knownPricing(modelID string) struct{ hit, miss, out float64 } {
	switch modelID {
	case "deepseek-flash", "deepseek-v4-flash", "deepseek-v4-flash-vision-exp":
		return struct{ hit, miss, out float64 }{0.003, 0.15, 0.60}
	case "deepseek-v4-pro":
		return struct{ hit, miss, out float64 }{0.022, 0.66, 1.98}
	default:
		return struct{ hit, miss, out float64 }{}
	}
}

// egressAdapter bridges the egress adapter response type onto the
// agent port, keeping the domain independent of the adapter package.
type egressAdapter struct {
	inner *egress.Client
}

func (e egressAdapter) Do(ctx context.Context, method, url string, headers map[string]string, body []byte) (*agent.EgressResponse, error) {
	resp, err := e.inner.Do(ctx, method, url, headers, body)
	if err != nil {
		return nil, err
	}
	return &agent.EgressResponse{
		Status:     resp.Status,
		StatusText: resp.StatusText,
		Headers:    resp.Headers,
		Body:       resp.Body,
	}, nil
}
