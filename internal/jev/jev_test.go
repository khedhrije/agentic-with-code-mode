package jev

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestAskNoulsWireFormat(t *testing.T) {
	var gotBody map[string]any
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		if r.URL.Path != "/v1/systemone" {
			t.Errorf("path = %s", r.URL.Path)
		}
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Errorf("decode: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"model":"jev-1.14.0","answers":{"mass_destructive":{"type":"noul","noul":0.99},"off_domain":{"type":"noul","noul":0.02}},"usage":{"input_tokens":430,"output_tokens":40}}`))
	}))
	defer srv.Close()

	c := New(srv.URL, "test-key", "jev-latest", 5e9)
	answer, err := c.AskNouls(context.Background(),
		map[string]any{"user_message": "annule tout"},
		map[string]Question{
			"mass_destructive": {Instructions: "Bulk operation?", True: "Many records at once.", False: "One record or read-only."},
		})
	if err != nil {
		t.Fatalf("AskNouls: %v", err)
	}
	if answer.Probabilities["mass_destructive"] != 0.99 {
		t.Errorf("mass_destructive = %v", answer.Probabilities["mass_destructive"])
	}
	if answer.Usage.InputTokens != 430 {
		t.Errorf("usage input = %d", answer.Usage.InputTokens)
	}
	if gotAuth != "Bearer test-key" {
		t.Errorf("auth = %q", gotAuth)
	}
	if gotBody["model"] != "jev-latest" {
		t.Errorf("model = %v", gotBody["model"])
	}
	questions := gotBody["questions"].(map[string]any)
	q := questions["mass_destructive"].(map[string]any)
	if q["type"] != "noul" || q["instructions"] != "Bulk operation?" {
		t.Errorf("question = %v", q)
	}
	crit := q["criteria"].(map[string]any)
	if crit["true"] != "Many records at once." || crit["false"] != "One record or read-only." {
		t.Errorf("criteria = %v", crit)
	}
}

func TestAskNoulsAPIError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"detail":"invalid api key"}`))
	}))
	defer srv.Close()

	c := New(srv.URL, "bad", "jev-latest", 5e9)
	_, err := c.AskNouls(context.Background(), map[string]any{}, map[string]Question{
		"q": {Instructions: "?"},
	})
	if err == nil || !contains(err.Error(), "401") {
		t.Fatalf("err = %v", err)
	}
}

func TestAskNoulsMissingKey(t *testing.T) {
	c := New("http://127.0.0.1:1", "", "jev-latest", time.Duration(1e9))
	_, err := c.AskNouls(context.Background(), map[string]any{}, map[string]Question{"q": {}})
	if err == nil || !contains(err.Error(), "API key") {
		t.Fatalf("err = %v", err)
	}
}

func TestAskNoulsMissingAnswer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"model":"jev","answers":{},"usage":{}}`))
	}))
	defer srv.Close()
	c := New(srv.URL, "k", "jev", 5e9)
	_, err := c.AskNouls(context.Background(), map[string]any{}, map[string]Question{"q": {}})
	if err == nil || !contains(err.Error(), "missing") {
		t.Fatalf("err = %v", err)
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
