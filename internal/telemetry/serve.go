package telemetry

import (
	"errors"
	"log/slog"
	"net"
	"net/http"
	"time"
)

// ServeMetrics serves GET /metrics on an address of its own, which keeps it off
// the public port. The returned function stops it. With no address it does
// nothing.
func (t *Telemetry) ServeMetrics(address string) (stop func(), err error) {
	if address == "" {
		return func() {}, nil
	}
	listener, err := net.Listen("tcp", address)
	if err != nil {
		return nil, err
	}
	mux := http.NewServeMux()
	mux.Handle("GET /metrics", t.MetricsHandler())
	server := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		if err := server.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
			slog.Error("metrics server stopped", "error", err)
		}
	}()
	slog.Info("serving metrics", "address", listener.Addr().String())
	return func() { _ = server.Close() }, nil
}
