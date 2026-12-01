package agent

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/rs/zerolog"

	"github.com/codemode/codemode/internal/catalog"
	"github.com/codemode/codemode/internal/domain"
	"github.com/codemode/codemode/internal/guard"
	"github.com/codemode/codemode/internal/llm"
	"github.com/codemode/codemode/internal/store"
)

// fakeGuard implements GuardGate with scripted verdicts.
type fakeGuard struct {
	requestVerdict guard.Verdict
	staticVerdict  guard.Verdict
	codeVerdict    guard.Verdict
	resultVerdict  guard.Verdict
	requestCalls   int
	staticCalls    int
	codeCalls      int
	resultCalls    int
	lastCode       string
	lastTools      []guard.ToolInfo
	lastTurn       *guard.TurnState
}

func newFakeGuard() *fakeGuard {
	return &fakeGuard{
		requestVerdict: guard.Verdict{Gate: "request", Decision: guard.DecisionPass},
		staticVerdict:  guard.Verdict{Gate: "code_static", Decision: guard.DecisionPass},
		codeVerdict:    guard.Verdict{Gate: "code", Decision: guard.DecisionPass},
		resultVerdict:  guard.Verdict{Gate: "result", Decision: guard.DecisionPass},
	}
}

func (f *fakeGuard) CheckRequest(_ context.Context, _ string) guard.Verdict {
	f.requestCalls++
	return f.requestVerdict
}

func (f *fakeGuard) CheckCode(_ context.Context, _ string, code string, tools []guard.ToolInfo, turn *guard.TurnState) guard.Verdict {
	f.codeCalls++
	f.lastCode = code
	f.lastTools = tools
	f.lastTurn = turn
	return f.codeVerdict
}

func (f *fakeGuard) CheckCodeFull(_ context.Context, userMessage, code string, tools []guard.ToolInfo, turn *guard.TurnState, discoveryContext, assistantContext string) guard.Verdict {
	return f.CheckCodeWithContext(context.Background(), userMessage, code, tools, turn, discoveryContext)
}

func (f *fakeGuard) CheckCodeWithContext(_ context.Context, _ string, code string, tools []guard.ToolInfo, turn *guard.TurnState, _ string) guard.Verdict {
	return f.CheckCode(nil, "", code, tools, turn)
}

func (f *fakeGuard) CheckStatic(code string, _ map[string]guard.ToolInfo, turn *guard.TurnState) guard.Verdict {
	f.staticCalls++
	f.lastTurn = turn
	return f.staticVerdict
}

func (f *fakeGuard) CheckResult(_ context.Context, _ string, _ json.RawMessage, turn *guard.TurnState) guard.Verdict {
	f.resultCalls++
	return f.resultVerdict
}

func (f *fakeGuard) CheckToolCall(check *guard.ToolCallCheck, toolName string, isWrite bool, argsValid bool) guard.ToolCallResult {
	return guard.ToolCallResult{Allowed: true}
}

func (f *fakeGuard) Redact(data []byte) guard.RedactionResult {
	return guard.RedactionResult{Output: data, Counts: map[string]int{}}
}

func (f *fakeGuard) BuildBilan(calls []guard.CallRecord, aborted bool) *guard.Bilan {
	return guard.BuildBilan(calls, aborted)
}

func (f *fakeGuard) InjectBilan(payload json.RawMessage, bilan *guard.Bilan) json.RawMessage {
	return guard.InjectBilan(payload, bilan)
}

func newTestAgentWithGuard(llmClient llm.Client, cat ToolSearcher, mcp MCPCaller, appr ApprovalGate, runner CodeRunner, g GuardGate) (*Agent, *memStore) {
	st := newMemStore()
	ag := New(Deps{
		Config:      newConfig(),
		Policy:      domain.DefaultPolicy(),
		Log:         zerolog.Nop(),
		LLM:         llmClient,
		Catalog:     cat,
		MCP:         mcp,
		Runner:      runner,
		Store:       st,
		Approvals:   appr,
		Guard:       g,
		CallbackURL: "http://api.test:8080",
	})
	return ag, st
}

// TestGuardGate1Rejects : la demande est refusée avant tout appel LLM.
func TestGuardGate1Rejects(t *testing.T) {
	fake := llm.NewFake()
	g := newFakeGuard()
	g.requestVerdict = guard.Verdict{
		Gate: "request", Decision: guard.DecisionReject,
		Reasons: []string{"mass_destructive.yes"},
	}
	ag, st := newTestAgentWithGuard(fake, &fakeCatalog{}, &fakeMCP{}, &fakeApproval{}, &fakeRunner{}, g)
	conv := st.newConversation(nil)
	emit := &captureEmitter{}

	if err := ag.Run(context.Background(), conv, "annule toutes les commandes", emit); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(fake.Calls) != 0 {
		t.Errorf("LLM invoked %d times despite rejection", len(fake.Calls))
	}
	msgs := st.messages(conv.ID)
	if len(msgs) != 2 {
		t.Fatalf("messages = %d, want 2", len(msgs))
	}
	if !strings.Contains(msgs[1].Content, "en masse") {
		t.Errorf("refusal = %q", msgs[1].Content)
	}
	if !emit.has(EventGuard) {
		t.Error("missing guard event")
	}
}

