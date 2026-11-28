// Package mcpclient keeps one MCP client session per configured server and
// normalizes tool listing and tool calls for the rest of the api service.
package mcpclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rs/zerolog"

	"github.com/codemode/codemode/internal/config"
)

const (
	// callTimeout bounds one tool call (including a reconnect retry).
	callTimeout = 30 * time.Second
	// pingTimeout bounds the liveness probe of a failing session.
	pingTimeout = 2 * time.Second
	// bootAttempts is the number of dial attempts when servers are still
	// starting (Manager.Connect), spaced by one second.
	bootAttempts = 30
	// reconnectAttempts is the number of dial attempts when replacing a
	// dead session mid-call.
	reconnectAttempts = 3
)

// ServerTools is the tool list of one server, as returned by ListTools.
type ServerTools struct {
	Name  string
	Tools []*mcp.Tool
}

// ToolResult is the normalized outcome of a tool call: JSON when the server
// produced structured content (or text that is valid JSON), Text otherwise.
// IsError marks a tool-level error, reported without a Go error.
type ToolResult struct {
	JSON    json.RawMessage
	IsError bool
	Text    string
}

// Manager owns one session per configured MCP server.
type Manager struct {
	log     zerolog.Logger
	client  *mcp.Client
	servers []config.MCPServerConfig

	mu          sync.RWMutex
	sessions    map[string]*mcp.ClientSession
	reconnectMu sync.Mutex // serializes session replacements
}

// New builds a manager for the configured servers. Sessions are
// established by Connect.
func New(log zerolog.Logger, servers []config.MCPServerConfig) *Manager {
	return &Manager{
		log:      log,
		client:   mcp.NewClient(&mcp.Implementation{Name: "codemode-api", Version: "0.1.0"}, nil),
		servers:  servers,
		sessions: make(map[string]*mcp.ClientSession, len(servers)),
	}
}

// Connect establishes one session per configured server, retrying while the
// servers boot. Already-connected servers keep their session.
func (m *Manager) Connect(ctx context.Context) error {
	for _, sc := range m.servers {
		if err := m.connectServer(ctx, sc, bootAttempts); err != nil {
			return err
		}
	}
	return nil
}

// ListTools lists the tools of every connected server, one ServerTools per
// server in alphabetical order.
func (m *Manager) ListTools(ctx context.Context) ([]ServerTools, error) {
	sessions := m.snapshotSessions()
	out := make([]ServerTools, 0, len(sessions))
	for _, name := range slices.Sorted(maps.Keys(sessions)) {
		st := ServerTools{Name: name}
		for tool, err := range sessions[name].Tools(ctx, nil) {
			if err != nil {
				return nil, fmt.Errorf("mcp %s: list tools: %w", name, err)
			}
			if tool != nil {
				st.Tools = append(st.Tools, tool)
			}
		}
		out = append(out, st)
	}
	return out, nil
}

// CallTool invokes a tool with a 30s budget. A tool-level error result
// (IsError) is returned without a Go error. A dead session is replaced once
// and the call retried once before giving up.
func (m *Manager) CallTool(ctx context.Context, server, tool string, args json.RawMessage) (*ToolResult, error) {
	callCtx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()

	s, err := m.session(server)
	if err != nil {
		return nil, err
	}
	arguments, err := parseArgs(args)
	if err != nil {
		return nil, fmt.Errorf("mcp %s: call %s: parse arguments: %w", server, tool, err)
	}
	call := func(s *mcp.ClientSession) (*mcp.CallToolResult, error) {
		return s.CallTool(callCtx, &mcp.CallToolParams{Name: tool, Arguments: arguments})
	}

	res, err := call(s)
	if err == nil {
		return convertResult(res), nil
	}
	if callCtx.Err() != nil {
		// Deadline or cancellation: retrying cannot help.
		return nil, fmt.Errorf("mcp %s: call %s: %w", server, tool, err)
	}
	if !errors.Is(err, mcp.ErrConnectionClosed) && m.alive(callCtx, s) {
		// The session answers: the failure is a protocol-level error.
		return nil, fmt.Errorf("mcp %s: call %s: %w", server, tool, err)
	}

	m.log.Warn().Str("server", server).Str("tool", tool).Err(err).
		Msg("mcp session lost, reconnecting")
	s, rerr := m.replaceSession(callCtx, server, s)
	if rerr != nil {
		return nil, fmt.Errorf("mcp %s: call %s: %w (reconnect: %v)", server, tool, err, rerr)
	}
	res, err = call(s)
	if err != nil {
		return nil, fmt.Errorf("mcp %s: call %s: %w", server, tool, err)
	}
	return convertResult(res), nil
}

// Ping probes every session; used as a readiness check.
func (m *Manager) Ping(ctx context.Context) error {
	sessions := m.snapshotSessions()
	for _, name := range slices.Sorted(maps.Keys(sessions)) {
		if err := sessions[name].Ping(ctx, nil); err != nil {
			return fmt.Errorf("mcp %s: ping: %w", name, err)
		}
	}
	return nil
}

