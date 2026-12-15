package api

import (
	"context"
	"log/slog"
	"net/http"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"

	"github.com/rscottlundgren/hybrid-model-gateway/internal/wide"
)

const instrumentation = "github.com/rscottlundgren/hybrid-model-gateway/internal/api"

// propagator reads W3C trace context (traceparent) and baggage from incoming
// requests, so a caller that traces can see the gateway's span as its child.
var propagator = propagation.NewCompositeTextMapPropagator(propagation.TraceContext{}, propagation.Baggage{})

// Trace wraps each request in a server span. It sits inside LogRequests, and
// puts the span's IDs on the main event so a log line leads to its trace.
//
// The span is named for the route ("POST /v1/chat/completions") once
// ServeMux has matched it; only 5xx responses mark the span as an error,
// the same rule the main event uses.
func Trace(tp trace.TracerProvider, next http.Handler) http.Handler {
	tracer := tp.Tracer(instrumentation)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := propagator.Extract(r.Context(), propagation.HeaderCarrier(r.Header))
		ctx, span := tracer.Start(ctx, r.Method,
			trace.WithSpanKind(trace.SpanKindServer),
			trace.WithAttributes(
				attribute.String("http.request.method", r.Method),
				attribute.String("url.path", r.URL.Path),
				// The collector keeps every trace from scripts/ask by this.
				attribute.String("user_agent.original", r.UserAgent()),
			))
		defer span.End()

		if sc := span.SpanContext(); sc.IsValid() {
			wide.Add(ctx, slog.String("trace_id", sc.TraceID().String()), slog.String("span_id", sc.SpanID().String()))
		}

		rec := &recorder{ResponseWriter: w}
		inner := r.WithContext(ctx)
		next.ServeHTTP(rec, inner)

		// ServeMux recorded the route on inner; pass it back out, as
		// ServeMux itself does, so LogRequests can put it on the main event.
		r.Pattern = inner.Pattern
		if r.Pattern != "" {
			span.SetName(r.Pattern)
			span.SetAttributes(attribute.String("http.route", r.Pattern))
		}
		status := rec.status
		if status == 0 {
			status = http.StatusOK
		}
		span.SetAttributes(attribute.Int("http.response.status_code", status))
		if status >= 500 {
			span.SetStatus(codes.Error, http.StatusText(status))
		}
	})
}

// step starts a child span for one step of handling a request (the key
// check, the routing decision, streaming the answer), so a trace shows
// where the time went, not only the backend call.
func step(ctx context.Context, name string, attrs ...attribute.KeyValue) (context.Context, trace.Span) {
	tracer := trace.SpanFromContext(ctx).TracerProvider().Tracer(instrumentation)
	return tracer.Start(ctx, name, trace.WithAttributes(attrs...))
}
