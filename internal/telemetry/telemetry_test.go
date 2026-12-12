package telemetry

import (
	"testing"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"
)

// setup calls Setup and returns the exporter name and one ended span.
func setup(t *testing.T) (string, sdktrace.ReadOnlySpan) {
	t.Helper()
	tp, exporter, err := Setup(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tp.Shutdown(t.Context()) })
	_, span := tp.Tracer("test").Start(t.Context(), "probe")
	span.End()
	return exporter, span.(sdktrace.ReadOnlySpan)
}

func serviceName(s sdktrace.ReadOnlySpan) string {
	for _, a := range s.Resource().Attributes() {
		if a.Key == "service.name" {
			return a.Value.AsString()
		}
	}
	return ""
}

func TestSetupRecordsWithoutExporting(t *testing.T) {
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "")
	t.Setenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT", "")
	exporter, span := setup(t)
	if exporter != "none" {
		t.Errorf("exporter = %q, want none without an endpoint", exporter)
	}
	// Spans still get IDs, so the main event can carry a trace_id.
	if !span.SpanContext().IsValid() {
		t.Error("span has no valid IDs")
	}
	if got := serviceName(span); got != ServiceName {
		t.Errorf("service.name = %q, want %q", got, ServiceName)
	}
}

func TestSetupExportsWhenAnEndpointIsSet(t *testing.T) {
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "http://127.0.0.1:4318")
	if exporter, _ := setup(t); exporter != "otlp" {
		t.Errorf("exporter = %q, want otlp", exporter)
	}
}

func TestSetupServiceNameFromEnv(t *testing.T) {
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "")
	t.Setenv("OTEL_SERVICE_NAME", "hmg-test")
	if _, span := setup(t); serviceName(span) != "hmg-test" {
		t.Errorf("service.name = %q, want OTEL_SERVICE_NAME to win", serviceName(span))
	}
}
