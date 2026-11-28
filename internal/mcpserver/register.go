// Package mcpserver registers the demo business tools on an MCP server,
// split by profile: "crm" or "billing". Every tool declares typed input
// and output structs so the SDK generates inputSchema AND outputSchema.
package mcpserver

import (
	"errors"
	"fmt"
	"reflect"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/codemode/codemode/internal/biz"
)

// toolSet accumulates registration state so tool definitions stay one-liners.
type toolSet struct {
	srv *mcp.Server
	st  *biz.Store
	err error
}

// addTool registers a typed tool, deriving its output schema with the right
// mappings for the custom nullable column types: they marshal to JSON null
// or a scalar, which plain struct inference cannot express.
// (A free function because Go methods cannot have type parameters.)
func addTool[In, Out any](ts *toolSet, t *mcp.Tool, h mcp.ToolHandlerFor[In, Out]) {
	if ts.err != nil {
		return
	}
	outSchema, err := jsonschema.For[Out](&jsonschema.ForOptions{
		TypeSchemas: map[reflect.Type]*jsonschema.Schema{
			reflect.TypeFor[biz.NullTime](): {Types: []string{"string", "null"}, Format: "date-time"},
			reflect.TypeFor[biz.NullID]():   {Types: []string{"integer", "null"}},
		},
	})
	if err != nil {
		ts.err = fmt.Errorf("output schema for tool %q: %w", t.Name, err)
		return
	}
	t.OutputSchema = outSchema
	mcp.AddTool(ts.srv, t, h)
}

// Register installs the tool set of the given profile on the server.
func Register(server *mcp.Server, profile string, st *biz.Store) error {
	switch profile {
	case "crm":
		return registerCRM(server, st)
	case "billing":
		return registerBilling(server, st)
	default:
		return fmt.Errorf("unknown mcp profile %q: use crm or billing", profile)
	}
}

func errEmptyQuery() error {
	return errors.New("query must not be empty")
}

// toolErr converts a business error into a tool-level error result
// (IsError=true) so the model can read the message and react.
func toolErr(err error) *mcp.CallToolResult {
	res := &mcp.CallToolResult{}
	res.SetError(err)
	return res
}

func readOnly() *mcp.ToolAnnotations {
	return &mcp.ToolAnnotations{ReadOnlyHint: true}
}

func writeOnly() *mcp.ToolAnnotations {
	return &mcp.ToolAnnotations{ReadOnlyHint: false}
}

// clampLimit applies the default and maximum page size.
func clampLimit(v, def, max int) int {
	if v <= 0 {
		return def
	}
	if v > max {
		return max
	}
	return v
}

func clampOffset(v int) int {
	if v < 0 {
		return 0
	}
	return v
}
