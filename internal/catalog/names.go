// Package catalog caches the tool inventory of all connected MCP servers
// in Postgres, serves full-text search over it, normalizes MCP names into
// JavaScript identifiers, and renders TypeScript declarations for the model.
package catalog

import (
	"fmt"
	"strings"
	"unicode"
)

// NormalizeJS converts an MCP name fragment (server or tool name) into a
// valid snake_case JavaScript identifier fragment:
// "my-server" → "my_server", "list-items" → "list_items".
func NormalizeJS(s string) string {
	var b strings.Builder
	prevUnderscore := false
	for _, r := range strings.TrimSpace(s) {
		switch {
		case r == '-' || r == '.' || r == ' ' || r == '/' || r == ':':
			if !prevUnderscore && b.Len() > 0 {
				b.WriteByte('_')
				prevUnderscore = true
			}
		case r == '_':
			if !prevUnderscore && b.Len() > 0 {
				b.WriteByte('_')
				prevUnderscore = true
			}
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(unicode.ToLower(r))
			prevUnderscore = false
		default:
			// drop any other punctuation or symbol
		}
	}
	out := strings.Trim(b.String(), "_")
	if out == "" {
		return ""
	}
	if unicode.IsDigit(rune(out[0])) { // JS identifiers cannot start with a digit
		out = "_" + out
	}
	return out
}

// JSName builds the namespaced JavaScript name of an MCP tool:
// server "my-server" + tool "list-items" → "my_server.list_items".
func JSName(server, tool string) string {
	return NormalizeJS(server) + "." + NormalizeJS(tool)
}

// NameTable maps MCP (server, tool) pairs to unique JS names.
// Collisions are resolved with a numeric suffix ("_2", "_3", ...).
type NameTable struct {
	entries []Entry
	byJS    map[string]int
	byMCP   map[string]int // key: server + "\x00" + tool
}

// BuildNameTable normalizes every entry's JS name, resolving collisions.
func BuildNameTable(entries []Entry) *NameTable {
	t := &NameTable{
		byJS:  make(map[string]int, len(entries)),
		byMCP: make(map[string]int, len(entries)),
	}
	used := make(map[string]bool, len(entries))
	for _, e := range entries {
		js := JSName(e.Server, e.Tool)
		if js == "." || js == "" {
			continue // unusable name, skip the tool
		}
		base := js
		for i := 2; used[js]; i++ {
			js = fmt.Sprintf("%s_%d", base, i)
		}
		used[js] = true
		e.JSName = js
		t.byJS[js] = len(t.entries)
		t.byMCP[e.Server+"\x00"+e.Tool] = len(t.entries)
		t.entries = append(t.entries, e)
	}
	return t
}

// Entries returns all table entries in insertion order.
func (t *NameTable) Entries() []Entry { return t.entries }

// Lookup resolves a JS name ("crm.list_orders").
func (t *NameTable) Lookup(jsName string) (Entry, bool) {
	i, ok := t.byJS[jsName]
	if !ok {
		return Entry{}, false
	}
	return t.entries[i], true
}

// LookupMCP resolves an MCP pair ("crm", "list-orders").
func (t *NameTable) LookupMCP(server, tool string) (Entry, bool) {
	i, ok := t.byMCP[server+"\x00"+tool]
	if !ok {
		return Entry{}, false
	}
	return t.entries[i], true
}

// Len returns the number of entries.
func (t *NameTable) Len() int { return len(t.entries) }
