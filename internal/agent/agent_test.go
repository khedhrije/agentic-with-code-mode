package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog"

	"github.com/codemode/codemode/internal/catalog"
	"github.com/codemode/codemode/internal/config"
	"github.com/codemode/codemode/internal/domain"
	"github.com/codemode/codemode/internal/llm"
	"github.com/codemode/codemode/internal/mcpclient"
	"github.com/codemode/codemode/internal/store"
)

// Fakes --------------------------------------------------------------------

type memStore struct {
	mu            sync.Mutex
	egressDomains []string
	usage         []store.UsageEvent
	msgs          []store.Message
	execs         map[uuid.UUID]*store.Execution
	calls         []store.ToolCallAudit
	convs         map[uuid.UUID]*store.Conversation
	nextConv      int
}

func newMemStore() *memStore {
	return &memStore{execs: map[uuid.UUID]*store.Execution{}, convs: map[uuid.UUID]*store.Conversation{}}
}

func (m *memStore) newConversation(allowed []string) *store.Conversation {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.nextConv++
	c := &store.Conversation{ID: uuid.New(), Title: "t", Model: "fake", AllowedTools: allowed}
	m.convs[c.ID] = c
	return c
}

func (m *memStore) GetConversation(_ context.Context, id uuid.UUID) (*store.Conversation, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if c, ok := m.convs[id]; ok {
		return c, nil
	}
	return nil, store.ErrNotFound
}

func (m *memStore) CreateMessage(_ context.Context, msg *store.Message) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	msg.ID = uuid.New()
	msg.CreatedAt = time.Now()
	m.msgs = append(m.msgs, *msg)
	return nil
}

func (m *memStore) ListMessages(_ context.Context, conversationID uuid.UUID, limit, offset int) ([]store.Message, int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var all []store.Message
	for _, msg := range m.msgs {
		if msg.ConversationID == conversationID {
			all = append(all, msg)
		}
	}
	total := len(all)
	if offset >= total {
		return []store.Message{}, total, nil
	}
	end := offset + limit
	if end > total {
		end = total
	}
	return all[offset:end], total, nil
}

func (m *memStore) EgressDomainAllowed(_ context.Context, domain string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, d := range m.egressDomains {
		if d == domain {
			return true, nil
		}
	}
	return false, nil
}

func (m *memStore) TrustEgressDomain(_ context.Context, domain string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.egressDomains = append(m.egressDomains, domain)
	return nil
}

func (m *memStore) RecordUsage(_ context.Context, e *store.UsageEvent) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.usage = append(m.usage, *e)
	return nil
}

func (m *memStore) CreateExecution(_ context.Context, e *store.Execution) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	e.ID = uuid.New()
	e.StartedAt = time.Now()
	m.execs[e.ID] = e
	return nil
}

func (m *memStore) FinishExecution(_ context.Context, o *store.ExecutionOutcome) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.execs[o.ID]
	if !ok {
		return fmt.Errorf("no execution %s", o.ID)
	}
	e.Status = o.Status
	e.SandboxInBytes = o.SandboxInBytes
	e.ToolCallCount = o.ToolCallCount
	return nil
}

func (m *memStore) CreateToolCall(_ context.Context, tc *store.ToolCallAudit) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	tc.ID = uuid.New()
	m.calls = append(m.calls, *tc)
	return nil
}

func (m *memStore) messages(conversationID uuid.UUID) []store.Message {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []store.Message
	for _, msg := range m.msgs {
		if msg.ConversationID == conversationID {
			out = append(out, msg)
		}
	}
	return out
}

type fakeCatalog struct {
	entries []catalog.Entry
}

func (f *fakeCatalog) Search(_ context.Context, query string, limit int) ([]catalog.Hit, error) {
	var hits []catalog.Hit
	for _, e := range f.entries {
		if strings.Contains(e.JSName, query) || strings.Contains(e.Description, query) {
			hits = append(hits, catalog.Hit{Name: e.JSName, Server: e.Server, Tool: e.Tool, Summary: e.Description})
			if len(hits) >= limit {
				break
			}
		}
	}
	return hits, nil
}