// Close terminates every session.
func (m *Manager) Close() {
	m.mu.Lock()
	sessions := m.sessions
	m.sessions = make(map[string]*mcp.ClientSession, len(m.servers))
	m.mu.Unlock()
	for name, s := range sessions {
		if err := s.Close(); err != nil {
			m.log.Warn().Str("server", name).Err(err).Msg("mcp session close failed")
		} else {
			m.log.Info().Str("server", name).Msg("mcp session closed")
		}
	}
}

// connectServer dials one server, retrying up to attempts times with a
// one-second pause, and swaps the new session into the map.
func (m *Manager) connectServer(ctx context.Context, sc config.MCPServerConfig, attempts int) error {
	var lastErr error
	for attempt := 0; attempt < attempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("mcp %s: %w", sc.Name, err)
		}
		session, err := m.client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: sc.URL}, nil)
		if err == nil {
			m.swapSession(sc.Name, session)
			m.log.Info().Str("server", sc.Name).Str("url", sc.URL).Msg("mcp session connected")
			return nil
		}
		lastErr = err
		m.log.Debug().Str("server", sc.Name).Err(err).Int("attempt", attempt+1).
			Msg("mcp connect failed")
		select {
		case <-ctx.Done():
			return fmt.Errorf("mcp %s: %w", sc.Name, ctx.Err())
		case <-time.After(time.Second):
		}
	}
	return fmt.Errorf("mcp %s: %w", sc.Name, lastErr)
}

// replaceSession swaps the session of one server. Serialized: concurrent
// callers that saw the same session die share a single redial.
func (m *Manager) replaceSession(ctx context.Context, server string, dead *mcp.ClientSession) (*mcp.ClientSession, error) {
	m.reconnectMu.Lock()
	defer m.reconnectMu.Unlock()

	if s, err := m.session(server); err == nil && s != dead {
		return s, nil // another caller already reconnected
	}
	sc, ok := m.serverConfig(server)
	if !ok {
		return nil, fmt.Errorf("unknown mcp server %q", server)
	}
	if err := m.connectServer(ctx, sc, reconnectAttempts); err != nil {
		return nil, err
	}
	s, err := m.session(server)
	if err != nil {
		return nil, fmt.Errorf("mcp %s: session missing after reconnect", server)
	}
	return s, nil
}

// swapSession installs a session, closing the one it replaces.
func (m *Manager) swapSession(name string, session *mcp.ClientSession) {
	m.mu.Lock()
	old := m.sessions[name]
	m.sessions[name] = session
	m.mu.Unlock()
	if old != nil && old != session {
		_ = old.Close()
	}
}

// session returns the live session of a server.
func (m *Manager) session(server string) (*mcp.ClientSession, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	s, ok := m.sessions[server]
	if !ok {
		return nil, fmt.Errorf("unknown mcp server %q", server)
	}
	return s, nil
}

// snapshotSessions copies the current session map.
func (m *Manager) snapshotSessions() map[string]*mcp.ClientSession {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return maps.Clone(m.sessions)
}

// serverConfig finds the configuration of a server by name.
func (m *Manager) serverConfig(server string) (config.MCPServerConfig, bool) {
	for _, sc := range m.servers {
		if sc.Name == server {
			return sc, true
		}
	}
	return config.MCPServerConfig{}, false
}

// alive reports whether a session still answers a ping.
func (m *Manager) alive(ctx context.Context, s *mcp.ClientSession) bool {
	pingCtx, cancel := context.WithTimeout(ctx, pingTimeout)
	defer cancel()
	return s.Ping(pingCtx, nil) == nil
}

// parseArgs turns raw JSON arguments into the untyped value expected by
// CallToolParams. Empty input becomes nil.
func parseArgs(raw json.RawMessage) (any, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, nil
	}
	var v any
	if err := json.Unmarshal(trimmed, &v); err != nil {
		return nil, fmt.Errorf("invalid JSON: %w", err)
	}
	return v, nil
}

// convertResult normalizes a CallToolResult. Priority: tool error → text;
// structured content → JSON; text → JSON when valid, plain text otherwise.
func convertResult(res *mcp.CallToolResult) *ToolResult {
	if res == nil {
		return &ToolResult{}
	}
	if res.IsError {
		return &ToolResult{IsError: true, Text: textContent(res)}
	}
	if res.StructuredContent != nil {
		if b, err := json.Marshal(res.StructuredContent); err == nil {
			return &ToolResult{JSON: json.RawMessage(b)}
		}
	}
	text := textContent(res)
	if text != "" && json.Valid([]byte(text)) {
		return &ToolResult{JSON: json.RawMessage(text)}
	}
	return &ToolResult{Text: text}
}

// textContent concatenates the text blocks of a tool result.
func textContent(res *mcp.CallToolResult) string {
	var b strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	return b.String()
}