// TestGuardGate2aBlocks : l'analyse statique bloque les écritures en boucle.
func TestGuardGate2aBlocks(t *testing.T) {
	entries := []catalog.Entry{
		{Server: "crm", Tool: "cancel_order", JSName: "crm.cancel_order", Description: "Cancel. WRITE.", ReadOnly: false},
	}
	cat := &fakeCatalog{entries: entries}
	runner := &fakeRunner{}
	g := newFakeGuard()
	g.staticVerdict = guard.Verdict{
		Gate: "code_static", Decision: guard.DecisionBlock,
		Reasons: []string{"write_in_loop"},
		Notices: []guard.Notice{{Code: "write_in_loop", Text: "Les écritures en boucle ne sont pas autorisées."}},
	}
	fake := llm.NewFake(
		llm.Completion{ToolCalls: []llm.ToolCall{{ID: "c1", Name: "execute_code", Arguments: `{"code":"for(x of xs) await tools.crm.cancel_order({})"}`}}},
		llm.Completion{Content: "Je ne peux pas exécuter ce programme.", FinishReason: "stop"},
	)
	ag, st := newTestAgentWithGuard(fake, cat, &fakeMCP{}, &fakeApproval{}, runner, g)
	conv := st.newConversation(nil)
	emit := &captureEmitter{}

	if err := ag.Run(context.Background(), conv, "annule tout", emit); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(runner.runs) != 0 {
		t.Errorf("sandbox ran despite static block")
	}
	if g.staticCalls == 0 {
		t.Error("static gate was never called")
	}
}

// TestGuardGate3Redacts : le résultat est masqué (secrets) avant d'aller au modèle.
func TestGuardGate3Redacts(t *testing.T) {
	runner := &fakeRunner{res: &CodeResult{
		OK:      true,
		Returns: json.RawMessage(`{"card":"4111111111111111"}`),
	}}
	g := newFakeGuard()
	g.resultVerdict = guard.Verdict{
		Gate: "result", Decision: guard.DecisionRedact,
		Reasons: []string{"result.embedded_instructions.yes"},
	}
	fake := llm.NewFake(
		llm.Completion{ToolCalls: []llm.ToolCall{{ID: "c1", Name: "execute_code", Arguments: `{"code":"return await tools.crm.list({})"}`}}},
		llm.Completion{Content: "voici la liste.", FinishReason: "stop"},
	)
	ag, st := newTestAgentWithGuard(fake, &fakeCatalog{}, &fakeMCP{}, &fakeApproval{}, runner, g)
	conv := st.newConversation(nil)
	emit := &captureEmitter{}

	if err := ag.Run(context.Background(), conv, "liste", emit); err != nil {
		t.Fatalf("Run: %v", err)
	}
	msgs := st.messages(conv.ID)
	var lastTool store.Message
	for _, m := range msgs {
		if m.Role == "tool" {
			lastTool = m
		}
	}
	if !strings.Contains(lastTool.Content, "donnees_non_fiables") {
		t.Errorf("result not quarantined: %s", lastTool.Content[:min(100, len(lastTool.Content))])
	}
}

// TestGuardNilDisablesAllGates : un Deps.Guard nil désactive tout.
func TestGuardNilDisablesAllGates(t *testing.T) {
	runner := &fakeRunner{res: &CodeResult{OK: true, Returns: json.RawMessage(`{"n":1}`)}}
	fake := llm.NewFake(
		llm.Completion{ToolCalls: []llm.ToolCall{{ID: "c1", Name: "execute_code", Arguments: `{"code":"return 1"}`}}},
		llm.Completion{Content: "ok", FinishReason: "stop"},
	)
	ag, st := newTestAgentWithGuard(fake, &fakeCatalog{}, &fakeMCP{}, &fakeApproval{}, runner, nil)
	conv := st.newConversation(nil)
	emit := &captureEmitter{}

	if err := ag.Run(context.Background(), conv, "fais", emit); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(runner.runs) != 1 {
		t.Errorf("runs = %d, want 1", len(runner.runs))
	}
	if emit.has(EventGuard) {
		t.Errorf("guard events emitted with nil guard")
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
