package catalog

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

// GenerateTypeScript renders the TypeScript declarations that describe the
// sandbox tool surface: one interface pair per tool plus a trailing
// `declare const tools` namespace object. Rendering is deterministic:
// servers, tools and properties are emitted in alphabetical order.
func GenerateTypeScript(entries []Entry) string {
	g := &tsGen{seen: make(map[string]bool)}
	g.render(entries)
	return g.buf.String()
}

// tsGen accumulates the rendered declarations. Object schemas with
// properties become named interfaces, queued while their parent renders.
type tsGen struct {
	buf   strings.Builder
	seen  map[string]bool
	queue []pendingInterface
}

type pendingInterface struct {
	name   string
	schema map[string]any
}

func (g *tsGen) render(entries []Entry) {
	g.buf.WriteString("// Tool calls are available in the sandbox as `await tools.<server>.<tool>(input)`.\n")
	g.buf.WriteString("// Only the value you return and your console.log output are sent back.\n\n")

	byServer, servers := groupByServer(entries)
	for _, server := range servers {
		for _, e := range byServer[server] {
			g.renderEntry(e)
			g.drain()
		}
	}

	g.buf.WriteString("declare const tools: {\n")
	for _, server := range servers {
		g.buf.WriteString("  " + ident(server) + ": {\n")
		for _, e := range byServer[server] {
			_, method, ok := splitFirst(e.JSName)
			if !ok {
				continue
			}
			g.writeDoc(e.Description, "    ")
			g.buf.WriteString("    " + ident(method) + ": (input: " + g.inputType(e) +
				") => " + g.promiseType(e) + ";\n")
		}
		g.buf.WriteString("  };\n")
	}
	g.buf.WriteString("};\n")
}

// renderEntry emits the input and output interfaces of one tool.
func (g *tsGen) renderEntry(e Entry) {
	base := Pascal(e.JSName)
	if schemaHasProperties(e.InputSchema) {
		g.renderInterface(base+"Input", e.InputSchema)
		g.emitDefs(e.InputSchema)
	}
	if e.OutputSchema != nil {
		g.renderInterface(base+"Output", e.OutputSchema)
		g.emitDefs(e.OutputSchema)
	}
}

// inputType is the parameter type of the tool function.
func (g *tsGen) inputType(e Entry) string {
	if schemaHasProperties(e.InputSchema) {
		return Pascal(e.JSName) + "Input"
	}
	return "Record<string, never>"
}

// promiseType is the return type of the tool function.
func (g *tsGen) promiseType(e Entry) string {
	if e.OutputSchema != nil {
		return "Promise<" + Pascal(e.JSName) + "Output>"
	}
	return "Promise<any>"
}

// renderInterface writes one interface; properties are sorted and nested
// object schemas are queued as named interfaces.
func (g *tsGen) renderInterface(name string, schema map[string]any) {
	props, _ := schema["properties"].(map[string]any)
	required := requiredSet(schema)
	g.buf.WriteString("interface " + name + " {\n")
	for _, pname := range sortedKeys(props) {
		ps, _ := props[pname].(map[string]any)
		if ps == nil {
			ps = map[string]any{}
		}
		ts := g.tsType(ps, name, pname)
		g.writeDoc(schemaDescription(ps), "  ")
		optional := ""
		if !required[pname] {
			optional = "?"
		}
		g.buf.WriteString("  " + ident(pname) + optional + ": " + ts + ";\n")
	}
	g.buf.WriteString("}\n\n")
}

// emitDefs queues the root $defs of a schema as named interfaces or type
// aliases, so "$ref": "#/$defs/X" resolves.
func (g *tsGen) emitDefs(schema map[string]any) {
	defs, ok := schema["$defs"].(map[string]any)
	if !ok {
		return
	}
	for _, name := range sortedKeys(defs) {
		if s, ok := defs[name].(map[string]any); ok {
			g.enqueue(sanitizeIdent(name), s)
		}
	}
}

// drain renders every queued interface, including the ones queued while
// rendering (breadth-first, deterministic).
func (g *tsGen) drain() {
	for len(g.queue) > 0 {
		p := g.queue[0]
		g.queue = g.queue[1:]
		if schemaHasProperties(p.schema) {
			g.renderInterface(p.name, p.schema)
			continue
		}
		g.buf.WriteString("type " + p.name + " = " + g.tsType(p.schema, p.name, "Value") + ";\n\n")
	}
}

