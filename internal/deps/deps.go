// Package deps keeps the allowed dependencies in go.mod until real code imports them.
// Remove each import once another package uses it, and delete this package when empty.
package deps

import (
	// Blank imports on purpose: they stop go mod tidy from dropping these modules.
	_ "github.com/modelcontextprotocol/go-sdk/mcp"
)
