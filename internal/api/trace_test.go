package api

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	"github.com/rscottlundgren/hybrid-model-gateway/internal/logging"
)

// traced runs one request through LogRequests and Trace, as main.go wires
// them, and returns the finished span and the main event.
func traced(t *testing.T, h http.Handler, req *http.Request) (sdktrace.ReadOnlySpan, map[string]any) {
	t.Helper()
	spans, ev := tracedAll(t, h, req)
	if len(spans) != 1 {
		t.Fatalf("got %d spans, want 1", len(spans))
	}
	return spans[0], ev
}

// tracedAll returns every span the request ended, in the order they ended.
func tracedAll(t *testing.T, h http.Handler, req *http.Request) ([]sdktrace.ReadOnlySpan, map[string]any) {
	t.Helper()
	sr := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(sr))
	var buf bytes.Buffer
	LogRequests(logging.New(&buf, slog.LevelInfo), Trace(tp, h)).ServeHTTP(httptest.NewRecorder(), req)
	return sr.Ended(), lastEvent(t, &buf)
}

func attr(s sdktrace.ReadOnlySpan, k string) attribute.Value {
	for _, a := range s.Attributes() {
		if string(a.Key) == k {
			return a.Value
		}
	}
	return attribute.Value{}
}

func TestTraceNamesTheSpanForTheRoute(t *testing.T) {
	span, ev := traced(t, NewHandler(Deps{}), httptest.NewRequest(http.MethodGet, "/v1/models", nil))

	if span.Name() != "GET /v1/models" || span.SpanKind() != trace.SpanKindServer {
		t.Errorf("span = %q, kind %v; want the route, server kind", span.Name(), span.SpanKind())
	}
	if attr(span, "http.route").AsString() != "GET /v1/models" || attr(span, "http.response.status_code").AsInt64() != 200 {
		t.Errorf("attributes = %v", span.Attributes())
	}
	if span.Status().Code == codes.Error {
		t.Error("a 200 marked the span as an error")
	}
	// The main event points at the span, and still has its route.
	if ev["trace_id"] != span.SpanContext().TraceID().String() || ev["span_id"] != span.SpanContext().SpanID().String() {
		t.Errorf("event trace_id/span_id = %v/%v, span %v", ev["trace_id"], ev["span_id"], span.SpanContext())
	}
	if ev["http.route"] != "GET /v1/models" {
		t.Errorf("event http.route = %v", ev["http.route"])
	}
}

func TestTraceMarksOnlyServerErrors(t *testing.T) {
	for _, c := range []struct {
		status int
		error  bool
	}{{404, false}, {502, true}} {
		h := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(c.status) })
		span, _ := traced(t, h, httptest.NewRequest(http.MethodGet, "/x", nil))
		if got := span.Status().Code == codes.Error; got != c.error {
			t.Errorf("status %d: span error = %v, want %v", c.status, got, c.error)
		}
		if span.Name() != "GET" {
			t.Errorf("unmatched path: span name = %q, want the method", span.Name())
		}
	}
}

func TestTraceContinuesTheCallersTrace(t *testing.T) {
	const parent = "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"
	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	req.Header.Set("traceparent", parent)

	span, ev := traced(t, NewHandler(Deps{}), req)
	if got := span.SpanContext().TraceID().String(); got != "4bf92f3577b34da6a3ce929d0e0e4736" {
		t.Errorf("trace ID = %s, want the caller's", got)
	}
	if got := span.Parent().SpanID().String(); got != "00f067aa0ba902b7" {
		t.Errorf("parent span = %s, want the caller's", got)
	}
	if !strings.HasPrefix(parent[3:], ev["trace_id"].(string)) {
		t.Errorf("event trace_id = %v", ev["trace_id"])
	}
}
