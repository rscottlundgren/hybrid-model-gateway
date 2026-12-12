package api

import (
	"context"
	"errors"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/rscottlundgren/hybrid-model-gateway/internal/backend"
	"github.com/rscottlundgren/hybrid-model-gateway/internal/openai"
)

// startBackendSpan starts a client span for one call to a backend, following
// the OpenTelemetry GenAI conventions: named "chat <provider model>", with
// the request's parameters as attributes. It lives here rather than in each
// backend, so every backend gets the same span.
//
// The tracer comes from the request's server span, so without tracing set
// up (a test calling the handler directly) the span does nothing.
func startBackendSpan(ctx context.Context, be backend.Backend, req *openai.ChatRequest) (context.Context, trace.Span) {
	model := backendModel(be)
	attrs := []attribute.KeyValue{
		attribute.String("gen_ai.operation.name", "chat"),
		attribute.String("hmg.backend", be.Name()),
		attribute.Bool("hmg.stream", req.Stream),
	}
	if p, ok := be.(interface{ Provider() string }); ok {
		attrs = append(attrs, attribute.String("gen_ai.provider.name", p.Provider()))
	}
	if model != "" {
		attrs = append(attrs, attribute.String("gen_ai.request.model", model))
	}
	if n := req.MaxOutputTokens(); n != nil {
		attrs = append(attrs, attribute.Int("gen_ai.request.max_tokens", *n))
	}
	if req.Temperature != nil {
		attrs = append(attrs, attribute.Float64("gen_ai.request.temperature", *req.Temperature))
	}

	name := "chat"
	if model != "" {
		name += " " + model
	}
	tracer := trace.SpanFromContext(ctx).TracerProvider().Tracer(instrumentation)
	return tracer.Start(ctx, name, trace.WithSpanKind(trace.SpanKindClient), trace.WithAttributes(attrs...))
}

// endBackendSpan records the answer, or the failure, and ends the span. A
// client that went away is noted but is not the backend's error.
func endBackendSpan(span trace.Span, res *backend.Result, err error) {
	defer span.End()
	if err != nil {
		switch {
		case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
			span.SetAttributes(attribute.String("error.type", "canceled"))
			return
		case errors.Is(err, backend.ErrBadConversation):
			span.SetAttributes(attribute.String("error.type", "bad_conversation"))
		default:
			span.SetAttributes(attribute.String("error.type", "backend_error"))
		}
		span.RecordError(err)
		span.SetStatus(codes.Error, "backend call failed")
		return
	}
	span.SetAttributes(
		attribute.String("gen_ai.response.model", res.Model),
		attribute.StringSlice("gen_ai.response.finish_reasons", []string{res.FinishReason}),
		attribute.Int("gen_ai.usage.input_tokens", res.InputTokens),
		attribute.Int("gen_ai.usage.output_tokens", res.OutputTokens),
	)
}

// backendModel is the provider's model ID, when the backend knows it before
// the call.
func backendModel(be backend.Backend) string {
	if m, ok := be.(interface{ ModelID() string }); ok {
		return m.ModelID()
	}
	return ""
}
