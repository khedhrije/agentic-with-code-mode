package catalog

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestPascal(t *testing.T) {
	cases := []struct{ in, want string }{
		{"crm.list_orders", "CrmListOrders"},
		{"billing.get_invoice", "BillingGetInvoice"},
		{"simple", "Simple"},
		{"crm._9ping", "Crm9ping"},
		{"a-b.c_d", "ABCD"},
		{"", ""},
	}
	for _, c := range cases {
		if got := Pascal(c.in); got != c.want {
			t.Errorf("Pascal(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func schemaOf(t *testing.T, raw string) map[string]any {
	t.Helper()
	return mustUnmarshal(t, raw)
}

func mustUnmarshal(t *testing.T, raw string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		t.Fatalf("unmarshal %s: %v", raw, err)
	}
	return m
}

func TestGenerateTypeScriptBasics(t *testing.T) {
	entries := []Entry{
		{
			Server: "crm", Tool: "list_orders", JSName: "crm.list_orders",
			Description: "List orders with paging.",
			InputSchema: schemaOf(t, `{
				"type": "object",
				"properties": {
					"status": {"type": "string", "description": "filter by status"},
					"limit": {"type": "integer", "description": "page size"},
					"cursor": {"type": ["string", "null"]}
				},
				"required": ["status"]
			}`),
			OutputSchema: schemaOf(t, `{
				"type": "object",
				"properties": {
					"items": {
						"type": ["null", "array"],
						"items": {
							"type": "object",
							"properties": {
								"id": {"type": "integer"},
								"note": {"type": ["string", "null"]}
							},
							"required": ["id"]
						},
						"description": "page items"
					},
					"total": {"type": "integer"}
				},
				"required": ["items", "total"]
			}`),
			ReadOnly: true,
		},
	}

	out := GenerateTypeScript(entries)

	assertions := []struct{ name, substr string }{
		{"header line 1", "// Tool calls are available in the sandbox as `await tools.<server>.<tool>(input)`."},
		{"header line 2", "// Only the value you return and your console.log output are sent back."},
		{"input interface", "interface CrmListOrdersInput {"},
		{"output interface", "interface CrmListOrdersOutput {"},
		{"required property", "  status: string;"},
		{"optional property", "  limit?: number;"},
		{"nullable union", "  cursor?: string | null;"},
		{"array of objects", "  items: CrmListOrdersOutputItems[] | null;"},
		{"nested interface", "interface CrmListOrdersOutputItems {"},
		{"optional nested prop", "  note?: string | null;"},
		{"jsdoc", "  /** filter by status */"},
		{"declare block", "declare const tools: {\n  crm: {\n    /** List orders with paging. */\n    list_orders: (input: CrmListOrdersInput) => Promise<CrmListOrdersOutput>;\n  };\n};"},
	}
	for _, a := range assertions {
		if !strings.Contains(out, a.substr) {
			t.Errorf("%s: output missing %q\n---\n%s---", a.name, a.substr, out)
		}
	}

	// Properties are sorted alphabetically.
	statusIdx := strings.Index(out, "status: string")
	cursorIdx := strings.Index(out, "cursor?: string | null")
	limitIdx := strings.Index(out, "limit?: number")
	if !(cursorIdx < limitIdx && limitIdx < statusIdx) {
		t.Errorf("properties not sorted alphabetically (cursor=%d, limit=%d, status=%d)", cursorIdx, limitIdx, statusIdx)
	}
}

func TestGenerateTypeScriptNoInputNoOutput(t *testing.T) {
	entries := []Entry{
		{Server: "crm", Tool: "ping", JSName: "crm.ping", Description: "Ping the server"},
	}
	out := GenerateTypeScript(entries)
	if strings.Contains(out, "interface CrmPingInput") {
		t.Errorf("empty input schema should not emit an interface:\n%s", out)
	}
	if !strings.Contains(out, "(input: Record<string, never>) => Promise<any>") {
		t.Errorf("missing Record<string, never> / Promise<any> signature:\n%s", out)
	}
	if !strings.Contains(out, "declare const tools: {") {
		t.Errorf("missing tools declaration:\n%s", out)
	}
}

func TestGenerateTypeScriptKindMappings(t *testing.T) {
	entries := []Entry{{
		Server: "biz", Tool: "kitchen", JSName: "biz.kitchen",
		InputSchema: schemaOf(t, `{
			"type": "object",
			"properties": {
				"mode": {"enum": ["fast", "slow", 3]},
				"flag": {"type": "boolean"},
				"ratio": {"type": "number"},
				"tags": {"type": "array", "items": {"type": "string"}},
				"mixed": {"type": "array", "items": {"anyOf": [{"type": "string"}, {"type": "integer"}]}},
				"meta": {"type": "object", "additionalProperties": {"type": "integer"}},
				"extra": {"type": "object", "additionalProperties": true},
				"opaque": {},
				"channel": {"oneOf": [{"type": "string"}, {"type": "null"}]}
			}
		}`),
	}}
	out := GenerateTypeScript(entries)

	assertions := []string{
		`mode?: "fast" | "slow" | 3;`,
		"flag?: boolean;",
		"ratio?: number;",
		"tags?: string[];",
		"mixed?: Array<string | number>;",
		"meta?: Record<string, number>;",
		"extra?: Record<string, unknown>;",
		"opaque?: any;",
		"channel?: string | null;",
	}
	for _, want := range assertions {
		if !strings.Contains(out, "  "+want+"\n") {
			t.Errorf("output missing %q\n---\n%s---", want, out)
		}
	}
}

func TestGenerateTypeScriptRefsAndDefs(t *testing.T) {
	entries := []Entry{{
		Server: "crm", Tool: "get_thing", JSName: "crm.get_thing",
		OutputSchema: schemaOf(t, `{
			"type": "object",
			"properties": {
				"thing": {"$ref": "#/$defs/Thing"},
				"when": {"type": "string"}
			},
			"$defs": {
				"Thing": {
					"type": "object",
					"properties": {"id": {"type": "integer"}},
					"required": ["id"]
				}
			}
		}`),
	}}
	out := GenerateTypeScript(entries)
	if !strings.Contains(out, "thing?: Thing;") {
		t.Errorf("$ref should map to the def name:\n%s", out)
	}
	if !strings.Contains(out, "interface Thing {\n  id: number;\n}") {
		t.Errorf("$defs should be emitted as an interface:\n%s", out)
	}
}

func TestGenerateTypeScriptDeterministicAndGrouped(t *testing.T) {
	entries := []Entry{
		{Server: "billing", Tool: "get_invoice", JSName: "billing.get_invoice"},
		{Server: "crm", Tool: "list_orders", JSName: "crm.list_orders"},
		{Server: "crm", Tool: "add_note", JSName: "crm.add_note"},
		{Server: "crm", Tool: "zz_tool", JSName: "crm.zz_tool"},
	}
	shuffled := []Entry{entries[3], entries[0], entries[2], entries[1]}

	a := GenerateTypeScript(entries)
	b := GenerateTypeScript(shuffled)
	if a != b {
		t.Errorf("output is not deterministic:\n%s\n---\n%s", a, b)
	}

	// Servers and tools are alphabetical; billing before crm.
	billingIdx := strings.Index(a, "billing: {")
	crmIdx := strings.Index(a, "crm: {")
	addIdx := strings.Index(a, "add_note:")
	listIdx := strings.Index(a, "list_orders:")
	zzIdx := strings.Index(a, "zz_tool:")
	if !(billingIdx < crmIdx && addIdx < listIdx && listIdx < zzIdx) {
		t.Errorf("declaration order wrong (billing=%d crm=%d add=%d list=%d zz=%d)",
			billingIdx, crmIdx, addIdx, listIdx, zzIdx)
	}
}

func TestGenerateTypeScriptEmpty(t *testing.T) {
	out := GenerateTypeScript(nil)
	want := "// Tool calls are available in the sandbox as `await tools.<server>.<tool>(input)`.\n" +
		"// Only the value you return and your console.log output are sent back.\n\n" +
		"declare const tools: {\n};\n"
	if out != want {
		t.Errorf("empty catalog output:\n%q\nwant:\n%q", out, want)
	}
}

func TestGenerateTypeScriptMultiLineDoc(t *testing.T) {
	entries := []Entry{{
		Server: "crm", Tool: "doc_tool", JSName: "crm.doc_tool",
		Description: "Line one.\nLine two.\n",
		InputSchema: schemaOf(t, `{
			"type": "object",
			"properties": {
				"x": {"type": "string", "description": "first\nsecond"}
			}
		}`),
	}}
	out := GenerateTypeScript(entries)
	if !strings.Contains(out, "    /**\n     * Line one.\n     * Line two.\n     */\n") {
		t.Errorf("method JSDoc not multi-line:\n%s", out)
	}
	if !strings.Contains(out, "  /**\n   * first\n   * second\n   */\n") {
		t.Errorf("property JSDoc not multi-line:\n%s", out)
	}
}
