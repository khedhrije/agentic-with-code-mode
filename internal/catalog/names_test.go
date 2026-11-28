package catalog

import "testing"

func TestNormalizeJS(t *testing.T) {
	cases := []struct{ in, want string }{
		{"my-server", "my_server"},
		{"list-items", "list_items"},
		{"simple", "simple"},
		{"with_underscore", "with_underscore"},
		{"double--dash", "double_dash"},
		{"trailing-", "trailing"},
		{"-leading", "leading"},
		{"spaces and dots", "spaces_and_dots"},
		{"UPPER", "upper"},
		{"MiXeD-CaSe", "mixed_case"},
		{"9lives", "_9lives"}, // cannot start with a digit
		{"a/b/c", "a_b_c"},
		{"punct!", "punct"},
		{"", ""},
		{"---", ""},
	}
	for _, c := range cases {
		if got := NormalizeJS(c.in); got != c.want {
			t.Errorf("NormalizeJS(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestJSName(t *testing.T) {
	if got := JSName("my-server", "list-items"); got != "my_server.list_items" {
		t.Errorf("JSName = %q", got)
	}
}

func TestBuildNameTable(t *testing.T) {
	entries := []Entry{
		{Server: "crm", Tool: "list-orders"},
		{Server: "crm", Tool: "list_orders"}, // collision after normalization
		{Server: "billing", Tool: "get-invoice"},
		{Server: "crm", Tool: "9ping"}, // digit-leading tool fragment
	}
	table := BuildNameTable(entries)

	if table.Len() != 4 {
		t.Fatalf("Len = %d, want 4", table.Len())
	}
	e0, ok := table.Lookup("crm.list_orders")
	if !ok || e0.Tool != "list-orders" {
		t.Errorf("Lookup(crm.list_orders) = %+v ok=%v", e0, ok)
	}
	e1, ok := table.Lookup("crm.list_orders_2")
	if !ok || e1.Tool != "list_orders" {
		t.Errorf("collision suffix: Lookup(crm.list_orders_2) = %+v ok=%v", e1, ok)
	}
	if _, ok := table.Lookup("crm.list_orders_3"); ok {
		t.Errorf("crm.list_orders_3 should not exist")
	}
	// MCP lookup uses the raw names.
	e, ok := table.LookupMCP("billing", "get-invoice")
	if !ok || e.JSName != "billing.get_invoice" {
		t.Errorf("LookupMCP = %+v ok=%v", e, ok)
	}
	// Digit-leading fragment prefixed at the JS-name level.
	e, ok = table.Lookup("crm._9ping")
	if !ok {
		t.Errorf("crm._9ping should exist")
	}
}

func TestBuildNameTableSkipsUnusable(t *testing.T) {
	table := BuildNameTable([]Entry{{Server: "---", Tool: "***"}})
	if table.Len() != 0 {
		t.Errorf("Len = %d, want 0", table.Len())
	}
}
