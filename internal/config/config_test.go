package config

import (
	"testing"
	"time"
)

func TestDefaults(t *testing.T) {
	t.Setenv("APP_HTTP_PORT", "") // ensure no host interference
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.HTTP.Port != 8080 {
		t.Errorf("http.port = %d, want 8080", cfg.HTTP.Port)
	}
	if cfg.LLM.Model != "deepseek-flash" {
		t.Errorf("llm.model = %q, want deepseek-flash", cfg.LLM.Model)
	}
	if cfg.LLM.BaseURL != "https://api.deepseek.com" {
		t.Errorf("llm.base_url = %q", cfg.LLM.BaseURL)
	}
	if cfg.Sandbox.Limits.WallClock != 5*time.Minute {
		t.Errorf("sandbox.limits.wall_clock = %v, want 5m", cfg.Sandbox.Limits.WallClock)
	}
	if cfg.Sandbox.Limits.Compute != 30*time.Second {
		t.Errorf("sandbox.limits.compute = %v, want 30s", cfg.Sandbox.Limits.Compute)
	}
	if cfg.Agent.MaxCodeAttempts != 3 {
		t.Errorf("agent.max_code_attempts = %d, want 3", cfg.Agent.MaxCodeAttempts)
	}
	if cfg.Approval.TTL != 2*time.Minute {
		t.Errorf("approval.ttl = %v, want 2m", cfg.Approval.TTL)
	}
	if cfg.Env != "dev" {
		t.Errorf("env = %q, want dev", cfg.Env)
	}
}

func TestEnvOverrides(t *testing.T) {
	t.Setenv("APP_HTTP_PORT", "9090")
	t.Setenv("APP_LLM_MODEL", "deepseek-v4-pro")
	t.Setenv("APP_LLM_THINKING", "true")
	t.Setenv("APP_APPROVAL_TTL", "90s")
	t.Setenv("APP_SANDBOX_LIMITS_MAX_TOOL_CALLS", "42")
	t.Setenv("APP_MCP_SERVERS", `[{"name":"crm","url":"http://mcp-crm:8082/mcp"},{"name":"billing","url":"http://mcp-billing:8083/mcp"}]`)
	t.Setenv("APP_HTTP_CORS_ORIGINS", "http://a.example,http://b.example")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.HTTP.Port != 9090 {
		t.Errorf("http.port = %d, want 9090", cfg.HTTP.Port)
	}
	if cfg.LLM.Model != "deepseek-v4-pro" {
		t.Errorf("llm.model = %q", cfg.LLM.Model)
	}
	if !cfg.LLM.Thinking {
		t.Errorf("llm.thinking = false, want true")
	}
	if cfg.Approval.TTL != 90*time.Second {
		t.Errorf("approval.ttl = %v, want 90s", cfg.Approval.TTL)
	}
	if cfg.Sandbox.Limits.MaxToolCalls != 42 {
		t.Errorf("sandbox.limits.max_tool_calls = %d, want 42", cfg.Sandbox.Limits.MaxToolCalls)
	}
	if len(cfg.MCP.Servers) != 2 {
		t.Fatalf("mcp.servers = %v, want 2 entries", cfg.MCP.Servers)
	}
	if cfg.MCP.Servers[1].Name != "billing" || cfg.MCP.Servers[1].URL != "http://mcp-billing:8083/mcp" {
		t.Errorf("mcp.servers[1] = %+v", cfg.MCP.Servers[1])
	}
	if len(cfg.HTTP.CORSOrigins) != 2 || cfg.HTTP.CORSOrigins[0] != "http://a.example" {
		t.Errorf("cors_origins = %v", cfg.HTTP.CORSOrigins)
	}
}

func TestValidationErrors(t *testing.T) {
	t.Setenv("APP_AGENT_MAX_ITERATIONS", "0")
	if _, err := Load(); err == nil {
		t.Errorf("expected error for agent.max_iterations=0")
	}
	t.Setenv("APP_AGENT_MAX_ITERATIONS", "12")
	t.Setenv("APP_APPROVAL_TTL", "0s")
	if _, err := Load(); err == nil {
		t.Errorf("expected error for zero approval.ttl")
	}
}

func TestRequireDSN(t *testing.T) {
	cfg := &Config{}
	cfg.DB.DSN = "host=db user=postgres"
	if err := cfg.RequireDSN(); err == nil {
		t.Errorf("expected error for non-URL DSN")
	}
	cfg.DB.DSN = "postgres://u:p@db:5432/x?sslmode=disable"
	if err := cfg.RequireDSN(); err != nil {
		t.Errorf("unexpected error: %v", err)
	}
}
