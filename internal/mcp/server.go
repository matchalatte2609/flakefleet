package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"

	"github.com/google/jsonschema-go/jsonschema"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

const instructions = "These tools read the test runs of a flakefleet coordinator. To say why a run failed, " +
	"call list_failures with the run id first: it names the failed, timed out and flaky tests and shows the " +
	"end of each one's output. Call get_attempt_log for more output of one test, and flake_history to tell " +
	"a flaky test from a real failure. " + outputWarning

// Serve runs the MCP server over stdin and stdout against the coordinator API
// at apiURL, such as http://127.0.0.1:8080, until the client closes stdin or
// ctx ends. Nothing else may be written to stdout while it runs.
func Serve(ctx context.Context, apiURL string) error {
	server, err := newServer(apiURL)
	if err != nil {
		return err
	}
	if err := server.Run(ctx, &sdk.StdioTransport{}); err != nil && !errors.Is(err, context.Canceled) {
		return err
	}
	return nil
}

// newServer builds the server. It does not call the API, so that it starts
// whether or not the coordinator is up yet.
func newServer(apiURL string) (*sdk.Server, error) {
	c, err := newClient(apiURL)
	if err != nil {
		return nil, err
	}
	server := sdk.NewServer(&sdk.Implementation{Name: "flakefleet", Version: "0.1.0"},
		&sdk.ServerOptions{Instructions: instructions})

	runID := idSchema(`The id of the run, such as "12".`)
	test := idSchema(`The test's name, such as "TestCheckout", or its test_id, as list_failures shows them.`)

	addTool(server, "list_failures",
		"Start here to find out why a test run failed. Returns whether the run is finished, how many tests "+
			"are in each state, and every FAILED, TIMED_OUT and FLAKY test with its name, the outcomes of its "+
			"attempts and the end of its last failing output. "+outputWarning,
		object([]string{"run_id"}, map[string]*jsonschema.Schema{"run_id": runID}),
		c.listFailures)
	addTool(server, "get_attempt_log",
		"Returns the recorded executions of one test in one run, oldest first: outcome, worker, duration and "+
			"output. Long output is cut from the start. Use it when the excerpt of list_failures is not enough; "+
			"set attempt to read more of a single execution. "+outputWarning,
		object([]string{"run_id", "test"}, map[string]*jsonschema.Schema{
			"run_id": runID, "test": test,
			"attempt": {Type: "integer", Description: "Read only this attempt, counted from 1, with more " +
				"of its output. Leave out to see all attempts."},
		}),
		c.attemptLog)
	addTool(server, "flake_history",
		"Returns how one test has ended across all runs of the same test binary as the given run, and whether "+
			"that makes it flaky (both passed and failed) or consistently failing.",
		object([]string{"run_id", "test"}, map[string]*jsonschema.Schema{"run_id": runID, "test": test}),
		c.flakeHistory)
	return server, nil
}

// addTool adds a read-only tool. An error of call becomes a tool result with
// IsError set, which the model can read.
func addTool[In, Out any](server *sdk.Server, name, description string, input *jsonschema.Schema,
	call func(context.Context, In) (Out, error),
) {
	closed := false
	sdk.AddTool(server, &sdk.Tool{
		Name: name, Description: description, InputSchema: input,
		Annotations: &sdk.ToolAnnotations{ReadOnlyHint: true, IdempotentHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, _ *sdk.CallToolRequest, in In) (*sdk.CallToolResult, any, error) {
		out, err := call(ctx, in)
		if err != nil {
			return nil, nil, err
		}
		// Encoded here rather than by the SDK, which writes each <, > and & of a
		// test's output as six bytes, and would send the result twice.
		var text bytes.Buffer
		encoder := json.NewEncoder(&text)
		encoder.SetEscapeHTML(false)
		if err := encoder.Encode(out); err != nil {
			return nil, nil, err
		}
		return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: text.String()}}}, nil, nil
	})
}

func object(required []string, properties map[string]*jsonschema.Schema) *jsonschema.Schema {
	return &jsonschema.Schema{
		Type: "object", Properties: properties, Required: required,
		AdditionalProperties: &jsonschema.Schema{Not: &jsonschema.Schema{}},
	}
}

func idSchema(description string) *jsonschema.Schema {
	return &jsonschema.Schema{Types: []string{"string", "integer"}, Description: description}
}
