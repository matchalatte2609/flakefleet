// Command worker claims test shards from a coordinator and runs them.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	"github.com/matchalatte2609/flakefleet/internal/core"
	"github.com/matchalatte2609/flakefleet/internal/worker"
	pb "github.com/matchalatte2609/flakefleet/proto/flakefleet/v1"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()

	host, err := os.Hostname()
	if err != nil {
		host = "worker"
	}
	coordinator := flag.String("coordinator", "127.0.0.1:7070", "gRPC address of the coordinator")
	id := flag.String("id", fmt.Sprintf("%s-%d", host, os.Getpid()), "name of this worker")
	parallel := flag.Int("parallel", 1, "how many tests to run at once")
	flag.Parse()

	conn, err := grpc.NewClient(*coordinator, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		slog.Error("connect", "error", err)
		os.Exit(1)
	}
	defer func() { _ = conn.Close() }()

	slog.Info("working", "id", *id, "coordinator", *coordinator, "parallel", *parallel)
	w := &worker.Worker{
		ID:         core.WorkerID(*id),
		Client:     pb.NewCoordinatorServiceClient(conn),
		Runner:     worker.ProcessRunner{},
		Clock:      core.SystemClock{},
		RetryDelay: time.Second,
		Parallel:   *parallel,
	}
	w.Run(ctx)
}
