package catalog

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/codemode/codemode/internal/config"
	"github.com/codemode/codemode/internal/mcpclient"
	"github.com/codemode/codemode/internal/store"
)

// testServers builds a small tool inventory covering reads and writes,
// nested output objects and annotations.
func testServers() []mcpclient.ServerTools {
	input := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"status": map[string]any{"type": "string", "description": "order status"},
			"limit":  map[string]any{"type": "integer", "description": "page size"},
		},
		"required":             []any{"status"},
		"additionalProperties": false,
	}
	output := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"items": map[string]any{
				"type":        []any{"null", "array"},
				"description": "page items",
				"items": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"id": map[string]any{"type": "integer"},
						"shipped_at": map[string]any{
							"type":        []any{"string", "null"},
							"format":      "date-time",
							"description": "shipment timestamp, null if not shipped",
						},
					},
					"required": []any{"id"},
				},
			},
			"total": map[string]any{"type": "integer"},
		},
		"required": []any{"items", "total"},
	}
	return []mcpclient.ServerTools{
		{
			Name: "crm",
			Tools: []*mcp.Tool{
				{
					Name:         "list_orders",
					Description:  "List orders with paging.",
					InputSchema:  input,
					OutputSchema: output,
					Annotations:  &mcp.ToolAnnotations{ReadOnlyHint: true},
				},
				{
					// Raw MCP name with a hyphen: the JS name becomes
					// crm.add_note.
					Name:        "add-note",
					Description: "Append a note to an order. WRITE: requires approval.",
					Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false},
				},
			},
		},
		{
			Name: "billing",
			Tools: []*mcp.Tool{
				{
					Name:         "get_invoice",
					Description:  "Get one invoice.",
					InputSchema:  map[string]any{"type": "object", "properties": map[string]any{"id": map[string]any{"type": "integer"}}, "required": []any{"id"}},
					OutputSchema: map[string]any{"type": "object", "properties": map[string]any{"amount": map[string]any{"type": "number"}}, "required": []any{"amount"}},
					Annotations:  &mcp.ToolAnnotations{ReadOnlyHint: true},
				},
			},
		},
	}
}

