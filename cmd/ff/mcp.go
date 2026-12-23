package main

import (
	"context"
	"flag"
	"fmt"
	"io"

	"github.com/matchalatte2609/flakefleet/internal/mcp"
)

// serveMCP serves the MCP tools on stdin and stdout, so nothing else may write
// to stdout.
func serveMCP(ctx context.Context, args []string, stderr io.Writer) int {
	flags := flag.NewFlagSet("ff mcp", flag.ContinueOnError)
	flags.SetOutput(stderr)
	api := flags.String("api", defaultAPI, "address of the coordinator's API")
	if err := flags.Parse(args); err != nil || flags.NArg() != 0 {
		_, _ = fmt.Fprintln(stderr, usage)
		return exitError
	}
	if err := mcp.Serve(ctx, *api); err != nil {
		_, _ = fmt.Fprintln(stderr, "ff:", err)
		return exitError
	}
	return exitOK
}