// enqueue registers a nested interface, first occurrence wins.
func (g *tsGen) enqueue(name string, schema map[string]any) {
	if g.seen[name] {
		return
	}
	g.seen[name] = true
	g.queue = append(g.queue, pendingInterface{name: name, schema: schema})
}

// tsType returns the TypeScript type expression of a JSON Schema
// subschema. Object schemas with properties become named interfaces
// (owner name + Pascal of the property).
func (g *tsGen) tsType(schema map[string]any, owner, prop string) string {
	if len(schema) == 0 {
		return "any"
	}
	if ref, ok := schema["$ref"].(string); ok {
		return refName(ref)
	}
	if alts, ok := schema["anyOf"].([]any); ok && len(alts) > 0 {
		return g.union(alts, owner, prop)
	}
	if alts, ok := schema["oneOf"].([]any); ok && len(alts) > 0 {
		return g.union(alts, owner, prop)
	}
	if enum, ok := schema["enum"].([]any); ok && len(enum) > 0 {
		return enumUnion(enum)
	}
	switch tv := schema["type"].(type) {
	case string:
		return g.kindType(tv, schema, owner, prop)
	case []any:
		return g.typeList(tv, schema, owner, prop)
	}
	return "any"
}

// kindType maps a single JSON Schema type to TypeScript.
func (g *tsGen) kindType(kind string, schema map[string]any, owner, prop string) string {
	switch kind {
	case "string":
		return "string"
	case "integer", "number":
		return "number"
	case "boolean":
		return "boolean"
	case "null":
		return "null"
	case "array":
		items := g.itemsType(schema, owner, prop)
		if strings.Contains(items, "|") {
			return "Array<" + items + ">"
		}
		return items + "[]"
	case "object":
		return g.objectType(schema, owner, prop)
	}
	return "any"
}

// typeList maps a type list such as ["string", "null"] to a union,
// keeping null last.
func (g *tsGen) typeList(types []any, schema map[string]any, owner, prop string) string {
	var parts []string
	hasNull := false
	for _, tv := range types {
		kind, ok := tv.(string)
		if !ok {
			continue
		}
		t := g.kindType(kind, schema, owner, prop)
		if t == "null" {
			hasNull = true
			continue
		}
		duplicated := false
		for _, p := range parts {
			if p == t {
				duplicated = true
				break
			}
		}
		if !duplicated {
			parts = append(parts, t)
		}
	}
	if hasNull {
		parts = append(parts, "null")
	}
	if len(parts) == 0 {
		return "any"
	}
	return strings.Join(parts, " | ")
}

// union maps anyOf/oneOf alternatives to a union. Alternatives are
// disambiguated with a numeric suffix so nested interfaces do not collide.
func (g *tsGen) union(alts []any, owner, prop string) string {
	var parts []string
	for i, a := range alts {
		s, ok := a.(map[string]any)
		if !ok {
			continue
		}
		altProp := fmt.Sprintf("%sAlt%d", prop, i+1)
		parts = append(parts, g.tsType(s, owner, altProp))
	}
	if len(parts) == 0 {
		return "any"
	}
	return strings.Join(parts, " | ")
}

// itemsType maps the items schema of an array.
func (g *tsGen) itemsType(schema map[string]any, owner, prop string) string {
	switch items := schema["items"].(type) {
	case map[string]any:
		return g.tsType(items, owner, prop)
	case []any:
		// tuple validation: keep the common denominator
		return "any"
	}
	return "any"
}

// objectType maps an object schema: with properties it becomes a named
// interface, otherwise a Record.
func (g *tsGen) objectType(schema map[string]any, owner, prop string) string {
	if schemaHasProperties(schema) {
		name := owner + Pascal(prop)
		g.enqueue(name, schema)
		return name
	}
	if ap, ok := schema["additionalProperties"].(map[string]any); ok && len(ap) > 0 {
		return "Record<string, " + g.tsType(ap, owner, prop+"Value") + ">"
	}
	return "Record<string, unknown>"
}

