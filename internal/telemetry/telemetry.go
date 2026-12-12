// Package telemetry sets up OpenTelemetry tracing for the gateway.
//
// It follows the standard OTEL_* environment variables rather than adding
// gateway-specific ones: OTEL_EXPORTER_OTLP_ENDPOINT (or
// OTEL_EXPORTER_OTLP_TRACES_ENDPOINT) turns on export over OTLP/HTTP, and
// OTEL_SERVICE_NAME and OTEL_RESOURCE_ATTRIBUTES add to the resource.
package telemetry

import (
	"context"
	"fmt"
	"os"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
)

// ServiceName is the default service.name; OTEL_SERVICE_NAME overrides it.
const ServiceName = "hybrid-model-gateway"

// Setup returns a tracer provider and the exporter it uses ("otlp" or
// "none"). Spans are always recorded, so every request has a trace ID to
// log even when nothing is exported; they leave the process only when an
// OTLP endpoint is set. The caller must Shutdown the provider to flush.
func Setup(ctx context.Context) (*sdktrace.TracerProvider, string, error) {
	res, err := resource.New(ctx,
		resource.WithAttributes(attribute.String("service.name", ServiceName)),
		resource.WithTelemetrySDK(),
		resource.WithFromEnv(), // later options win: env overrides the default name
	)
	if err != nil {
		return nil, "", fmt.Errorf("telemetry resource: %w", err)
	}

	opts := []sdktrace.TracerProviderOption{sdktrace.WithResource(res)}
	exporter := "none"
	if os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT") != "" || os.Getenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT") != "" {
		exp, err := otlptracehttp.New(ctx) // reads the OTEL_EXPORTER_OTLP_* variables
		if err != nil {
			return nil, "", fmt.Errorf("OTLP trace exporter: %w", err)
		}
		opts = append(opts, sdktrace.WithBatcher(exp))
		exporter = "otlp"
	}
	return sdktrace.NewTracerProvider(opts...), exporter, nil
}
