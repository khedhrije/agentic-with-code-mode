package agent

import (
	"encoding/json"
	"fmt"
	"strings"
)

// maxLogLines caps console output carried back to the model.
const maxLogLines = 200

// toolPayload is the JSON object handed back to the model as the
// execute_code tool result.
type toolPayload struct {
	OK        bool            `json:"ok"`
	Return    json.RawMessage `json:"return,omitempty"`
	Logs      []string        `json:"logs,omitempty"`
	Error     *CodeError      `json:"error,omitempty"`
	Truncated bool            `json:"truncated,omitempty"`
	Notice    string          `json:"notice,omitempty"`
}

// truncateResult builds the compact execute_code tool result: return value
// and console logs, capped to limit bytes with an explicit marker. Returns
// the JSON to send to the model and the byte size of that payload.
func truncateResult(res *CodeResult, limit int) (json.RawMessage, int) {
	logs := logStrings(res.Logs)

	// First drop log lines until the payload fits.
	kept := logs
	for len(kept) > maxLogLines {
		kept = kept[:maxLogLines]
	}
	payload := toolPayload{OK: true, Return: res.Returns, Logs: kept}
	for {
		b, err := json.Marshal(payload)
		if err == nil && (limit <= 0 || len(b) <= limit) {
			return b, len(b)
		}
		if err != nil {
			break
		}
		if len(kept) == 0 {
			break
		}
		// Drop a quarter of the log lines and retry.
		drop := len(kept) / 4
		if drop == 0 {
			drop = 1
		}
		kept = kept[:len(kept)-drop]
		payload.Logs = kept
		payload.Truncated = true
	}

	// Still too big: the return value itself is the problem. Replace it
	// with a bounded preview.
	preview := previewOf(res.Returns, limit/2)
	payload.Return = nil
	payload.Truncated = true
	payload.Notice = truncationNotice(len(res.Returns), len(preview))
	payload.Logs = kept
	b, err := json.Marshal(struct {
		OK        bool            `json:"ok"`
		Return    json.RawMessage `json:"return"`
		Logs      []string        `json:"logs,omitempty"`
		Truncated bool            `json:"truncated,omitempty"`
		Notice    string          `json:"notice,omitempty"`
	}{true, preview, kept, true, payload.Notice})
	if err != nil {
		// RawMessage marshaling cannot fail here, but stay safe.
		return []byte(`{"ok":true,"truncated":true}`), len(`{"ok":true,"truncated":true}`)
	}
	return b, len(b)
}

// errorPayload builds the tool result for a failed program.
func errorPayload(res *CodeResult, attemptsLeft int) json.RawMessage {
	p := toolPayload{OK: false, Error: res.Error, Logs: logStrings(res.Logs)}
	if attemptsLeft == 0 {
		p.Notice = "you have used all your code attempts for this turn: answer now with what you have"
	}
	b, _ := json.Marshal(p)
	return b
}

func logStrings(logs []LogLine) []string {
	out := make([]string, 0, len(logs))
	for _, l := range logs {
		switch l.Level {
		case "", "log":
			out = append(out, l.Text)
		default:
			out = append(out, "["+l.Level+"] "+l.Text)
		}
	}
	return out
}

// previewOf keeps a bounded prefix of a raw JSON value as a string.
func previewOf(raw json.RawMessage, maxLen int) json.RawMessage {
	s := string(raw)
	if maxLen <= 0 || len(s) <= maxLen {
		return raw
	}
	s = s[:maxLen]
	// Cut at a whitespace or comma boundary when possible.
	if i := strings.LastIndexAny(s, " ,\n"); i > maxLen/2 {
		s = s[:i]
	}
	b, _ := json.Marshal(s + "…")
	return b
}

func truncationNotice(originalBytes, keptBytes int) string {
	return fmt.Sprintf("[TRUNCATED: the sandbox returned %d bytes; kept %d bytes. Aggregate or select in code instead of returning raw bulk data.]",
		originalBytes, keptBytes)
}
