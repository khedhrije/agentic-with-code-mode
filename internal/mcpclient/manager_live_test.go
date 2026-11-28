package mcpclient

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/rs/zerolog"

	"github.com/codemode/codemode/internal/config"
)

// TestLiveManagerRoundtrip exercises Connect, ListTools, Ping and CallTool
// against real MCP servers. Configure with APP_TEST_MCP_SERVERS, e.g.
// [{"name":"crm","url":"http://localhost:8082/mcp"}].
func TestLiveManagerRoundtrip(t *testing.T) {
	raw := os.Getenv("APP_TEST_MCP_SERVERS")
	if raw == "" {
		t.Skip("APP_TEST_MCP_SERVERS not set; skipping live MCP test")
	}
	var servers []config.MCPServerConfig
	if err := json.Unmarshal([]byte(raw), &servers); err != nil {
		t.Fatalf("APP_TEST_MCP_SERVERS: %v", err)
	}

	m := New(zerolog.Nop(), servers)
	defer m.Close()
	ctx := t.Context()

	if err := m.Connect(ctx); err != nil {
		t.Fatalf("connect: %v", err)
	}
	if err := m.Ping(ctx); err != nil {
		t.Fatalf("ping: %v", err)
	}
	lists, err := m.ListTools(ctx)
	if err != nil {
		t.Fatalf("list tools: %v", err)
	}
	total := 0
	for _, st := range lists {
		total += len(st.Tools)
		if len(st.Tools) == 0 {
			t.Fatalf("server %s reported no tools", st.Name)
		}
	}
	if total == 0 {
		t.Fatal("no tools reported")
	}

	// Call a read-only list tool with no arguments.
	var server, tool string
	for _, st := range lists {
		for _, tl := range st.Tools {
			if tl.Annotations != nil && tl.Annotations.ReadOnlyHint &&
				len(tl.Name) >= 5 && tl.Name[:5] == "list_" {
				server, tool = st.Name, tl.Name
				break
			}
		}
	}
	if tool == "" {
		t.Fatal("no read-only list_* tool found to call")
	}
	res, err := m.CallTool(ctx, server, tool, nil)
	if err != nil {
		t.Fatalf("call %s.%s: %v", server, tool, err)
	}
	if res.IsError {
		t.Fatalf("call %s.%s returned a tool error: %s", server, tool, res.Text)
	}
	if res.JSON == nil {
		t.Fatalf("call %s.%s returned no JSON (text: %q)", server, tool, res.Text)
	}
	if !json.Valid(res.JSON) {
		t.Fatalf("call %s.%s returned invalid JSON: %s", server, tool, res.JSON)
	}

	// Unknown server and unknown tool produce errors, not panics.
	if _, err := m.CallTool(ctx, "nope", tool, nil); err == nil {
		t.Error("unknown server should error")
	}
	if _, err := m.CallTool(ctx, server, "no_such_tool", nil); err == nil {
		t.Error("unknown tool should error")
	}
}
