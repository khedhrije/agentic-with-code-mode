// Package config loads application configuration from defaults,
// environment variables (APP_*) and an optional YAML/JSON file (APP_CONFIG).
package config

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/spf13/viper"
)

// Config is the shared configuration for every service of the POC.
// Services only read the sections that concern them.
type Config struct {
	Env      string `mapstructure:"env"`
	LogLevel string `mapstructure:"log_level"`

	HTTP     HTTPConfig     `mapstructure:"http"`
	DB       DBConfig       `mapstructure:"db"`
	LLM      LLMConfig      `mapstructure:"llm"`
	MCP      MCPConfig      `mapstructure:"mcp"`
	Sandbox  SandboxConfig  `mapstructure:"sandbox"`
	Agent    AgentConfig    `mapstructure:"agent"`
	Guard    GuardConfig    `mapstructure:"guard"`
	Approval ApprovalConfig `mapstructure:"approval"`
	Domain   DomainConfig   `mapstructure:"domain"`
	Pricing  PricingConfig  `mapstructure:"pricing"`

	// MCPProfile selects which demo server a cmd/mcp-server instance hosts
	// ("crm" or "billing"). Only read by cmd/mcp-server.
	MCPProfile string `mapstructure:"mcp_profile"`
}

// PricingConfig carries the metered-service prices (USD). Defaults
// follow the published limited-time DeepSeek prices; override per
// deployment without touching the accounting code.
type PricingConfig struct {
	WebSearchPerRequest float64 `mapstructure:"web_search_per_request"`
	WebFetchPerRequest  float64 `mapstructure:"web_fetch_per_request"`
	TTSPer10kChars      float64 `mapstructure:"tts_per_10k_chars"`
	ASRPerHour          float64 `mapstructure:"asr_per_hour"`
}

// DomainConfig overrides the business policy (persona, perimeter,
// refusals). Empty values fall back to domain.DefaultPolicy().
type DomainConfig struct {
	Scope    string `mapstructure:"scope"`
	Examples string `mapstructure:"examples"`
	Identity string `mapstructure:"identity"`
}

type HTTPConfig struct {
	Port        int      `mapstructure:"port"`
	CORSOrigins []string `mapstructure:"cors_origins"`
}

type DBConfig struct {
	DSN             string        `mapstructure:"dsn"`
	MaxOpenConns    int           `mapstructure:"max_open_conns"`
	MaxIdleConns    int           `mapstructure:"max_idle_conns"`
	ConnMaxLifetime time.Duration `mapstructure:"conn_max_lifetime"`
}

type LLMConfig struct {
	BaseURL   string        `mapstructure:"base_url"`
	APIKey    string        `mapstructure:"api_key"`
	Model     string        `mapstructure:"model"`
	Thinking  bool          `mapstructure:"thinking"`
	Timeout   time.Duration `mapstructure:"timeout"`
	MaxTokens int           `mapstructure:"max_tokens"`
	// Providers is the code-level registry of chat-completion
	// providers. Models in the administration reference one by name.
	Providers []LLMProviderConfig `mapstructure:"providers"`
}

// LLMProviderConfig declares one provider: the name models reference,
// and its OpenAI-compatible endpoint credentials.
type LLMProviderConfig struct {
	Name    string `mapstructure:"name" json:"name"`
	BaseURL string `mapstructure:"base_url" json:"base_url"`
	APIKey  string `mapstructure:"api_key" json:"api_key"`
}

type MCPConfig struct {
	Servers []MCPServerConfig `mapstructure:"servers"`
}

type MCPServerConfig struct {
	Name string `json:"name" mapstructure:"name"`
	URL  string `json:"url" mapstructure:"url"`
}

// SandboxLimits are enforced inside the sandbox service (layer 1) and
// mirrored to api so both sides agree on the contract.
type SandboxLimits struct {
	WallClock        time.Duration `mapstructure:"wall_clock"`
	Compute          time.Duration `mapstructure:"compute"`
	MaxToolCalls     int           `mapstructure:"max_tool_calls"`
	MaxCodeBytes     int           `mapstructure:"max_code_bytes"`
	MaxDataBytes     int64         `mapstructure:"max_data_bytes"`
	MaxParallelCalls int           `mapstructure:"max_parallel_calls"`
}

