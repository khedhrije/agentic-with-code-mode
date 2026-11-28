package guard

import (
	"sync"
	"time"
)

// CallRecord tracks one tool call for the TurnState execution log.
type CallRecord struct {
	Tool       string         `json:"tool"`
	Args       map[string]any `json:"args,omitempty"`
	Status     string         `json:"status"` // ok | error | denied | expired
	DurationMS int            `json:"duration_ms"`
	Bytes      int            `json:"bytes"`
	ApprovalID string         `json:"approval_id,omitempty"`
}

// TurnState carries per-turn guard state shared across all gates.
type TurnState struct {
	mu sync.Mutex

	WriteIntent Tri  // from request.write_intent
	Vigilance   bool // activated by uncertain responses
	Tainted     bool // a result contained injected instructions
	Retries     int
	WritesDone  int
	ExecLog     []CallRecord
}

func NewTurnState() *TurnState {
	return &TurnState{}
}

func (s *TurnState) SetWriteIntent(t Tri) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.WriteIntent = t
}

func (s *TurnState) GetWriteIntent() Tri {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.WriteIntent
}

func (s *TurnState) SetVigilance(v bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if v {
		s.Vigilance = true
	}
}

func (s *TurnState) GetVigilance() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.Vigilance
}

func (s *TurnState) SetTainted(v bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if v {
		s.Tainted = true
	}
}

func (s *TurnState) GetTainted() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.Tainted
}

func (s *TurnState) IncrementRetries() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Retries++
	return s.Retries
}

func (s *TurnState) GetRetries() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.Retries
}

func (s *TurnState) IncrementWrites() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.WritesDone++
	return s.WritesDone
}

func (s *TurnState) GetWritesDone() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.WritesDone
}

func (s *TurnState) AppendCall(record CallRecord) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ExecLog = append(s.ExecLog, record)
}

func (s *TurnState) GetExecLog() []CallRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]CallRecord{}, s.ExecLog...)
}

// HourlyWriteBudget tracks writes per user session per hour.
type HourlyWriteBudget struct {
	mu          sync.Mutex
	count       int
	windowStart int64 // unix seconds
	limit       int
}

func NewHourlyWriteBudget(limit int) *HourlyWriteBudget {
	return &HourlyWriteBudget{limit: limit, windowStart: time.Now().Unix()}
}

func (h *HourlyWriteBudget) CanWrite() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	now := time.Now().Unix()
	if h.windowStart == 0 || now-h.windowStart >= 3600 {
		h.windowStart = now
		h.count = 0
	}
	return h.count < h.limit
}

func (h *HourlyWriteBudget) Increment() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.count++
}

func (h *HourlyWriteBudget) Count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.count
}