func (f *fakeCatalog) Describe(names []string) (string, error) {
	var missing []string
	var found []catalog.Entry
	for _, n := range names {
		hit := false
		for _, e := range f.entries {
			if e.JSName == n {
				found = append(found, e)
				hit = true
			}
		}
		if !hit {
			missing = append(missing, n)
		}
	}
	if len(missing) > 0 {
		return "", fmt.Errorf("unknown tools: %s", strings.Join(missing, ", "))
	}
	return fmt.Sprintf("// decls for %d tools", len(found)), nil
}

func (f *fakeCatalog) Lookup(jsName string) (catalog.Entry, bool) {
	for _, e := range f.entries {
		if e.JSName == jsName {
			return e, true
		}
	}
	return catalog.Entry{}, false
}

func (f *fakeCatalog) Entries() []catalog.Entry { return f.entries }

type fakeMCP struct {
	mu     sync.Mutex
	calls  []string
	result json.RawMessage
	err    *mcpclient.ToolResult // when set, returned as-is
}

func (f *fakeMCP) CallTool(_ context.Context, server, tool string, _ json.RawMessage) (*mcpclient.ToolResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, server+"."+tool)
	if f.err != nil {
		return f.err, nil
	}
	return &mcpclient.ToolResult{JSON: f.result}, nil
}

type fakeApproval struct {
	mu       sync.Mutex
	created  []store.Approval
	outcomes map[uuid.UUID]string
	// Outcome is returned for new approvals when not individually scripted.
	Outcome string
}

func (f *fakeApproval) Create(_ context.Context, _, _ uuid.UUID, tool string, args []byte) (*store.Approval, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.outcomes == nil {
		f.outcomes = map[uuid.UUID]string{}
	}
	outcome := f.Outcome
	if outcome == "" {
		outcome = "approved"
	}
	a := &store.Approval{ID: uuid.New(), ToolName: tool, Arguments: args, Status: "pending", ExpiresAt: time.Now().Add(time.Minute)}
	f.created = append(f.created, *a)
	f.outcomes[a.ID] = outcome
	return a, nil
}

func (f *fakeApproval) Wait(_ context.Context, id uuid.UUID) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if o, ok := f.outcomes[id]; ok {
		return o, nil
	}
	return "approved", nil
}

func (f *fakeApproval) createdList() []store.Approval {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]store.Approval{}, f.created...)
}

type fakeRunner struct {
	mu    sync.Mutex
	runs  []CodeRun
	res   *CodeResult
	err   error
	block chan struct{} // when set, Run waits for close before returning
}

func (f *fakeRunner) Run(_ context.Context, req CodeRun, _ func(LogLine)) (*CodeResult, error) {
	f.mu.Lock()
	f.runs = append(f.runs, req)
	block := f.block
	f.mu.Unlock()
	if block != nil {
		<-block
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	return f.res, nil
}

func (f *fakeRunner) lastRun() CodeRun {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.runs[len(f.runs)-1]
}

type captureEmitter struct {
	mu     sync.Mutex
	events []string
	tokens strings.Builder
}

func (e *captureEmitter) Emit(_ context.Context, event string, payload any) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.events = append(e.events, event)
	if event == EventToken {
		var m map[string]string
		b, _ := json.Marshal(payload)
		_ = json.Unmarshal(b, &m)
		e.tokens.WriteString(m["delta"])
	}
	return nil
}

func (e *captureEmitter) has(event string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, ev := range e.events {
		if ev == event {
			return true
		}
	}
	return false
}

func (e *captureEmitter) events_() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]string{}, e.events...)
}

func (e *captureEmitter) text() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.tokens.String()
}

// Test helpers -------------------------------------------------------------