// enumUnion maps an enum to a union of literals.
func enumUnion(values []any) string {
	var parts []string
	for _, v := range values {
		switch v := v.(type) {
		case string:
			parts = append(parts, `"`+strings.ReplaceAll(v, `"`, `\"`)+`"`)
		case float64:
			parts = append(parts, strconv.FormatFloat(v, 'f', -1, 64))
		case bool:
			parts = append(parts, strconv.FormatBool(v))
		case nil:
			parts = append(parts, "null")
		}
	}
	if len(parts) == 0 {
		return "any"
	}
	return strings.Join(parts, " | ")
}

// refName turns "#/$defs/X" into the def's identifier.
func refName(ref string) string {
	if i := strings.LastIndex(ref, "/"); i >= 0 {
		ref = ref[i+1:]
	}
	return sanitizeIdent(ref)
}

// sanitizeIdent maps an arbitrary schema name to a valid TypeScript
// identifier fragment.
func sanitizeIdent(s string) string {
	var b strings.Builder
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	out := b.String()
	if out == "" {
		return "T"
	}
	if unicode.IsDigit(rune(out[0])) {
		return "T" + out
	}
	return out
}

// writeDoc writes an indented JSDoc block; empty descriptions are skipped.
func (g *tsGen) writeDoc(desc, indent string) {
	desc = strings.TrimSpace(desc)
	if desc == "" {
		return
	}
	lines := strings.Split(desc, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight(l, " \t")
	}
	if len(lines) == 1 {
		g.buf.WriteString(indent + "/** " + lines[0] + " */\n")
		return
	}
	g.buf.WriteString(indent + "/**\n")
	for _, l := range lines {
		if l == "" {
			g.buf.WriteString(indent + " *\n")
			continue
		}
		g.buf.WriteString(indent + " * " + l + "\n")
	}
	g.buf.WriteString(indent + " */\n")
}

// groupByServer groups entries by server namespace (the part before the
// first dot), returning the sorted server names.
func groupByServer(entries []Entry) (map[string][]Entry, []string) {
	byServer := make(map[string][]Entry)
	for _, e := range entries {
		server, _, ok := splitFirst(e.JSName)
		if !ok {
			continue
		}
		byServer[server] = append(byServer[server], e)
	}
	servers := sortedKeys(byServer)
	for _, server := range servers {
		list := byServer[server]
		sort.Slice(list, func(i, j int) bool { return list[i].JSName < list[j].JSName })
	}
	return byServer, servers
}

// splitFirst splits a JS name at the first dot ("crm.list_orders").
func splitFirst(jsName string) (string, string, bool) {
	i := strings.Index(jsName, ".")
	if i <= 0 || i == len(jsName)-1 {
		return "", "", false
	}
	return jsName[:i], jsName[i+1:], true
}

// Pascal converts a JS name into a PascalCase type name:
// "crm.list_orders" → "CrmListOrders".
func Pascal(jsName string) string {
	var b strings.Builder
	for _, frag := range strings.FieldsFunc(jsName, func(r rune) bool {
		return !(unicode.IsLetter(r) || unicode.IsDigit(r))
	}) {
		runes := []rune(frag)
		b.WriteRune(unicode.ToUpper(runes[0]))
		b.WriteString(strings.ToLower(string(runes[1:])))
	}
	return b.String()
}

// ident renders a property or method name, quoting it when it is not a
// plain TypeScript identifier.
func ident(name string) string {
	if isPlainIdent(name) {
		return name
	}
	b, err := json.Marshal(name)
	if err != nil {
		return sanitizeIdent(name)
	}
	return string(b)
}

func isPlainIdent(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		switch {
		case r == '_' || r == '$' || unicode.IsLetter(r):
			continue
		case i > 0 && unicode.IsDigit(r):
			continue
		default:
			return false
		}
	}
	return true
}

// schemaHasProperties reports whether an object schema declares properties.
func schemaHasProperties(schema map[string]any) bool {
	if schema == nil {
		return false
	}
	props, _ := schema["properties"].(map[string]any)
	return len(props) > 0
}

func requiredSet(schema map[string]any) map[string]bool {
	required := map[string]bool{}
	if list, ok := schema["required"].([]any); ok {
		for _, v := range list {
			if s, ok := v.(string); ok {
				required[s] = true
			}
		}
	}
	return required
}

func schemaDescription(schema map[string]any) string {
	s, _ := schema["description"].(string)
	return s
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