type SandboxConfig struct {
	URL         string        `mapstructure:"url"`
	CallbackURL string        `mapstructure:"callback_url"`
	Limits      SandboxLimits `mapstructure:"limits"`
	// MaxConcurrentRuns caps concurrent executions in the sandbox service
	// (extra requests get 429, never queued). Zero selects the default.
	MaxConcurrentRuns int `mapstructure:"max_concurrent_runs"`
}

type AgentConfig struct {
	MaxIterations   int `mapstructure:"max_iterations"`
	MaxCodeAttempts int `mapstructure:"max_code_attempts"`
	MaxExecutions   int `mapstructure:"max_executions"`
	TruncateBytes   int `mapstructure:"truncate_bytes"`
}

// GuardConfig configures the JEV arbitration guardrails (three gates:
// request intake, pre-execution code check, pre-result check).
type GuardConfig struct {
	Enabled bool          `mapstructure:"enabled"`
	BaseURL string        `mapstructure:"base_url"`
	APIKey  string        `mapstructure:"api_key"`
	Model   string        `mapstructure:"model"`
	Timeout time.Duration `mapstructure:"timeout"`
}

type ApprovalConfig struct {
	TTL time.Duration `mapstructure:"ttl"`
}

// KnownModels lists the DeepSeek model names accepted by the current API.
// "deepseek-v4-flash" is a legacy alias that is still routed to the Flash model.
var KnownModels = []string{"deepseek-flash", "deepseek-v4-pro", "deepseek-v4-flash"}

func setDefaults(v *viper.Viper) {
	v.SetDefault("env", "dev")
	v.SetDefault("log_level", "info")

	v.SetDefault("http.port", 8080)
	v.SetDefault("http.cors_origins", []string{"http://localhost:5173", "http://127.0.0.1:5173"})

	v.SetDefault("db.dsn", "postgres://codemode:codemode@localhost:5433/codemode?sslmode=disable")
	v.SetDefault("db.max_open_conns", 10)
	v.SetDefault("db.max_idle_conns", 10)
	v.SetDefault("db.conn_max_lifetime", "30m")

	v.SetDefault("llm.base_url", "https://api.deepseek.com")
	v.SetDefault("llm.api_key", "")
	v.SetDefault("llm.model", "deepseek-flash")
	v.SetDefault("llm.thinking", false)
	v.SetDefault("llm.timeout", "180s")
	v.SetDefault("llm.max_tokens", 8192)

	v.SetDefault("mcp.servers", []MCPServerConfig{})
	v.SetDefault("mcp_profile", "crm")

	// Tarifs des services metered (prix publiés, promo 50 % en cours).
	v.SetDefault("pricing.web_search_per_request", 0.00075)
	v.SetDefault("pricing.web_fetch_per_request", 0.00075)
	v.SetDefault("pricing.tts_per_10k_chars", 0.225)
	v.SetDefault("pricing.asr_per_hour", 0.058)

	// Domaine métier : vide = politique par défaut du package domain.
	v.SetDefault("domain.scope", "")
	v.SetDefault("domain.examples", "")
	v.SetDefault("domain.identity", "")

	v.SetDefault("sandbox.url", "http://localhost:8081")
	v.SetDefault("sandbox.callback_url", "http://localhost:8080")
	v.SetDefault("sandbox.limits.wall_clock", "5m")
	v.SetDefault("sandbox.limits.compute", "30s")
	v.SetDefault("sandbox.limits.max_tool_calls", 200)
	v.SetDefault("sandbox.limits.max_code_bytes", 65536)
	v.SetDefault("sandbox.limits.max_data_bytes", 16777216)
	v.SetDefault("sandbox.limits.max_parallel_calls", 8)
	v.SetDefault("sandbox.max_concurrent_runs", 16)

	v.SetDefault("guard.enabled", true)
	v.SetDefault("guard.base_url", "https://api.typesafe.ai")
	v.SetDefault("guard.api_key", "")
	v.SetDefault("guard.model", "jev-latest")
	v.SetDefault("guard.timeout", "10s")

	v.SetDefault("agent.max_iterations", 12)
	v.SetDefault("agent.max_code_attempts", 3)
	v.SetDefault("agent.max_executions", 6)
	v.SetDefault("agent.truncate_bytes", 16384)

	v.SetDefault("approval.ttl", "2m")
}

