package telemetry

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

// HTTP is Instrument with GET /metrics added. /metrics has no authentication,
// so a public port takes Instrument instead, and MetricsHandler goes on a port
// of its own.
func (t *Telemetry) HTTP(next http.Handler) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /metrics", t.MetricsHandler())
	mux.Handle("/", t.Instrument(next))
	return mux
}

// Instrument measures and traces the requests that next serves. A traceparent
// header on a request is continued.
func (t *Telemetry) Instrument(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.serve(next, w, r) })
}

func (t *Telemetry) serve(next http.Handler, w http.ResponseWriter, r *http.Request) {
	method := methodLabel(r.Method)
	ctx := propagator.Extract(r.Context(), propagation.HeaderCarrier(r.Header))
	ctx, span := t.tracer.Start(ctx, "HTTP "+method, trace.WithSpanKind(trace.SpanKindServer))
	// A ServeMux sets Pattern on the request it is given, so keep hold of it.
	r = r.WithContext(ctx)
	// Left by the outer mux, and no use as a route.
	r.Pattern = ""
	recorder := &statusRecorder{ResponseWriter: w}
	start := time.Now()
	t.metrics.httpInFlight.Inc()
	// Deferred, so that a handler that panics is still counted.
	completed := false
	defer func() {
		t.metrics.httpInFlight.Dec()
		status := recorder.status
		switch {
		case !completed:
			status = http.StatusInternalServerError
		case status == 0:
			status = http.StatusOK
		}
		// The pattern, not the path, so that run IDs do not become labels.
		route := "other"
		if r.Pattern != "" {
			route = r.Pattern[strings.Index(r.Pattern, " ")+1:]
		}
		t.metrics.httpRequests.WithLabelValues(route, method, strconv.Itoa(status)).Inc()
		if !strings.HasPrefix(recorder.Header().Get("Content-Type"), "text/event-stream") {
			t.metrics.httpDuration.WithLabelValues(route, method).Observe(since(start))
		}
		span.SetName("HTTP " + method + " " + route)
		span.SetAttributes(
			attribute.String("http.request.method", method),
			attribute.String("http.route", route),
			attribute.Int("http.response.status_code", status),
		)
		if status >= http.StatusInternalServerError {
			span.SetStatus(codes.Error, "failed")
		}
		span.End()
	}()
	next.ServeHTTP(recorder, r)
	completed = true
}

// methodLabel keeps the method label to a fixed set: a client can send any word.
func methodLabel(method string) string {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch,
		http.MethodDelete, http.MethodOptions:
		return method
	default:
		return "OTHER"
	}
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int) {
	// 1xx answers come before the one that counts.
	if s.status == 0 && code >= http.StatusOK {
		s.status = code
	}
	s.ResponseWriter.WriteHeader(code)
}

// Unwrap lets http.ResponseController flush and set deadlines, which the event
// stream needs.
func (s *statusRecorder) Unwrap() http.ResponseWriter { return s.ResponseWriter }