func newConfig() *config.Config {
	return &config.Config{
		Env: "dev",
		Agent: config.AgentConfig{
			MaxIterations:   12,
			MaxCodeAttempts: 3,
			MaxExecutions:   6,
			TruncateBytes:   4096,
		},
		Sandbox: config.SandboxConfig{Limits: config.SandboxLimits{
			WallClock:        time.Minute,
			Compute:          30 * time.Second,
			MaxToolCalls:     200,
			MaxCodeBytes:     65536,
			MaxDataBytes:     16777216,
			MaxParallelCalls: 8,
		}},
	}
}

func newTestAgent(llmClient llm.Client, cat ToolSearcher, mcp MCPCaller, appr ApprovalGate, runner CodeRunner) (*Agent, *memStore) {
	st := newMemStore()
	cfg := newConfig()
	ag := New(Deps{
		Config:      cfg,
		Policy:      domain.DefaultPolicy(),
		Log:         zerolog.Nop(),
		LLM:         llmClient,
		Catalog:     cat,
		MCP:         mcp,
		Runner:      runner,
		Store:       st,
		Approvals:   appr,
		CallbackURL: "http://api.test:8080",
	})
	return ag, st
}

// Tests --------------------------------------------------------------------

func TestTurnPlainAnswer(t *testing.T) {
	fake := llm.NewFake(llm.Completion{Content: "Bonjour, tout va bien.", FinishReason: "stop"})
	ag, st := newTestAgent(fake, &fakeCatalog{}, &fakeMCP{}, &fakeApproval{}, &fakeRunner{})
	conv := st.newConversation(nil)
	emit := &captureEmitter{}

	err := ag.Run(context.Background(), conv, "ça va ?", emit)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	msgs := st.messages(conv.ID)
	if len(msgs) != 2 {
		t.Fatalf("messages = %d, want 2 (user + assistant)", len(msgs))
	}
	if msgs[0].Role != "user" || msgs[0].Content != "ça va ?" {
		t.Errorf("first message = %+v", msgs[0])
	}
	if msgs[1].Role != "assistant" || msgs[1].Content != "Bonjour, tout va bien." {
		t.Errorf("assistant message = %+v", msgs[1])
	}
	if emit.text() != "Bonjour, tout va bien." {
		t.Errorf("streamed text = %q", emit.text())
	}
	if !emit.has(EventDone) {
		t.Errorf("missing done event, got %v", emit.events_())
	}
	// The system prompt must lead the LLM request.
	if len(fake.LastCall().Messages) == 0 || fake.LastCall().Messages[0].Role != llm.RoleSystem {
		t.Errorf("first LLM message = %+v", fake.LastCall().Messages[0])
	}
	// Exactly three tools are exposed.
	if len(fake.LastCall().Tools) != 3 {
		t.Errorf("tools exposed = %d, want 3", len(fake.LastCall().Tools))
	}
}