func newTestCatalog(t *testing.T) (*Catalog, *store.Store) {
	t.Helper()
	dsn := os.Getenv("APP_TEST_DB_DSN")
	if dsn == "" {
		t.Skip("APP_TEST_DB_DSN not set; skipping database catalog tests")
	}
	st, err := store.New(context.Background(), config.DBConfig{
		DSN: dsn, MaxOpenConns: 4, MaxIdleConns: 4, ConnMaxLifetime: time.Minute,
	})
	if err != nil {
		t.Fatalf("connect test database: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	// Save the current catalog state and restore it after the test so a
	// shared database keeps serving the running api.
	saved := snapshotCatalog(t, st)
	t.Cleanup(func() {
		restoreCatalog(t, st, saved)
	})
	return New(st.DB), st
}

// restoreCatalog puts a saved catalog state back, clearing the table when
// it was empty before the test.
func restoreCatalog(t *testing.T, st *store.Store, saved []mcpclient.ServerTools) {
	t.Helper()
	if len(saved) == 0 {
		if _, err := st.DB.Exec(`DELETE FROM app.tool_catalog`); err != nil {
			t.Logf("clear catalog: %v", err)
		}
		return
	}
	cat := New(st.DB)
	if _, err := cat.Sync(context.Background(), saved); err != nil {
		t.Logf("restore catalog state: %v", err)
	}
}

// snapshotCatalog reads the stored rows as ServerTools for a later restore.
func snapshotCatalog(t *testing.T, st *store.Store) []mcpclient.ServerTools {
	t.Helper()
	var rows []catalogRow
	err := st.DB.Select(&rows, `SELECT `+catalogCols+` FROM app.tool_catalog ORDER BY js_name`)
	if err != nil {
		t.Fatalf("snapshot catalog: %v", err)
	}
	byServer := map[string][]*mcp.Tool{}
	for _, r := range rows {
		tool := &mcp.Tool{
			Name:         r.Tool,
			Description:  r.Description,
			Title:        r.Title,
			InputSchema:  r.InputSchema,
			OutputSchema: r.OutputSchema,
		}
		if r.ReadOnly {
			tool.Annotations = &mcp.ToolAnnotations{ReadOnlyHint: true}
		}
		byServer[r.Server] = append(byServer[r.Server], tool)
	}
	servers := make([]mcpclient.ServerTools, 0, len(byServer))
	for name, tools := range byServer {
		servers = append(servers, mcpclient.ServerTools{Name: name, Tools: tools})
	}
	return servers
}

func TestCatalogSyncAndLookup(t *testing.T) {
	cat, _ := newTestCatalog(t)
	ctx := context.Background()

	n, err := cat.Sync(ctx, testServers())
	if err != nil {
		t.Fatalf("sync: %v", err)
	}
	if n != 3 {
		t.Fatalf("sync stored %d tools, want 3", n)
	}
	if cat.Len() != 3 {
		t.Fatalf("Len = %d, want 3", cat.Len())
	}

	e, ok := cat.Lookup("crm.list_orders")
	if !ok {
		t.Fatal("crm.list_orders not found after sync")
	}
	if e.Server != "crm" || e.Tool != "list_orders" || !e.ReadOnly {
		t.Errorf("entry = %+v", e)
	}
	if !schemaHasProperties(e.InputSchema) || !schemaHasProperties(e.OutputSchema) {
		t.Errorf("schemas lost after round-trip: %+v", e)
	}

	write, ok := cat.Lookup("crm.add_note")
	if !ok || write.ReadOnly {
		t.Errorf("crm.add_note should exist and not be read-only: %+v", write)
	}
	inv, ok := cat.Lookup("billing.get_invoice")
	if !ok || inv.OutputSchema == nil {
		t.Errorf("billing.get_invoice should keep its output schema: %+v", inv)
	}

	entries := cat.Entries()
	if len(entries) != 3 {
		t.Fatalf("Entries len = %d", len(entries))
	}
	for i := 1; i < len(entries); i++ {
		if entries[i-1].JSName > entries[i].JSName {
			t.Fatalf("Entries not sorted by JS name: %v", entries)
		}
	}
}

func TestCatalogSearch(t *testing.T) {
	cat, _ := newTestCatalog(t)
	ctx := context.Background()
	if _, err := cat.Sync(ctx, testServers()); err != nil {
		t.Fatalf("sync: %v", err)
	}

	// Full-text search on a plain word.
	hits, err := cat.Search(ctx, "invoice", 10)
	if err != nil {
		t.Fatalf("search invoice: %v", err)
	}
	if len(hits) != 1 || hits[0].Name != "billing.get_invoice" {
		t.Fatalf("search invoice hits = %+v", hits)
	}

	// FTS plus ILIKE fallback: "invoice" (word) plus tools whose names or
	// descriptions contain it as a substring.
	hits, err = cat.Search(ctx, "order", 10)
	if err != nil {
		t.Fatalf("search order: %v", err)
	}
	var names []string
	for _, h := range hits {
		names = append(names, h.Name)
	}
	if !contains(names, "crm.list_orders") || !contains(names, "crm.add_note") {
		t.Fatalf("search order names = %v", names)
	}

	// Punctuated query: ILIKE over identifiers finds the snake_case name.
	hits, err = cat.Search(ctx, "list_orders", 10)
	if err != nil {
		t.Fatalf("search list_orders: %v", err)
	}
	if len(hits) == 0 || hits[0].Name != "crm.list_orders" {
		t.Fatalf("search list_orders hits = %+v", hits)
	}

	// Summary: first line of the description.
	for _, h := range hits {
		if h.Name == "crm.list_orders" && h.Summary != "List orders with paging." {
			t.Errorf("summary = %q", h.Summary)
		}
	}

	// No match.
	hits, err = cat.Search(ctx, "nonexistent", 10)
	if err != nil || len(hits) != 0 {
		t.Fatalf("search nonexistent = %+v, %v", hits, err)
	}

	// Empty query errors.
	if _, err := cat.Search(ctx, "   ", 10); err == nil || !strings.Contains(err.Error(), "empty query") {
		t.Fatalf("empty query error = %v", err)
	}
}

func TestCatalogDescribe(t *testing.T) {
	cat, _ := newTestCatalog(t)
	ctx := context.Background()
	if _, err := cat.Sync(ctx, testServers()); err != nil {
		t.Fatalf("sync: %v", err)
	}

	// JS names.
	ts, err := cat.Describe([]string{"crm.list_orders", "billing.get_invoice"})
	if err != nil {
		t.Fatalf("describe: %v", err)
	}
	if !strings.Contains(ts, "interface CrmListOrdersOutput {") ||
		!strings.Contains(ts, "interface BillingGetInvoiceOutput {") {
		t.Errorf("typescript output incomplete:\n%s", ts)
	}

	// Raw MCP name fallback: "crm.add-note" splits into ("crm", "add-note")
	// and resolves to the entry stored as crm.add_note.
	ts, err = cat.Describe([]string{"crm.add-note"})
	if err != nil {
		t.Fatalf("describe mcp form: %v", err)
	}
	if !strings.Contains(ts, "add_note: (input: Record<string, never>) => Promise<any>") {
		t.Errorf("mcp-form describe output:\n%s", ts)
	}

	// Unknown names.
	_, err = cat.Describe([]string{"crm.list_orders", "nope.tool"})
	if err == nil || !strings.Contains(err.Error(), "unknown tools: nope.tool") {
		t.Fatalf("unknown tools error = %v", err)
	}
}

func TestCatalogSyncRemovesStaleRows(t *testing.T) {
	cat, _ := newTestCatalog(t)
	ctx := context.Background()

	if _, err := cat.Sync(ctx, testServers()); err != nil {
		t.Fatalf("first sync: %v", err)
	}
	// Second sync without the billing server: its rows must disappear.
	servers := testServers()[:1]
	if _, err := cat.Sync(ctx, servers); err != nil {
		t.Fatalf("second sync: %v", err)
	}
	if cat.Len() != 2 {
		t.Fatalf("Len = %d after dropping a server, want 2", cat.Len())
	}
	if _, ok := cat.Lookup("billing.get_invoice"); ok {
		t.Fatal("billing.get_invoice should have been removed")
	}
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
