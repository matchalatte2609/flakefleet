package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/matchalatte2609/flakefleet/internal/core"
	"github.com/matchalatte2609/flakefleet/internal/httpapi"
)

// loadSuite hashes a compiled test binary and asks it for the tests it holds.
func loadSuite(ctx context.Context, path string, timeout time.Duration) (httpapi.Suite, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return httpapi.Suite{}, err
	}
	file, err := os.Open(path)
	if err != nil {
		return httpapi.Suite{}, err
	}
	defer func() { _ = file.Close() }()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return httpapi.Suite{}, fmt.Errorf("hash %s: %w", path, err)
	}

	listCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(listCtx, path, "-test.list=^Test").Output()
	if err != nil {
		return httpapi.Suite{}, fmt.Errorf("list tests of %s: %w", path, err)
	}
	suite := httpapi.Suite{Binary: core.Binary{Path: path, Hash: hex.EncodeToString(hash.Sum(nil))}}
	for line := range strings.Lines(string(out)) {
		// Skip anything that TestMain printed.
		name := strings.TrimSpace(line)
		if strings.HasPrefix(name, "Test") && !strings.ContainsAny(name, " \t") {
			suite.Tests = append(suite.Tests, core.Test{Name: name, Timeout: timeout})
		}
	}
	if len(suite.Tests) == 0 {
		return httpapi.Suite{}, fmt.Errorf("%s holds no tests", path)
	}
	return suite, nil
}
