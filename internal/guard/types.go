package guard

import "math"

// Tri classifie une réponse noul en trois états, plus l'indisponibilité.
type Tri int

const (
	TriNo        Tri = iota // p < seuil bas
	TriUncertain            // seuil bas <= p <= seuil haut
	TriYes                  // p > seuil haut
	TriUnknown              // JEV indisponible, question non posée ou réponse absente
)

// String implements fmt.Stringer.
func (t Tri) String() string {
	switch t {
	case TriNo:
		return "no"
	case TriUncertain:
		return "uncertain"
	case TriYes:
		return "yes"
	default:
		return "unknown"
	}
}

// Decision is the code-side outcome of a gate.
type Decision string

const (
	DecisionPass       Decision = "pass"
	DecisionPassNotice Decision = "pass_notice"
	DecisionConfirm    Decision = "confirm"
	DecisionRetry      Decision = "retry"
	DecisionBlock      Decision = "block"
	DecisionReject     Decision = "reject"
	DecisionRedact     Decision = "redact"
)

// Verdict is the structured result of one gate evaluation.
type Verdict struct {
	Gate      string             `json:"gate"` // "request" | "code" | "tool_call" | "result" | "final"
	Decision  Decision           `json:"decision"`
	Reasons   []string           `json:"reasons,omitempty"`
	Scores    map[string]float64 `json:"scores,omitempty"`
	States    map[string]Tri     `json:"states,omitempty"`
	Degraded  bool               `json:"degraded"`
	Vigilance bool               `json:"vigilance,omitempty"`
	Notices   []Notice           `json:"notices,omitempty"`
	LatencyMS int64              `json:"latency_ms"`
}

// Notice is an advisory injected into the tool result for the model.
type Notice struct {
	Code string `json:"code"`
	Text string `json:"text"`
}

// classify maps a probability to a Tri using the given thresholds.
// NaN, values outside [0,1], and missing probabilities return TriUnknown.
func classify(p float64, t Thresholds) Tri {
	if math.IsNaN(p) || p < 0 || p > 1 {
		return TriUnknown
	}
	if p > t.High {
		return TriYes
	}
	if p < t.Low {
		return TriNo
	}
	return TriUncertain
}

// toStates classifies every probability in the map.
func toStates(scores map[string]float64, cfg *Config) map[string]Tri {
	states := make(map[string]Tri, len(scores))
	for id, p := range scores {
		states[id] = classify(p, cfg.thresholdFor(id))
	}
	return states
}

// state returns the Tri for a question, defaulting to TriUnknown.
func state(states map[string]Tri, id string) Tri {
	if t, ok := states[id]; ok {
		return t
	}
	return TriUnknown
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && (s == sub || len(sub) == 0 || indexOf(s, sub) >= 0)
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
