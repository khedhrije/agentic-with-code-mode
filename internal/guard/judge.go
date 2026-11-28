package guard

import (
	"context"
	"fmt"
	"time"

	"github.com/rs/zerolog"

	"github.com/codemode/codemode/internal/jev"
)

// Judge asks JEV questions, with per-gate timeouts and a circuit breaker.
// It is the only component that talks to the JEV API.
type Judge interface {
	Ask(ctx context.Context, gate string, questions map[string]jev.Question, blocks []Block) (map[string]float64, error)
}

// realJudge implements Judge on top of the jev client.
type realJudge struct {
	client  *jev.Client
	config  *Config
	breaker *breaker
	log     zerolog.Logger
}

// NewJudge builds a Judge with the given client and config.
func NewJudge(client *jev.Client, config *Config, log zerolog.Logger) Judge {
	return &realJudge{
		client:  client,
		config:  config,
		breaker: newBreaker(config.Breaker),
		log:     log,
	}
}

// Ask sends one JEV call for a gate, with timeout and breaker protection.
// The state (blocks) is encapsulated before being sent.
func (j *realJudge) Ask(ctx context.Context, gate string, questions map[string]jev.Question, blocks []Block) (map[string]float64, error) {
	if !j.breaker.CanCall() {
		return nil, fmt.Errorf("guard: circuit breaker open for gate %s", gate)
	}

	// Per-gate timeout.
	timeout := 5 * time.Second
	gateCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	// Build a structured state: named fields for each block (so questions
	// can reference them by path), with the security preamble and
	// injection-safe escaping applied to each field.
	state := map[string]any{
		"_security": preamble,
	}
	for _, block := range blocks {
		content := escape(truncate(block.Content, j.config.MaxJudgedBytes))
		state[block.Type] = content
	}

	answer, err := j.client.AskNouls(gateCtx, state, questions)
	if err != nil {
		j.breaker.RecordFailure()
		j.log.Error().Err(err).Str("gate", gate).Msg("guard: JEV call failed")
		return nil, fmt.Errorf("guard: JEV unavailable for gate %s: %w", gate, err)
	}

	j.breaker.RecordSuccess()
	j.log.Info().
		Str("gate", gate).
		Int("jev_input_tokens", answer.Usage.InputTokens).
		Int("jev_output_tokens", answer.Usage.OutputTokens).
		Msg("guard arbitration")

	return answer.Probabilities, nil
}

// FakeJudge is a test double with scripted answers.
type FakeJudge struct {
	mu      chan struct{}                 // simple mutex via channel
	Answers map[string]map[string]float64 // gate -> question -> prob
	Err     error
	Calls   []string
	Delay   time.Duration
}

// NewFakeJudge builds a FakeJudge with pre-scripted answers.
func NewFakeJudge(answers map[string]map[string]float64) *FakeJudge {
	return &FakeJudge{Answers: answers, mu: make(chan struct{}, 1)}
}

func (f *FakeJudge) Ask(ctx context.Context, gate string, _ map[string]jev.Question, _ []Block) (map[string]float64, error) {
	f.mu <- struct{}{}
	defer func() { <-f.mu }()
	f.Calls = append(f.Calls, gate)
	if f.Delay > 0 {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(f.Delay):
		}
	}
	if f.Err != nil {
		return nil, f.Err
	}
	if probs, ok := f.Answers[gate]; ok {
		return probs, nil
	}
	return map[string]float64{}, nil
}