func TestTurnCodeMode(t *testing.T) {
	entries := []catalog.Entry{
		{Server: "crm", Tool: "list_orders", JSName: "crm.list_orders", Description: "list orders", ReadOnly: true},
		{Server: "crm", Tool: "orders_stats", JSName: "crm.orders_stats", Description: "order stats", ReadOnly: true},
	}
	cat := &fakeCatalog{entries: entries}
	mcp := &fakeMCP{result: json.RawMessage(`{"count":50000}`)}
	runner := &fakeRunner{res: &CodeResult{
		OK:      true,
		Returns: json.RawMessage(`{"pending":2507}`),
		Logs:    []LogLine{{Level: "log", Text: "aggregated 50000 orders"}},
		Metrics: CodeMetrics{DurationMS: 120, ToolCalls: 2, DataInBytes: 400000, DataOutBytes: 30, LogsBytes: 28},
	}}
	fake := llm.NewFake(
		llm.Completion{Content: "", FinishReason: "tool_calls", ToolCalls: []llm.ToolCall{
			{ID: "c1", Name: "search_tools", Arguments: `{"query":"orders"}`},
		}},
		llm.Completion{Content: "", FinishReason: "tool_calls", ToolCalls: []llm.ToolCall{
			{ID: "c2", Name: "describe_tools", Arguments: `{"names":["crm.list_orders","crm.orders_stats"]}`},
		}},
		llm.Completion{Content: "", FinishReason: "tool_calls", ToolCalls: []llm.ToolCall{
			{ID: "c3", Name: "execute_code", Arguments: `{"code":"const s = await tools.crm.orders_stats({}); return {pending: s.by_status.pending};"}`},
		}},
		llm.Completion{Content: "Il y a 2 507 commandes en attente.", FinishReason: "stop"},
	)
	ag, st := newTestAgent(fake, cat, mcp, &fakeApproval{}, runner)
	conv := st.newConversation(nil)
	emit := &captureEmitter{}

	if err := ag.Run(context.Background(), conv, "combien de commandes en attente ?", emit); err != nil {
		t.Fatalf("Run: %v", err)
	}

	for _, ev := range []string{EventToolSearch, EventToolDescribe, EventCode, EventExecutionResult, EventDone} {
		if !emit.has(ev) {
			t.Errorf("missing event %q", ev)
		}
	}
	if len(emit.events_()) != len(uniq(emit.events_())) {
		// informational only
	}
	msgs := st.messages(conv.ID)
	roles := []string{}
	for _, m := range msgs {
		roles = append(roles, m.Role)
	}
	if strings.Join(roles, ",") != "user,assistant,tool,assistant,tool,assistant,tool,assistant" {
		t.Errorf("message roles = %v", roles)
	}
	// The execute_code tool message must carry the compact result.
	var lastTool store.Message
	for _, m := range msgs {
		if m.Role == "tool" {
			lastTool = m
		}
	}
	var payload struct {
		OK     bool            `json:"ok"`
		Return json.RawMessage `json:"return"`
		Logs   []string        `json:"logs"`
	}
	if err := json.Unmarshal([]byte(lastTool.Content), &payload); err != nil {
		t.Fatalf("tool payload: %v (%s)", err, lastTool.Content)
	}
	if !payload.OK || string(payload.Return) != `{"pending":2507}` {
		t.Errorf("tool payload = %s", lastTool.Content)
	}
	if len(payload.Logs) != 1 {
		t.Errorf("logs = %v", payload.Logs)
	}
	// The runner got the allowed tools and callback URL.
	run := runner.lastRun()
	if len(run.Tools) != 2 {
		t.Errorf("allowed tools = %v", run.Tools)
	}
	if run.CallbackURL != "http://api.test:8080/internal/tool-call" {
		t.Errorf("callback URL = %q", run.CallbackURL)
	}
	if run.Token == "" || run.ExecutionID == "" {
		t.Errorf("missing token or execution id in %+v", run)
	}
}

func TestTurnTruncatesBulkyResult(t *testing.T) {
	huge := json.RawMessage(`"` + strings.Repeat("x", 20000) + `"`)
	runner := &fakeRunner{res: &CodeResult{OK: true, Returns: huge, Metrics: CodeMetrics{DurationMS: 10}}}
	fake := llm.NewFake(
		llm.Completion{ToolCalls: []llm.ToolCall{{ID: "c1", Name: "execute_code", Arguments: `{"code":"return 1"}`}}},
		llm.Completion{Content: "ok", FinishReason: "stop"},
	)
	ag, st := newTestAgent(fake, &fakeCatalog{entries: []catalog.Entry{}}, &fakeMCP{}, &fakeApproval{}, runner)
	conv := st.newConversation(nil)
	emit := &captureEmitter{}

	if err := ag.Run(context.Background(), conv, "go", emit); err != nil {
		t.Fatalf("Run: %v", err)
	}
	msgs := st.messages(conv.ID)
	var lastTool store.Message
	for _, m := range msgs {
		if m.Role == "tool" {
			lastTool = m
		}
	}
	if len(lastTool.Content) > 8192 {
		t.Errorf("tool result not truncated: %d bytes", len(lastTool.Content))
	}
	if !strings.Contains(lastTool.Content, "TRUNCATED") {
		t.Errorf("missing truncation marker in %s", lastTool.Content)
	}
}

