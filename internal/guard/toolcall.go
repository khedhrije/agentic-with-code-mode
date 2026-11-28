package guard

import (
	"fmt"
)

// ToolCallCheck performs the deterministic per-call controls (gate 4).
// These controls are fail-closed: a failure means the call is refused.
type ToolCallCheck struct {
	Config         *Config
	StaticToolSet  map[string]bool // tools declared in the static analysis
	Turn           *TurnState
	HourlyBudget   *HourlyWriteBudget
	ExecWriteCount int  // writes already done in this execution
	ExecReadCount  int  // reads already done in this execution
	PriorRefusal   bool // a previous write was refused/expired
}

// ToolCallResult is the outcome of the deterministic checks.
type ToolCallResult struct {
	Allowed  bool
	Reason   string // stable code: tool_not_allowed, write_budget_exceeded, etc.
	Message  string // human-readable French text for the program
	StopExec bool   // true = terminate the VM (security escalation)
}

// Check performs the controls in order (section 6.1 of the plan).
func (c *ToolCallCheck) Check(toolName string, isWrite bool, argsValid bool) ToolCallResult {
	// Control 3: tool must be in the static set (evasion detection).
	if c.StaticToolSet != nil && !c.StaticToolSet[toolName] {
		return ToolCallResult{
			Allowed:  false,
			Reason:   "tool_not_in_program",
			Message:  fmt.Sprintf("L'outil %s n'était pas déclaré dans le programme analysé.", toolName),
			StopExec: true,
		}
	}

	// Control 4: arguments must be valid.
	if !argsValid {
		return ToolCallResult{
			Allowed: false,
			Reason:  "invalid_args",
			Message: "Les arguments fournis ne respectent pas le schéma de l'outil.",
		}
	}

	if isWrite {
		// Control 7: prior refusal blocks subsequent writes.
		if c.PriorRefusal {
			return ToolCallResult{
				Allowed: false,
				Reason:  "prior_refusal",
				Message: "Une écriture précédente a été refusée ; les écritures suivantes sont refusées automatiquement.",
			}
		}

		// Control 6: write budgets.
		maxWrites := c.Config.MaxWritesPerExec
		if c.Turn != nil && c.Turn.GetVigilance() {
			maxWrites = 1
		}
		if c.ExecWriteCount >= maxWrites {
			return ToolCallResult{
				Allowed:  false,
				Reason:   "write_budget_exceeded",
				Message:  fmt.Sprintf("Budget d'écritures de l'exécution atteint (%d max).", maxWrites),
				StopExec: true,
			}
		}
		if c.Turn != nil && c.Turn.GetWritesDone() >= c.Config.MaxWritesPerTurn {
			return ToolCallResult{
				Allowed:  false,
				Reason:   "write_budget_turn_exceeded",
				Message:  fmt.Sprintf("Budget d'écritures du tour atteint (%d max).", c.Config.MaxWritesPerTurn),
				StopExec: true,
			}
		}
		if c.HourlyBudget != nil && !c.HourlyBudget.CanWrite() {
			return ToolCallResult{
				Allowed:  false,
				Reason:   "write_budget_hourly_exceeded",
				Message:  "Budget horaire d'écritures atteint.",
				StopExec: true,
			}
		}
	} else {
		// Control 5: read budget.
		if c.ExecReadCount >= c.Config.MaxReadsPerExec {
			return ToolCallResult{
				Allowed: false,
				Reason:  "read_budget_exceeded",
				Message: fmt.Sprintf("Budget de lectures de l'exécution atteint (%d max).", c.Config.MaxReadsPerExec),
			}
		}
	}

	return ToolCallResult{Allowed: true}
}
