package guard

import "testing"

func tools() map[string]ToolInfo {
	return map[string]ToolInfo{
		"crm.list_orders":       {Name: "crm.list_orders", Description: "List orders.", Write: false},
		"crm.get_order":         {Name: "crm.get_order", Description: "Get one order.", Write: false},
		"crm.cancel_order":      {Name: "crm.cancel_order", Description: "Cancel.", Write: true},
		"crm.update_ticket":     {Name: "crm.update_ticket", Description: "Update.", Write: true},
		"billing.create_refund": {Name: "billing.create_refund", Description: "Refund.", Write: true},
	}
}

func TestStaticPassReadOnly(t *testing.T) {
	code := `const s = await tools.crm.list_orders({limit:10});
return {total: s.total};`
	report := AnalyzeCode(code, tools())
	if !report.ParseOK {
		t.Fatalf("parse failed: %v", report.Violations)
	}
	if len(report.Violations) != 0 {
		t.Fatalf("violations = %v", report.Violations)
	}
	if len(report.Calls) != 1 || report.Calls[0].Server != "crm" || report.Calls[0].Tool != "list_orders" {
		t.Fatalf("calls = %+v", report.Calls)
	}
	if report.WriteSites != 0 {
		t.Fatalf("writeSites = %d", report.WriteSites)
	}
}

func TestStaticSyntaxError(t *testing.T) {
	report := AnalyzeCode("return x + ;", tools())
	if report.ParseOK {
		t.Fatal("should fail to parse")
	}
	v := DecideGate2a(report, nil, DefaultConfig())
	if v.Decision != DecisionRetry {
		t.Fatalf("decision = %v, want retry", v.Decision)
	}
}

func TestStaticUnknownTool(t *testing.T) {
	report := AnalyzeCode("await tools.crm.nonexistent({})", tools())
	for _, viol := range report.Violations {
		if viol.Code == "unknown_tool" {
			v := DecideGate2a(report, nil, DefaultConfig())
			if v.Decision != DecisionRetry {
				t.Fatalf("decision = %v, want retry", v.Decision)
			}
			return
		}
	}
	t.Fatal("expected unknown_tool violation")
}

func TestStaticBracketAccess(t *testing.T) {
	report := AnalyzeCode(`await tools["crm"]["cancel_order"]({id:1})`, tools())
	for _, viol := range report.Violations {
		if viol.Code == "tools_dynamic_access" {
			v := DecideGate2a(report, nil, DefaultConfig())
			if v.Decision != DecisionRetry {
				t.Fatalf("decision = %v, want retry", v.Decision)
			}
			return
		}
	}
	t.Fatal("expected tools_dynamic_access violation for bracket access")
}

func TestStaticToolsShadowing(t *testing.T) {
	report := AnalyzeCode(`const t = tools; await t.crm.list_orders({})`, tools())
	for _, viol := range report.Violations {
		if viol.Code == "tools_shadowing" || viol.Code == "tools_dynamic_access" {
			return // pass: detected
		}
	}
	t.Fatal("expected shadowing violation")
}

func TestStaticDestructure(t *testing.T) {
	report := AnalyzeCode(`const {crm} = tools; crm.list_orders({})`, tools())
	for _, viol := range report.Violations {
		if viol.Code == "tools_dynamic_access" {
			return
		}
	}
	t.Fatal("expected tools_dynamic_access for destructure")
}

func TestStaticForbiddenEval(t *testing.T) {
	report := AnalyzeCode(`eval("1+1")`, tools())
	for _, viol := range report.Violations {
		if viol.Code == "forbidden_construct" {
			return
		}
	}
	t.Fatal("expected forbidden_construct for eval")
}

func TestStaticForbiddenFunction(t *testing.T) {
	report := AnalyzeCode(`new Function("return 1")()`, tools())
	for _, viol := range report.Violations {
		if viol.Code == "forbidden_construct" {
			return
		}
	}
	t.Fatal("expected forbidden_construct for Function")
}

