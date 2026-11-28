// Package jev is a thin client for TypeSafe's System One models (Jev):
// typed questions about caller-supplied state, answered with calibrated
// probabilities. API: POST /v1/systemone (see https://docs.typesafe.ai).
package jev

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Question is one noul (probability-of-yes) question. True and False are
// the criteria describing what counts as yes and as no.
type Question struct {
	Instructions string
	True         string
	False        string
}

// Usage reports the token cost of one request.
type Usage struct {
	InputTokens  int `json:"input_tokens"`
	OutputTokens int `json:"output_tokens"`
}

// Answer carries the calibrated probabilities plus the token usage.
type Answer struct {
	Probabilities map[string]float64
	Usage         Usage
}

// Asker answers noul questions about a state map. Implemented by Client,
// faked in tests.
type Asker interface {
	AskNouls(ctx context.Context, state map[string]any, questions map[string]Question) (Answer, error)
}

// Client calls the TypeSafe API.
type Client struct {
	baseURL string
	apiKey  string
	model   string
	http    *http.Client
}

// New builds the client. baseURL is typically https://api.typesafe.ai.
func New(baseURL, apiKey, model string, timeout time.Duration) *Client {
	return &Client{
		baseURL: strings.TrimRight(baseURL, "/"),
		apiKey:  apiKey,
		model:   model,
		http:    &http.Client{Timeout: timeout},
	}
}

// wire types for /v1/systemone.

type wireQuestion struct {
	Type         string       `json:"type"`
	Instructions string       `json:"instructions"`
	Criteria     wireNoulCrit `json:"criteria"`
}

type wireNoulCrit struct {
	True  string `json:"true"`
	False string `json:"false"`
}

type wireRequest struct {
	Model     string                  `json:"model"`
	State     map[string]any          `json:"state"`
	Questions map[string]wireQuestion `json:"questions"`
}

type wireNoulAnswer struct {
	Type string  `json:"type"`
	Noul float64 `json:"noul"`
}

type wireResponse struct {
	Model   string                    `json:"model"`
	Answers map[string]wireNoulAnswer `json:"answers"`
	Usage   struct {
		InputTokens  int `json:"input_tokens"`
		OutputTokens int `json:"output_tokens"`
	} `json:"usage"`
}

type wireError struct {
	Detail any `json:"detail"`
}

// AskNouls asks every question about state and returns the calibrated
// probability of yes per question name plus the usage. A failed call is an
// error, never an answer: callers decide how to degrade.
func (c *Client) AskNouls(ctx context.Context, state map[string]any, questions map[string]Question) (Answer, error) {
	if c.apiKey == "" {
		return Answer{}, fmt.Errorf("jev: API key is not configured (APP_GUARD_API_KEY)")
	}
	if len(questions) == 0 {
		return Answer{Probabilities: map[string]float64{}}, nil
	}

	wq := make(map[string]wireQuestion, len(questions))
	for name, q := range questions {
		wq[name] = wireQuestion{
			Type:         "noul",
			Instructions: q.Instructions,
			Criteria:     wireNoulCrit{True: q.True, False: q.False},
		}
	}
	body, err := json.Marshal(wireRequest{Model: c.model, State: state, Questions: wq})
	if err != nil {
		return Answer{}, fmt.Errorf("jev: encode request: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/v1/systemone", bytes.NewReader(body))
	if err != nil {
		return Answer{}, fmt.Errorf("jev: build request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+c.apiKey)

	resp, err := c.http.Do(httpReq)
	if err != nil {
		return Answer{}, fmt.Errorf("jev: call: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		var we wireError
		detail := string(raw)
		if err := json.Unmarshal(raw, &we); err == nil {
			if b, err := json.Marshal(we.Detail); err == nil {
				detail = string(b)
			}
		}
		return Answer{}, fmt.Errorf("jev: api status %d: %s", resp.StatusCode, detail)
	}

	var wr wireResponse
	if err := json.NewDecoder(resp.Body).Decode(&wr); err != nil {
		return Answer{}, fmt.Errorf("jev: decode response: %w", err)
	}

	out := make(map[string]float64, len(questions))
	for name := range questions {
		answer, ok := wr.Answers[name]
		if !ok || answer.Type != "noul" {
			return Answer{}, fmt.Errorf("jev: missing or invalid answer for question %q", name)
		}
		out[name] = answer.Noul
	}
	return Answer{
		Probabilities: out,
		Usage:         Usage{InputTokens: wr.Usage.InputTokens, OutputTokens: wr.Usage.OutputTokens},
	}, nil
}