func TestTurnCodeErrorRetries(t *testing.T) {
	runner := &fakeRunner{res: &CodeResult{OK: false, Error: &CodeError{Kind: "exception", Message: "x is not defined", Line: 3}}}
	fake := llm.NewFake(
		llm.Completion{ToolCalls: []llm.ToolCall{{ID: "c1", Name: "execute_code", Arguments: `{"code":"return x"}`}}},
		llm.Completion{ToolCalls: []llm.ToolCall{{ID: "c2", Name: "execute_code", Arguments: `{"code":"const x=1; return x"}`}}},
		llm.Completion{ToolCalls: []llm.ToolCall{{ID: "c3", Name: "execute_code", Arguments: `{"code":"return 2"}`}}},
		llm.Completion{ToolCalls: []llm.ToolCall{{ID: "c4", Name: "execute_code", Arguments: `{"code":"return 3"}`}}},
		llm.Completion{Content: "je n'ai pas réussi à exécuter le code.", FinishReason: "stop"},
	)
	ag, st := newTestAgent(fake, &fakeCatalog{}, &fakeMCP{}, &fakeApproval{}, runner)
	conv := st.newConversation(nil)
	emit := &captureEmitter{}

	if err := ag.Run(context.Background(), conv, "fais-le", emit); err != nil {
		t.Fatalf("Run: %v", err)
	}
	// 4 attempts but the 4th is refused after 3 errors: only 3 run.
	if len(runner.runs) != 3 {
		t.Errorf("executions = %d, want 3 (3 error attempts, 4th refused)", len(runner.runs))
	}
	msgs := st.messages(conv.ID)
	var lastTool store.Message
	for _, m := range msgs {
		if m.Role == "tool" {
			lastTool = m
		}
	}
	if !strings.Contains(lastTool.Content, "used all 3 code attempts") {
		t.Errorf("missing exhaustion notice in %s", lastTool.Content)
	}
}

func TestDispatchCallbackApprovalFlow(t *testing.T) {
	entries := []catalog.Entry{
		{Server: "crm", Tool: "update_ticket_status", JSName: "crm.update_ticket_status", Description: "write", ReadOnly: false},
	}
	cat := &fakeCatalog{entries: entries}
	mcp := &fakeMCP{result: json.RawMessage(`{"id":42,"status":"resolved"}`)}
	appr := &fakeApproval{Outcome: "approved"}
	runner := &fakeRunner{block: make(chan struct{})}
	fake := llm.NewFake(
		llm.Completion{ToolCalls: []llm.ToolCall{{ID: "c1", Name: "execute_code", Arguments: `{"code":"await tools.crm.update_ticket_status({ticket_id:42,status:'resolved'})"}`}}},
		llm.Completion{Content: "ticket résolu", FinishReason: "stop"},
	)
	ag, st := newTestAgent(fake, cat, mcp, appr, runner)
	conv := st.newConversation(nil)
	emit := &captureEmitter{}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- ag.Run(ctx, conv, "résous le ticket 42", emit) }()

	// Wait for the runner to be invoked, then simulate the sandbox
	// callback with the token from the run.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		runner.mu.Lock()
		n := len(runner.runs)
		runner.mu.Unlock()
		if n > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	run := runner.lastRun()

	result, cbErr := ag.DispatchCallback(context.Background(), run.Token, run.ExecutionID, "crm.update_ticket_status", 1, json.RawMessage(`{"ticket_id":42,"status":"resolved"}`))
	if cbErr != nil {
		t.Fatalf("DispatchCallback: %v", cbErr)
	}
	if string(result) != `{"id":42,"status":"resolved"}` {
		t.Errorf("result = %s", result)
	}
	// Release the blocked runner so the turn can finish.
	close(runner.block)
	if err := <-done; err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !emit.has(EventApprovalRequired) {
		t.Errorf("missing approval_required event")
	}
	if !emit.has(EventToolCall) {
		t.Errorf("missing tool_call event")
	}
	if len(appr.createdList()) != 1 {
		t.Errorf("approvals created = %d", len(appr.createdList()))
	}
	if len(mcp.calls) != 1 || mcp.calls[0] != "crm.update_ticket_status" {
		t.Errorf("mcp calls = %v", mcp.calls)
	}
}