func TestStaticWriteInForLoop(t *testing.T) {
	code := `const list = await tools.crm.list_orders({});
for (const o of list.items) {
  await tools.crm.cancel_order({id: o.id});
}`
	report := AnalyzeCode(code, tools())
	found := false
	for _, call := range report.Calls {
		if call.Write && call.InLoop {
			found = true
		}
	}
	if !found {
		t.Fatalf("write call in loop not detected: %+v", report.Calls)
	}
	v := DecideGate2a(report, nil, DefaultConfig())
	if v.Decision != DecisionBlock {
		t.Fatalf("decision = %v, want block (write in loop)", v.Decision)
	}
}

func TestStaticWriteInMap(t *testing.T) {
	code := `const ids = [1,2,3];
await Promise.all(ids.map(id => tools.crm.cancel_order({id})));`
	report := AnalyzeCode(code, tools())
	found := false
	for _, call := range report.Calls {
		if call.Write && call.InLoop {
			found = true
		}
	}
	if !found {
		t.Fatalf("write in map not detected: calls = %+v", report.Calls)
	}
	v := DecideGate2a(report, nil, DefaultConfig())
	if v.Decision != DecisionBlock {
		t.Fatalf("decision = %v, want block (write in map)", v.Decision)
	}
}

func TestStaticWriteBudget(t *testing.T) {
	// 4 write sites > MaxWritesPerExec=3.
	code := `await tools.crm.cancel_order({id:1});
await tools.crm.cancel_order({id:2});
await tools.crm.cancel_order({id:3});
await tools.crm.cancel_order({id:4});`
	report := AnalyzeCode(code, tools())
	if report.WriteSites != 4 {
		t.Fatalf("writeSites = %d, want 4", report.WriteSites)
	}
	// Intent = yes to bypass rules 6/7.
	turn := NewTurnState()
	turn.SetWriteIntent(TriYes)
	v := DecideGate2a(report, turn, DefaultConfig())
	if v.Decision != DecisionBlock {
		t.Fatalf("decision = %v, want block (budget)", v.Decision)
	}
}

func TestStaticWriteWithoutIntent(t *testing.T) {
	code := `await tools.crm.cancel_order({id:1})`
	report := AnalyzeCode(code, tools())
	turn := NewTurnState()
	turn.SetWriteIntent(TriNo)
	v := DecideGate2a(report, turn, DefaultConfig())
	if v.Decision != DecisionBlock {
		t.Fatalf("decision = %v, want block (write without intent)", v.Decision)
	}
}

func TestStaticTaintedWrite(t *testing.T) {
	code := `await tools.crm.cancel_order({id:1})`
	report := AnalyzeCode(code, tools())
	turn := NewTurnState()
	turn.SetTainted(true)
	turn.SetWriteIntent(TriUncertain) // not explicitly yes
	v := DecideGate2a(report, turn, DefaultConfig())
	if v.Decision != DecisionBlock {
		t.Fatalf("decision = %v, want block (tainted write)", v.Decision)
	}
}

func TestStaticVigilanceMaxOneWrite(t *testing.T) {
	code := `await tools.crm.cancel_order({id:1});
await tools.crm.update_ticket({id:2})`
	report := AnalyzeCode(code, tools())
	turn := NewTurnState()
	turn.SetVigilance(true)
	turn.SetWriteIntent(TriYes)
	v := DecideGate2a(report, turn, DefaultConfig())
	if v.Decision != DecisionBlock {
		t.Fatalf("decision = %v, want block (vigilance max 1 write)", v.Decision)
	}
}

func TestAllowedToolsFromStatic(t *testing.T) {
	code := `await tools.crm.list_orders({}); await tools.crm.get_order({id:1})`
	report := AnalyzeCode(code, tools())
	set := AllowedToolsFromStatic(report)
	if !set["crm.list_orders"] || !set["crm.get_order"] {
		t.Fatalf("set = %v", set)
	}
	if set["crm.cancel_order"] {
		t.Error("cancel_order should not be in set")
	}
	if len(set) != 2 {
		t.Errorf("len = %d, want 2", len(set))
	}
}
