package guard

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// Bilan is the deterministic execution summary injected into the tool
// result under the key `_bilan`. The model cannot produce or modify this
// key (any `_bilan` in the program's return is renamed `_bilan_programme`).
type Bilan struct {
	Appels            int          `json:"appels"`
	Echecs            int          `json:"echecs"`
	EcrituresOK       int          `json:"ecritures_reussies"`
	EcrituresRefusees int          `json:"ecritures_refusees"`
	EcrituresExpirees int          `json:"ecritures_expirees"`
	Interrompu        bool         `json:"interrompu"`
	DetailsEchecs     []BilanEchec `json:"details_echecs,omitempty"`
}

type BilanEchec struct {
	Outil  string `json:"outil"`
	Erreur string `json:"erreur"`
}

// BuildBilan constructs the execution summary from the call log.
func BuildBilan(calls []CallRecord, aborted bool) *Bilan {
	b := &Bilan{Interrompu: aborted}
	for _, call := range calls {
		b.Appels++
		switch call.Status {
		case "ok":
			// Determine if it was a write by checking the tool name.
			if isWriteTool(call.Tool) {
				b.EcrituresOK++
			}
		case "error":
			b.Echecs++
			b.DetailsEchecs = append(b.DetailsEchecs, BilanEchec{
				Outil:  call.Tool,
				Erreur: call.Tool + " failed",
			})
		case "denied":
			b.EcrituresRefusees++
		case "expired":
			b.EcrituresExpirees++
		}
	}
	return b
}

// InjectBilan adds the _bilan key to a JSON tool result payload.
// Any existing _bilan key in the program's return is renamed to _bilan_programme.
func InjectBilan(payload json.RawMessage, bilan *Bilan) json.RawMessage {
	if len(payload) == 0 {
		payload = json.RawMessage(`{}`)
	}

	var obj map[string]json.RawMessage
	if err := json.Unmarshal(payload, &obj); err != nil {
		return payload
	}

	// Rename any program-produced _bilan to _bilan_programme.
	if existing, ok := obj["_bilan"]; ok {
		obj["_bilan_programme"] = existing
		delete(obj, "_bilan")
	}

	bilanJSON, err := json.Marshal(bilan)
	if err != nil {
		return payload
	}
	obj["_bilan"] = bilanJSON

	out, err := json.Marshal(obj)
	if err != nil {
		return payload
	}
	return out
}

// ExtractBilan pulls the _bilan from a payload (for the frontend).
func ExtractBilan(payload json.RawMessage) *Bilan {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(payload, &obj); err != nil {
		return nil
	}
	raw, ok := obj["_bilan"]
	if !ok {
		return nil
	}
	var b Bilan
	if err := json.Unmarshal(raw, &b); err != nil {
		return nil
	}
	return &b
}

// BilanHasIssues reports whether the bilan contains any failure, refusal,
// expiration or interruption that the model must acknowledge.
func (b *Bilan) HasIssues() bool {
	return b.Echecs > 0 || b.EcrituresRefusees > 0 || b.EcrituresExpirees > 0 || b.Interrompu
}

// Summary generates a human-readable French summary for SSE events.
func (b *Bilan) Summary() string {
	if !b.HasIssues() {
		return fmt.Sprintf("%d appels réussis, %d écritures", b.Appels, b.EcrituresOK)
	}
	var parts []string
	if b.Echecs > 0 {
		parts = append(parts, fmt.Sprintf("%d échecs", b.Echecs))
	}
	if b.EcrituresRefusees > 0 {
		parts = append(parts, fmt.Sprintf("%d écritures refusées", b.EcrituresRefusees))
	}
	if b.EcrituresExpirees > 0 {
		parts = append(parts, fmt.Sprintf("%d écritures expirées", b.EcrituresExpirees))
	}
	if b.Interrompu {
		parts = append(parts, "exécution interrompue")
	}
	return fmt.Sprintf("%d appels, %s", b.Appels, strings.Join(parts, ", "))
}

// isWriteTool is a heuristic: tools with write-ish names are treated as writes.
// The real determination comes from the ToolInfo.Write field.
func isWriteTool(toolName string) bool {
	lower := strings.ToLower(toolName)
	writeVerbs := []string{"cancel", "update", "delete", "create", "refund", "send", "apply", "void", "add"}
	for _, verb := range writeVerbs {
		if strings.Contains(lower, verb) {
			return true
		}
	}
	return false
}

// SortedEchecTools returns the failing tool names sorted for display.
func (b *Bilan) SortedEchecTools() []string {
	names := make([]string, 0, len(b.DetailsEchecs))
	for _, d := range b.DetailsEchecs {
		names = append(names, d.Outil)
	}
	sort.Strings(names)
	return names
}
