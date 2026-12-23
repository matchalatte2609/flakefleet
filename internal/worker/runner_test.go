package worker_test

import (
	"bytes"
	"context"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/matchalatte2609/flakefleet/internal/core"
	"github.com/matchalatte2609/flakefleet/internal/core/coretest"
	"github.com/matchalatte2609/flakefleet/internal/worker"
)

func buildSample(t *testing.T) core.Binary {
	t.Helper()
	path := filepath.Join(t.TempDir(), "sample.test")
	out, err := exec.Command("go", "test", "-c", "-o", path, "./testdata/sample").CombinedOutput()
	if err != nil {
		t.Fatalf("build sample: %v\n%s", err, out)
	}
	hash, err := core.HashFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return core.Binary{Path: path, Hash: hash}
}

func TestProcessRunner(t *testing.T) {
	binary := buildSample(t)
	runner := worker.ProcessRunner{}

	t.Run("contract", func(t *testing.T) { coretest.TestRunner(t, runner, binary) })

	t.Run("declared environment", func(t *testing.T) {
		got, err := runner.Run(context.Background(), binary,
			core.Test{Name: "TestEnv", Timeout: time.Minute, Env: map[string]string{"SAMPLE_VALUE": "yes"}})
		if err != nil || got.Outcome != core.OutcomePassed {
			t.Errorf("Run = %s, %v\n%s", got.Outcome, err, got.Output)
		}
	})

	t.Run("long output keeps the end", func(t *testing.T) {
		got, err := runner.Run(context.Background(), binary, core.Test{Name: "TestNoisy", Timeout: time.Minute})
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
		if len(got.Output) > 64<<10 || !bytes.Contains(got.Output, []byte("last line")) {
			t.Errorf("kept %d bytes", len(got.Output))
		}
	})

	t.Run("cancelled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if got, err := runner.Run(ctx, binary, core.Test{Name: "TestPass"}); err == nil {
			t.Errorf("Run = %s, want an error", got.Outcome)
		}
	})
}

func TestProcessRunnerRefusesChangedBinary(t *testing.T) {
	binary := buildSample(t)
	// As if the file had been rebuilt after the run was created.
	binary.Hash = "another-hash"
	result, err := worker.ProcessRunner{}.Run(context.Background(), binary, core.Test{Name: "TestPass"})
	if err == nil || !strings.Contains(err.Error(), "has changed") {
		t.Errorf("got result %+v and error %v", result, err)
	}
}
