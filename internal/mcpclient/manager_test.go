package mcpclient

import (
	"encoding/json"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rs/zerolog"
)

func TestParseArgs(t *testing.T) {
	cases := []struct {
		name  string
		raw   json.RawMessage
		want  string // JSON encoding of the expected value
		isNil bool
	}{
		{"empty", nil, "", true},
		{"blank", json.RawMessage("   "), "", true},
		{"object", json.RawMessage(`{"id": 3}`), `{"id":3}`, false},
		{"array", json.RawMessage(`[1, "a"]`), `[1,"a"]`, false},
		{"scalar", json.RawMessage(`42`), `42`, false},
	}
	for _, c := range cases {
		v, err := parseArgs(c.raw)
		if err != nil {
			t.Errorf("%s: parseArgs: %v", c.name, err)
			continue
		}
		if c.isNil {
			if v != nil {
				t.Errorf("%s: parseArgs = %#v, want nil", c.name, v)
			}
			continue
		}
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatalf("%s: marshal: %v", c.name, err)
		}
		if string(b) != c.want {
			t.Errorf("%s: parseArgs = %s, want %s", c.name, b, c.want)
		}
	}

	if _, err := parseArgs(json.RawMessage(`{invalid`)); err == nil {
		t.Error("parseArgs should reject invalid JSON")
	}
}

func text(s string) *mcp.TextContent { return &mcp.TextContent{Text: s} }

func TestConvertResultStructured(t *testing.T) {
	res := &mcp.CallToolResult{StructuredContent: map[string]any{"total": 1}}
	out := convertResult(res)
	if out.IsError {
		t.Error("IsError should be false")
	}
	if string(out.JSON) != `{"total":1}` {
		t.Errorf("JSON = %s", out.JSON)
	}
	if out.Text != "" {
		t.Errorf("Text = %q, want empty", out.Text)
	}
}

func TestConvertResultTextIsJSON(t *testing.T) {
	res := &mcp.CallToolResult{Content: []mcp.Content{text(`{"ok":true}`)}}
	out := convertResult(res)
	if string(out.JSON) != `{"ok":true}` {
		t.Errorf("JSON = %s", out.JSON)
	}
	if out.Text != "" {
		t.Errorf("Text = %q, want empty", out.Text)
	}
}

func TestConvertResultPlainText(t *testing.T) {
	res := &mcp.CallToolResult{Content: []mcp.Content{text("everything went fine")}}
	out := convertResult(res)
	if out.JSON != nil {
		t.Errorf("JSON = %s, want nil", out.JSON)
	}
	if out.Text != "everything went fine" {
		t.Errorf("Text = %q", out.Text)
	}
}

func TestConvertResultConcat(t *testing.T) {
	res := &mcp.CallToolResult{Content: []mcp.Content{text("part 1, "), text("part 2")}}
	out := convertResult(res)
	if out.Text != "part 1, part 2" {
		t.Errorf("Text = %q", out.Text)
	}
}

func TestConvertResultError(t *testing.T) {
	res := &mcp.CallToolResult{
		Content:           []mcp.Content{text("order not found")},
		IsError:           true,
		StructuredContent: map[string]any{"ignored": true},
	}
	out := convertResult(res)
	if !out.IsError {
		t.Error("IsError should be true")
	}
	if out.Text != "order not found" {
		t.Errorf("Text = %q", out.Text)
	}
	if out.JSON != nil {
		t.Errorf("JSON = %s, want nil", out.JSON)
	}
}

func TestConvertResultNil(t *testing.T) {
	out := convertResult(nil)
	if out == nil {
		t.Fatal("convertResult(nil) = nil")
	}
	if out.IsError || out.JSON != nil || out.Text != "" {
		t.Errorf("convertResult(nil) = %+v", out)
	}
}

func TestNewManagerUnknownServer(t *testing.T) {
	m := New(zerolog.Nop(), nil)
	if _, err := m.session("nope"); err == nil {
		t.Error("session should fail for an unknown server")
	}
	if err := m.Ping(t.Context()); err != nil {
		t.Errorf("Ping with no sessions = %v", err)
	}
}
