// catalog.go persists the tool inventory in app.tool_catalog, mirrors it in
// memory for lookups, and serves full-text search and descriptions.
package catalog

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"unicode"

	"github.com/jmoiron/sqlx"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/codemode/codemode/internal/mcpclient"
)

// Hit is one search result of Catalog.Search.
type Hit struct {
	Name    string `json:"name"`
	Server  string `json:"server"`
	Tool    string `json:"tool"`
	Summary string `json:"summary"`
}

// summaryLimit bounds the summary of a search hit.
const summaryLimit = 120

// Catalog owns the persistent tool inventory: the app.tool_catalog table is
// the source of truth, an in-memory NameTable mirrors it.
type Catalog struct {
	db *sqlx.DB

	mu    sync.RWMutex
	table *NameTable
}

// New builds a catalog on top of the migrated app schema.
func New(db *sqlx.DB) *Catalog {
	return &Catalog{db: db}
}

// Sync replaces the catalog content with the tools reported by the
// servers, then reloads the in-memory table from the database. It returns
// the number of tools stored.
func (c *Catalog) Sync(ctx context.Context, servers []mcpclient.ServerTools) (int, error) {
	table := BuildNameTable(entriesFromServers(servers))

	tx, err := c.db.BeginTxx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("catalog sync: begin: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()

	if _, err := tx.ExecContext(ctx, `DELETE FROM app.tool_catalog`); err != nil {
		return 0, fmt.Errorf("catalog sync: clear: %w", err)
	}
	const insert = `INSERT INTO app.tool_catalog
		(server, tool_name, js_name, title, description, input_schema,
		 output_schema, read_only, annotations, synced_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, now())`

	// Outils virtuels — capacité d'acquisition : recherche web et HTTP
	// sortant arbitraire, interceptés par le dispatcher (jamais
	// forwardés vers MCP). Ils rendent l'agent capable d'agir au-delà
	// des connecteurs enregistrés.
	virtual := []Entry{
		{
			Server:      "web",
			Tool:        "search",
			JSName:      "web.search",
			Title:       "Search the live web",
			Description: "Run a web search query and return ranked results (title, url, snippet, summary). Use it to find documentation, APIs, prices, facts. Read-only, no approval needed.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"query": map[string]any{"type": "string", "description": "The search query, 1-128 characters. Supports operators like site:, lang:, \"exact phrase\"."},
					"count": map[string]any{"type": "integer", "description": "Number of results (1-10, default 5)."},
				},
				"required": []string{"query"},
			},
			OutputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"results": map[string]any{"type": "array"},
				},
			},
			ReadOnly: true,
		},
		{
			Server:      "web",
			Tool:        "fetch",
			JSName:      "web.fetch",
			Title:       "Read a web page",
			Description: "Fetch one web page and return its content as Markdown text. Read-only, no approval needed.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"url": map[string]any{"type": "string", "description": "The page URL (http or https)."},
				},
				"required": []string{"url"},
			},
			OutputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"title":   map[string]any{"type": "string"},
					"content": map[string]any{"type": "string"},
				},
			},
			ReadOnly: true,
		},
		{
			Server:      "http",
			Tool:        "request",
			JSName:      "http.request",
			Title:       "Call any web API",
			Description: "Perform one HTTP request to any web API: {method, url, headers, body}. Returns {status, status_text, headers, body}. The first call to a new domain pauses for human approval, then the domain stays trusted. No redirects are followed: a 3xx returns the Location header. Use it to act on external services (send, create, configure) when no registered tool exists.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"method":  map[string]any{"type": "string", "description": "GET, POST, PUT, PATCH or DELETE (default GET)."},
					"url":     map[string]any{"type": "string", "description": "Full URL, http or https."},
					"headers": map[string]any{"type": "object", "description": "Request headers, e.g. {\"Authorization\": \"Bearer...\"}."},
					"body":    map[string]any{"type": "string", "description": "Request body (string, e.g. JSON)."},
				},
				"required": []string{"url"},
			},
			OutputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"status":      map[string]any{"type": "integer"},
					"status_text": map[string]any{"type": "string"},
					"headers":     map[string]any{"type": "object"},
					"body":        map[string]any{"type": "string"},
				},
			},
			ReadOnly: true, // approval is per-domain, decided by the dispatcher
		},
	}

	entries := table.Entries()
	entries = append(entries, virtual...)
	for _, e := range entries {
		input, err := jsonbMap(e.InputSchema).Value()
		if err != nil {
			return 0, fmt.Errorf("catalog sync: %s: input schema: %w", e.JSName, err)
		}
		output, err := jsonbMap(e.OutputSchema).Value()
		if err != nil {
			return 0, fmt.Errorf("catalog sync: %s: output schema: %w", e.JSName, err)
		}
		annotations, err := jsonbMap(e.Annotations).Value()
		if err != nil {
			return 0, fmt.Errorf("catalog sync: %s: annotations: %w", e.JSName, err)
		}
		if _, err := tx.ExecContext(ctx, insert,
			e.Server, e.Tool, e.JSName, e.Title, e.Description,
			input, output, e.ReadOnly, annotations); err != nil {
			return 0, fmt.Errorf("catalog sync: insert %s: %w", e.JSName, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("catalog sync: commit: %w", err)
	}
	committed = true

	if err := c.reload(ctx); err != nil {
		return 0, fmt.Errorf("catalog sync: %w", err)
	}
	return c.Len(), nil
}

// Entries returns every catalog entry ordered by JS name.
func (c *Catalog) Entries() []Entry {
	t := c.snapshot()
	if t == nil {
		return nil
	}
	out := make([]Entry, len(t.entries))
	copy(out, t.entries)
	return out
}

// Lookup resolves a JS name ("crm.list_orders").
func (c *Catalog) Lookup(jsName string) (Entry, bool) {
	t := c.snapshot()
	if t == nil {
		return Entry{}, false
	}
	return t.Lookup(jsName)
}

// Len returns the number of catalog entries.
func (c *Catalog) Len() int {
	t := c.snapshot()
	if t == nil {
		return 0
	}
	return t.Len()
}

// Search finds tools by full-text match, falling back to a substring match
// when the query contains characters the text index cannot represent or
// when full-text search returns nothing. Results are deduplicated by JS
// name, full-text hits first.
func (c *Catalog) Search(ctx context.Context, query string, limit int) ([]Hit, error) {
	q := strings.TrimSpace(query)
	if q == "" {
		return nil, errors.New("empty query")
	}
	if limit <= 0 {
		limit = 20
	}

	hits, err := c.searchRows(ctx, `
		SELECT js_name, server, tool_name, description
		FROM app.tool_catalog
		WHERE search_vector @@ websearch_to_tsquery('english', $1)
		ORDER BY ts_rank(search_vector, websearch_to_tsquery('english', $1)) DESC, js_name
		LIMIT $2`, q, limit)
	if err != nil {
		return nil, fmt.Errorf("search catalog: %w", err)
	}
	if needsSubstring(q) || len(hits) == 0 {
		sub, err := c.searchRows(ctx, `
			SELECT js_name, server, tool_name, description
			FROM app.tool_catalog
			WHERE js_name ILIKE $1 OR server ILIKE $1
			   OR tool_name ILIKE $1 OR description ILIKE $1
			ORDER BY js_name
			LIMIT $2`, "%"+escapeLike(q)+"%", limit)
		if err != nil {
			return nil, fmt.Errorf("search catalog: %w", err)
		}
		hits = mergeHits(hits, sub, limit)
	}
	return hits, nil
}

// Describe renders the TypeScript declarations of the named tools. Names
// are JS names ("crm.list_orders") or raw MCP pairs ("crm.list-orders").
func (c *Catalog) Describe(names []string) (string, error) {
	entries, missing := c.Resolve(names)
	if len(missing) > 0 {
		return "", unknownToolsError(missing)
	}
	return GenerateTypeScript(entries), nil
}

// Resolve maps names to entries, deduplicating and preserving order.
// Unresolved names are returned in the second value.
func (c *Catalog) Resolve(names []string) ([]Entry, []string) {
	var entries []Entry
	seen := make(map[string]bool, len(names))
	var missing []string
	for _, name := range names {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		e, ok := c.Lookup(name)
		if !ok {
			if server, tool, split := splitMCPName(name); split {
				e, ok = c.lookupMCP(server, tool)
			}
		}
		if !ok {
			missing = append(missing, name)
			continue
		}
		if seen[e.JSName] {
			continue
		}
		seen[e.JSName] = true
		entries = append(entries, e)
	}
	return entries, missing
}

// unknownToolsError is returned by Describe for unresolved names.
func unknownToolsError(missing []string) error {
	return fmt.Errorf("unknown tools: %s — call search_tools first", strings.Join(missing, ", "))
}

// lookupMCP resolves an MCP pair ("crm", "list-orders").
func (c *Catalog) lookupMCP(server, tool string) (Entry, bool) {
	t := c.snapshot()
	if t == nil {
		return Entry{}, false
	}
	return t.LookupMCP(server, tool)
}

func (c *Catalog) snapshot() *NameTable {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.table
}

// reload reads the catalog table and rebuilds the in-memory name table.
func (c *Catalog) reload(ctx context.Context) error {
	var rows []catalogRow
	err := c.db.SelectContext(ctx, &rows,
		`SELECT `+catalogCols+` FROM app.tool_catalog ORDER BY js_name`)
	if err != nil {
		return fmt.Errorf("load catalog: %w", err)
	}
	entries := make([]Entry, 0, len(rows))
	for _, r := range rows {
		entries = append(entries, Entry{
			Server:       r.Server,
			Tool:         r.Tool,
			JSName:       r.JSName,
			Title:        r.Title,
			Description:  r.Description,
			InputSchema:  r.InputSchema,
			OutputSchema: r.OutputSchema,
			ReadOnly:     r.ReadOnly,
			Annotations:  r.Annotations,
		})
	}
	c.mu.Lock()
	c.table = tableFromEntries(entries)
	c.mu.Unlock()
	return nil
}

// searchRows runs a search query and maps rows to hits.
func (c *Catalog) searchRows(ctx context.Context, query string, args ...any) ([]Hit, error) {
	var rows []struct {
		JSName      string `db:"js_name"`
		Server      string `db:"server"`
		Tool        string `db:"tool_name"`
		Description string `db:"description"`
	}
	if err := c.db.SelectContext(ctx, &rows, query, args...); err != nil {
		return nil, err
	}
	hits := make([]Hit, 0, len(rows))
	for _, r := range rows {
		hits = append(hits, Hit{
			Name:    r.JSName,
			Server:  r.Server,
			Tool:    r.Tool,
			Summary: summarize(r.Description),
		})
	}
	return hits, nil
}

// tableFromEntries builds a NameTable that trusts the JS names produced by
// the last sync (already collision-resolved by BuildNameTable).
func tableFromEntries(entries []Entry) *NameTable {
	t := &NameTable{
		entries: entries,
		byJS:    make(map[string]int, len(entries)),
		byMCP:   make(map[string]int, len(entries)),
	}
	for i, e := range entries {
		t.byJS[e.JSName] = i
		t.byMCP[e.Server+"\x00"+e.Tool] = i
	}
	return t
}

// entriesFromServers converts MCP tool lists into catalog entries.
func entriesFromServers(servers []mcpclient.ServerTools) []Entry {
	var entries []Entry
	for _, st := range servers {
		for _, t := range st.Tools {
			if t == nil {
				continue
			}
			e := Entry{
				Server:       st.Name,
				Tool:         t.Name,
				Title:        t.Title,
				Description:  t.Description,
				InputSchema:  asMap(t.InputSchema),
				OutputSchema: asMap(t.OutputSchema),
				Annotations:  annotationsMap(t.Annotations),
			}
			if t.Annotations != nil {
				e.ReadOnly = t.Annotations.ReadOnlyHint
			}
			entries = append(entries, e)
		}
	}
	return entries
}

// asMap normalizes a schema field to map[string]any, nil when absent.
// Client-side the SDK already decodes schemas to maps; anything else is
// remarshaled defensively.
func asMap(v any) map[string]any {
	switch s := v.(type) {
	case nil:
		return nil
	case map[string]any:
		return s
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return nil
		}
		var out map[string]any
		if err := json.Unmarshal(b, &out); err != nil {
			return nil
		}
		return out
	}
}

