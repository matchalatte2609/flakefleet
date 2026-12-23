package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/matchalatte2609/flakefleet/internal/core"
	"github.com/matchalatte2609/flakefleet/internal/httpapi"
)

const (
	// maxResponse is the most that is read of one answer of the API. The largest
	// is a test's attempts, each with up to 64 KiB of output before JSON escaping.
	maxResponse    = 8 << 20
	requestTimeout = 30 * time.Second
)

// client reads the coordinator's JSON API.
type client struct {
	base string
	http *http.Client
}

func newClient(apiURL string) (*client, error) {
	u, err := url.Parse(apiURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" ||
		u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, fmt.Errorf("the API URL %q must look like http://127.0.0.1:8080", apiURL)
	}
	return &client{
		base: strings.TrimRight(u.String(), "/"),
		http: &http.Client{
			Timeout: requestTimeout,
			// The API never redirects, so a redirect is not followed anywhere.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}, nil
}

// statusError is an answer of the API other than 200.
type statusError struct {
	code    int
	message string
}

func (e *statusError) Error() string {
	return fmt.Sprintf("the coordinator answered %d: %s", e.code, e.message)
}

func (c *client) get(ctx context.Context, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+path, nil)
	if err != nil {
		return err
	}
	res, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("cannot reach the coordinator at %s (is it running, and is the -api URL right?): %w",
			c.base, err)
	}
	defer func() { _ = res.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(res.Body, maxResponse+1))
	if err != nil {
		return fmt.Errorf("reading the answer of the coordinator at %s: %w", c.base, err)
	}
	if len(body) > maxResponse {
		return fmt.Errorf("the answer of the coordinator is larger than %d bytes, so it was not read", maxResponse)
	}
	if res.StatusCode >= 300 && res.StatusCode < 400 {
		return fmt.Errorf("the coordinator at %s answered with a redirect, which is not followed: check the -api URL",
			c.base)
	}
	if res.StatusCode != http.StatusOK {
		var failure struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(body, &failure) != nil || failure.Error == "" {
			failure.Error = http.StatusText(res.StatusCode)
		}
		message, _ := tail(failure.Error, 200)
		return &statusError{code: res.StatusCode, message: message}
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("the answer of %s is not from the flakefleet API: %w", c.base, err)
	}
	return nil
}

func runPath(id core.RunID) string {
	return "/api/runs/" + url.PathEscape(string(id))
}

func (c *client) run(ctx context.Context, id core.RunID) (httpapi.Run, error) {
	var run httpapi.Run
	if id == "" || id == "." || id == ".." || len(id) > 64 {
		return run, fmt.Errorf("%q is not a run id; run ids look like \"12\"", id)
	}
	err := c.get(ctx, runPath(id), &run)
	var status *statusError
	if errors.As(err, &status) && status.code == http.StatusNotFound {
		return run, fmt.Errorf("no run %q on the coordinator at %s. Check the run id; a coordinator "+
			"without a database forgets its runs when it restarts", id, c.base)
	}
	if err == nil && run.ID != id {
		return run, fmt.Errorf("the answer of %s is not from the flakefleet API: it is not about run %q", c.base, id)
	}
	return run, err
}

func (c *client) attempts(ctx context.Context, run core.RunID, test core.TestID) (httpapi.Attempts, error) {
	var out httpapi.Attempts
	err := c.get(ctx, runPath(run)+"/tests/"+url.PathEscape(string(test))+"/attempts", &out)
	return out, err
}

func (c *client) history(ctx context.Context, run core.RunID, test core.TestID) (httpapi.History, error) {
	var out httpapi.History
	err := c.get(ctx, runPath(run)+"/tests/"+url.PathEscape(string(test))+"/history", &out)
	return out, err
}
