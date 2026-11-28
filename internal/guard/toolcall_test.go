package guard

import "testing"

func newCheck(staticTools map[string]bool, turn *TurnState, hourly *HourlyWriteBudget, writeCount, readCount int) *ToolCallCheck {
	return &ToolCallCheck{
		Config:         DefaultConfig(),
		StaticToolSet:  staticTools,
		Turn:           turn,
		HourlyBudget:   hourly,
		ExecWriteCount: writeCount,
		ExecReadCount:  readCount,
	}
}

func TestToolNotInProgram(t *testing.T) {
	static := map[string]bool{"crm.list_orders": true}
	check := newCheck(static, nil, nil, 0, 0)
	result := check.Check("crm.cancel_order", true, true)
	if result.Allowed {
		t.Fatal("should refuse: tool not in static set")
	}
	if result.Reason != "tool_not_in_program" {
		t.Errorf("reason = %s", result.Reason)
	}
	if !result.StopExec {
		t.Error("should stop execution (security escalation)")
	}
}

func TestToolInProgram(t *testing.T) {
	static := map[string]bool{"crm.list_orders": true}
	check := newCheck(static, nil, nil, 0, 0)
	result := check.Check("crm.list_orders", false, true)
	if !result.Allowed {
		t.Fatalf("should allow: reason=%s", result.Reason)
	}
}

func TestInvalidArgs(t *testing.T) {
	static := map[string]bool{"crm.list_orders": true}
	check := newCheck(static, nil, nil, 0, 0)
	result := check.Check("crm.list_orders", false, false)
	if result.Allowed {
		t.Fatal("should refuse: invalid args")
	}
	if result.Reason != "invalid_args" {
		t.Errorf("reason = %s", result.Reason)
	}
}

func TestWriteBudgetExec(t *testing.T) {
	static := map[string]bool{"crm.cancel_order": true}
	// 3 writes already done (default max = 3).
	check := newCheck(static, nil, nil, 3, 0)
	result := check.Check("crm.cancel_order", true, true)
	if result.Allowed {
		t.Fatal("should refuse: exec write budget exceeded")
	}
	if result.Reason != "write_budget_exceeded" {
		t.Errorf("reason = %s", result.Reason)
	}
}

func TestWriteBudgetVigilance(t *testing.T) {
	static := map[string]bool{"crm.cancel_order": true}
	turn := NewTurnState()
	turn.SetVigilance(true)
	// 1 write already done (vigilance max = 1).
	check := newCheck(static, turn, nil, 1, 0)
	result := check.Check("crm.cancel_order", true, true)
	if result.Allowed {
		t.Fatal("should refuse: vigilance write budget (max 1)")
	}
}

func TestWriteBudgetTurn(t *testing.T) {
	static := map[string]bool{"crm.cancel_order": true}
	turn := NewTurnState()
	for i := 0; i < 5; i++ {
		turn.IncrementWrites()
	}
	// Turn budget reached (5).
	check := newCheck(static, turn, nil, 0, 0)
	result := check.Check("crm.cancel_order", true, true)
	if result.Allowed {
		t.Fatal("should refuse: turn write budget")
	}
	if result.Reason != "write_budget_turn_exceeded" {
		t.Errorf("reason = %s", result.Reason)
	}
}

func TestWriteBudgetHourly(t *testing.T) {
	static := map[string]bool{"crm.cancel_order": true}
	hourly := NewHourlyWriteBudget(2)
	hourly.Increment()
	hourly.Increment()
	check := newCheck(static, nil, hourly, 0, 0)
	result := check.Check("crm.cancel_order", true, true)
	if result.Allowed {
		t.Fatal("should refuse: hourly write budget")
	}
}

func TestReadBudget(t *testing.T) {
	static := map[string]bool{"crm.list_orders": true}
	// 50 reads already done (default max = 50).
	check := newCheck(static, nil, nil, 0, 50)
	result := check.Check("crm.list_orders", false, true)
	if result.Allowed {
		t.Fatal("should refuse: read budget exceeded")
	}
	if result.Reason != "read_budget_exceeded" {
		t.Errorf("reason = %s", result.Reason)
	}
}

func TestPriorRefusalBlocksWrites(t *testing.T) {
	static := map[string]bool{"crm.cancel_order": true}
	check := newCheck(static, nil, nil, 0, 0)
	check.PriorRefusal = true
	result := check.Check("crm.cancel_order", true, true)
	if result.Allowed {
		t.Fatal("should refuse: prior refusal")
	}
	if result.Reason != "prior_refusal" {
		t.Errorf("reason = %s", result.Reason)
	}
	if result.StopExec {
		t.Error("prior refusal should not stop execution (program can catch)")
	}
}

func TestPriorRefusalAllowsReads(t *testing.T) {
	static := map[string]bool{"crm.cancel_order": true, "crm.list_orders": true}
	check := newCheck(static, nil, nil, 0, 0)
	check.PriorRefusal = true
	result := check.Check("crm.list_orders", false, true)
	if !result.Allowed {
		t.Fatalf("reads should still be allowed after write refusal: %s", result.Reason)
	}
}