// annotationsMap flattens tool annotations into a jsonb-friendly map.
func annotationsMap(a *mcp.ToolAnnotations) map[string]any {
	if a == nil {
		return nil
	}
	b, err := json.Marshal(a)
	if err != nil {
		return nil
	}
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil || len(out) == 0 {
		return nil
	}
	return out
}

// splitMCPName splits "server.tool" on the first dot.
func splitMCPName(name string) (string, string, bool) {
	i := strings.Index(name, ".")
	if i <= 0 || i == len(name)-1 {
		return "", "", false
	}
	return name[:i], name[i+1:], true
}

// Compile-time interface checks.
var (
	_ driver.Valuer = jsonbMap(nil)
	_ sql.Scanner   = (*jsonbMap)(nil)
)

// needsSubstring reports whether a query contains characters that the
// full-text index cannot represent (anything but letters, digits and
// spaces).
func needsSubstring(q string) bool {
	for _, r := range q {
		if !(unicode.IsLetter(r) || unicode.IsDigit(r) || r == ' ') {
			return true
		}
	}
	return false
}

// escapeLike escapes LIKE wildcards in a user query.
func escapeLike(q string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(q)
}

// mergeHits merges hit lists, deduplicating by name and capping the result.
func mergeHits(primary, secondary []Hit, limit int) []Hit {
	seen := make(map[string]bool, len(primary)+len(secondary))
	out := make([]Hit, 0, len(primary)+len(secondary))
	for _, list := range [][]Hit{primary, secondary} {
		for _, h := range list {
			if seen[h.Name] {
				continue
			}
			seen[h.Name] = true
			out = append(out, h)
		}
	}
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

// summarize reduces a description to its first line, truncated.
func summarize(desc string) string {
	if i := strings.IndexByte(desc, '\n'); i >= 0 {
		desc = desc[:i]
	}
	desc = strings.TrimSpace(desc)
	if len(desc) > summaryLimit {
		return desc[:summaryLimit]
	}
	return desc
}

const catalogCols = "server, tool_name, js_name, title, description, input_schema, output_schema, read_only, annotations"

// catalogRow is one stored tool.
type catalogRow struct {
	Server       string   `db:"server"`
	Tool         string   `db:"tool_name"`
	JSName       string   `db:"js_name"`
	Title        string   `db:"title"`
	Description  string   `db:"description"`
	InputSchema  jsonbMap `db:"input_schema"`
	OutputSchema jsonbMap `db:"output_schema"`
	ReadOnly     bool     `db:"read_only"`
	Annotations  jsonbMap `db:"annotations"`
}

// jsonbMap is a jsonb object column: a JSON object or SQL NULL.
type jsonbMap map[string]any

// Value implements driver.Valuer.
func (m jsonbMap) Value() (driver.Value, error) {
	if m == nil {
		return nil, nil
	}
	b, err := json.Marshal(map[string]any(m))
	if err != nil {
		return nil, fmt.Errorf("marshal jsonb: %w", err)
	}
	return b, nil
}

// Scan implements sql.Scanner.
func (m *jsonbMap) Scan(src any) error {
	switch v := src.(type) {
	case nil:
		*m = nil
		return nil
	case []byte:
		return m.unmarshal(v)
	case string:
		return m.unmarshal([]byte(v))
	default:
		return fmt.Errorf("jsonbMap.Scan: unsupported source type %T", src)
	}
}

func (m *jsonbMap) unmarshal(b []byte) error {
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		return fmt.Errorf("unmarshal jsonb: %w", err)
	}
	*m = out
	return nil
}

// Compile-time interface checks.
var (
	_ driver.Valuer = jsonbMap(nil)
	_ sql.Scanner   = (*jsonbMap)(nil)
)
