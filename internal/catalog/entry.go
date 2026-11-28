package catalog

// Entry is one tool of the inventory: its MCP identity (server name and
// tool name), its normalized JavaScript name, and the metadata used for
// search results and TypeScript rendering.
type Entry struct {
	Server       string
	Tool         string
	JSName       string
	Title        string
	Description  string
	InputSchema  map[string]any // nil when the server exposes none
	OutputSchema map[string]any // nil when the server exposes none
	ReadOnly     bool
	Annotations  map[string]any
}
