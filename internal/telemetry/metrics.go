package telemetry

import (
	"net/http"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

type metrics struct {
	// Coordinator: the store.
	storeDuration *prometheus.HistogramVec
	runsCreated   prometheus.Counter
	testsCreated  prometheus.Counter
	shardsClaimed prometheus.Counter
	results       *prometheus.CounterVec
	testsFinished *prometheus.CounterVec
	testsExpired  *prometheus.CounterVec

	// Coordinator: HTTP.
	httpRequests *prometheus.CounterVec
	httpDuration *prometheus.HistogramVec
	httpInFlight prometheus.Gauge

	// Worker.
	testDuration *prometheus.HistogramVec
	testErrors   prometheus.Counter
	testsRunning prometheus.Gauge
}

func newMetrics() metrics {
	counter := func(name, help string) prometheus.Counter {
		return prometheus.NewCounter(prometheus.CounterOpts{Namespace: "flakefleet", Name: name, Help: help})
	}
	counters := func(name, help string, labels ...string) *prometheus.CounterVec {
		return prometheus.NewCounterVec(prometheus.CounterOpts{Namespace: "flakefleet", Name: name, Help: help}, labels)
	}
	gauge := func(name, help string) prometheus.Gauge {
		return prometheus.NewGauge(prometheus.GaugeOpts{Namespace: "flakefleet", Name: name, Help: help})
	}
	histograms := func(name, help string, buckets []float64, labels ...string) *prometheus.HistogramVec {
		return prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Namespace: "flakefleet", Name: name, Help: help, Buckets: buckets,
		}, labels)
	}
	return metrics{
		storeDuration: histograms("store_operation_duration_seconds", "Time taken by calls to the store.",
			prometheus.ExponentialBuckets(0.0005, 2, 14), "operation", "result"),
		runsCreated:   counter("runs_created_total", "Runs created."),
		testsCreated:  counter("tests_created_total", "Tests in the runs created."),
		shardsClaimed: counter("shards_claimed_total", "Shards leased to workers."),
		results:       counters("results_total", "Results reported by workers.", "receipt", "outcome"),
		testsFinished: counters("tests_finished_total", "Tests that reached a final state on a reported result or when their run was aborted.", "state"),
		testsExpired:  counters("tests_expired_total", "Tests taken back from an expired lease, by their new state.", "state"),

		httpRequests: counters("http_requests_total", "HTTP requests served.", "route", "method", "code"),
		httpDuration: histograms("http_request_duration_seconds", "Time taken by HTTP requests, event streams left out.",
			prometheus.DefBuckets, "route", "method"),
		httpInFlight: gauge("http_requests_in_flight", "HTTP requests being served, event streams included."),

		testDuration: histograms("test_duration_seconds", "Time taken by one execution of a test.",
			prometheus.ExponentialBuckets(0.005, 2, 15), "outcome"),
		testErrors:   counter("test_run_errors_total", "Tests that could not be run, so have no outcome."),
		testsRunning: gauge("tests_running", "Tests being run now."),
	}
}

func (m metrics) all() []prometheus.Collector {
	return []prometheus.Collector{
		m.storeDuration, m.runsCreated, m.testsCreated, m.shardsClaimed, m.results, m.testsFinished, m.testsExpired,
		m.httpRequests, m.httpDuration, m.httpInFlight,
		m.testDuration, m.testErrors, m.testsRunning,
	}
}

// MetricsHandler serves the metrics of this process in the Prometheus format.
// The coordinator has it at /metrics through HTTP; a worker serves it itself if
// it is to be scraped.
func (t *Telemetry) MetricsHandler() http.Handler {
	return promhttp.HandlerFor(t.registry, promhttp.HandlerOpts{})
}