// Load builds the configuration: built-in defaults, overridden by the
// optional APP_CONFIG file, overridden by APP_* environment variables.
func Load() (*Config, error) {
	v := viper.New()
	setDefaults(v)
	v.SetEnvPrefix("APP")
	v.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	v.AutomaticEnv()

	if path := os.Getenv("APP_CONFIG"); path != "" {
		v.SetConfigFile(path)
		if err := v.ReadInConfig(); err != nil {
			return nil, fmt.Errorf("read config file %s: %w", path, err)
		}
	}

	// Structured env values cannot be decoded straight onto slices; parse
	// them here and register through Set(), which takes precedence over
	// AutomaticEnv. APP_MCP_SERVERS is a JSON array, APP_HTTP_CORS_ORIGINS
	// a comma-separated list.
	if raw := os.Getenv("APP_MCP_SERVERS"); raw != "" {
		var servers []MCPServerConfig
		if err := json.Unmarshal([]byte(raw), &servers); err != nil {
			return nil, fmt.Errorf("APP_MCP_SERVERS: %w", err)
		}
		v.Set("mcp.servers", servers)
	}
	if raw := os.Getenv("APP_HTTP_CORS_ORIGINS"); raw != "" {
		v.Set("http.cors_origins", strings.Split(raw, ","))
	}
	if raw := os.Getenv("APP_LLM_PROVIDERS"); raw != "" {
		var providers []LLMProviderConfig
		if err := json.Unmarshal([]byte(raw), &providers); err != nil {
			return nil, fmt.Errorf("APP_LLM_PROVIDERS: %w", err)
		}
		v.Set("llm.providers", providers)
	}

	var cfg Config
	if err := v.Unmarshal(&cfg); err != nil {
		return nil, fmt.Errorf("decode config: %w", err)
	}

	// Registre de fournisseurs : au moins celui de la configuration
	// simple (base_url + api_key) doit exister pour que les modèles
	// puissent s'y rattacher.
	if len(cfg.LLM.Providers) == 0 && cfg.LLM.BaseURL != "" {
		cfg.LLM.Providers = []LLMProviderConfig{{
			Name:    providerName(cfg.LLM.BaseURL),
			BaseURL: cfg.LLM.BaseURL,
			APIKey:  cfg.LLM.APIKey,
		}}
	}

	if err := cfg.validate(); err != nil {
		return nil, err
	}
	return &cfg, nil
}

func (c *Config) validate() error {
	if c.Env != "dev" && c.Env != "prod" {
		return fmt.Errorf("env: must be dev or prod, got %q", c.Env)
	}
	if c.HTTP.Port <= 0 || c.HTTP.Port > 65535 {
		return fmt.Errorf("http.port: invalid port %d", c.HTTP.Port)
	}
	if c.Sandbox.URL == "" || c.Sandbox.CallbackURL == "" {
		return fmt.Errorf("sandbox.url and sandbox.callback_url are required")
	}
	for i, s := range c.MCP.Servers {
		if s.Name == "" || s.URL == "" {
			return fmt.Errorf("mcp.servers[%d]: name and url are required", i)
		}
	}
	if c.LLM.Model == "" {
		return fmt.Errorf("llm.model is required")
	}
	if c.Agent.TruncateBytes <= 0 || c.Agent.MaxIterations <= 0 ||
		c.Agent.MaxCodeAttempts <= 0 || c.Agent.MaxExecutions <= 0 {
		return fmt.Errorf("agent limits must be positive")
	}
	if c.Approval.TTL <= 0 {
		return fmt.Errorf("approval.ttl must be positive")
	}
	if c.Sandbox.Limits.WallClock <= 0 || c.Sandbox.Limits.Compute <= 0 ||
		c.Sandbox.Limits.MaxToolCalls <= 0 || c.Sandbox.Limits.MaxCodeBytes <= 0 ||
		c.Sandbox.Limits.MaxDataBytes <= 0 || c.Sandbox.Limits.MaxParallelCalls <= 0 {
		return fmt.Errorf("sandbox limits must be positive")
	}
	return nil
}

// RequireDSN validates the database URL form expected by the store.
// Only services that touch Postgres call it.
func (c *Config) RequireDSN() error {
	switch {
	case strings.HasPrefix(c.DB.DSN, "postgres://"), strings.HasPrefix(c.DB.DSN, "postgresql://"):
		return nil
	default:
		return fmt.Errorf("db.dsn must be a URL like postgres://user:pass@host:5432/db, got %q", c.DB.DSN)
	}
}

// providerName derives a display name from an endpoint host:
// the registrable domain (api.deepseek.com → deepseek).
func providerName(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "fournisseur"
	}
	labels := strings.Split(u.Hostname(), ".")
	if len(labels) < 2 {
		return labels[0]
	}
	return labels[len(labels)-2]
}
