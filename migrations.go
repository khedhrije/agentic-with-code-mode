// Package codemode is the module root. It exposes the embedded SQL
// migrations so every binary (api, sandbox, mcp-server) can apply them
// without depending on files next to the executable.
package codemode

import "embed"

//go:embed migrations/*.sql
var MigrationsFS embed.FS