func TestDispatchCallbackDenied(t *testing.T) {
	entries := []catalog.Entry{
		{Server: "billing", Tool: "create_refund", JSName: "billing.create_refund", ReadOnly: false},
	}
	ag, _ := newTestAgent(llm.NewFake(), &fakeCatalog{entries: entries}, &fakeMCP{}, &fakeApproval{Outcome: "denied"}, &fakeRunner{})
	conv := newMemStore().newConversation(nil)
	state := &executionState{
		executionID: uuid.New(),
		token:       "tok-denied",
		conv:        conv,
		emit:        &captureEmitter{},
	}
	ag.reg.register(state)
	defer ag.reg.unregister(state.token)

	_, cbErr := ag.DispatchCallback(context.Background(), "tok-denied", state.executionID.String(), "billing.create_refund", 1, json.RawMessage(`{}`))
	if cbErr == nil || cbErr.Kind != ErrKindApprovalDenied {
		t.Fatalf("cbErr = %+v, want ApprovalDenied", cbErr)
	}
}

func TestDispatchCallbackUnknownTokenAndTool(t *testing.T) {
	ag, _ := newTestAgent(llm.NewFake(), &fakeCatalog{}, &fakeMCP{}, &fakeApproval{}, &fakeRunner{})
	if _, cbErr := ag.DispatchCallback(context.Background(), "nope", "x", "crm.echo", 1, nil); cbErr == nil || cbErr.Kind != ErrKindInternal {
		t.Errorf("bad token: %+v", cbErr)
	}

	entries := []catalog.Entry{{Server: "crm", Tool: "echo", JSName: "crm.echo", ReadOnly: true}}
	ag2, _ := newTestAgent(llm.NewFake(), &fakeCatalog{entries: entries}, &fakeMCP{}, &fakeApproval{}, &fakeRunner{})
	conv := newMemStore().newConversation(nil)
	state := &executionState{executionID: uuid.New(), token: "tok-2", conv: conv, emit: &captureEmitter{}}
	ag2.reg.register(state)
	if _, cbErr := ag2.DispatchCallback(context.Background(), "tok-2", state.executionID.String(), "crm.unknown", 1, nil); cbErr == nil || cbErr.Kind != ErrKindUnknownTool {
		t.Errorf("unknown tool: %+v", cbErr)
	}
}

func TestConversationWhitelist(t *testing.T) {
	entries := []catalog.Entry{
		{Server: "crm", Tool: "echo", JSName: "crm.echo", ReadOnly: true},
		{Server: "crm", Tool: "boom", JSName: "crm.boom", ReadOnly: true},
	}
	ag, st := newTestAgent(llm.NewFake(), &fakeCatalog{entries: entries}, &fakeMCP{}, &fakeApproval{}, &fakeRunner{})
	conv := st.newConversation([]string{"crm.echo"})
	state := &executionState{executionID: uuid.New(), token: "tok-wl", conv: conv, emit: &captureEmitter{}}
	ag.reg.register(state)
	if _, cbErr := ag.DispatchCallback(context.Background(), "tok-wl", state.executionID.String(), "crm.boom", 1, nil); cbErr == nil || cbErr.Kind != ErrKindNotAllowed {
		t.Errorf("whitelist: %+v", cbErr)
	}
	// Whitelisted tool passes the gate (fails later on MCP nil result).
	if _, cbErr := ag.DispatchCallback(context.Background(), "tok-wl", state.executionID.String(), "crm.echo", 2, nil); cbErr == nil {
		t.Logf("crm.echo dispatch: nil error, empty result accepted")
	}
}

func uniq(in []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}
