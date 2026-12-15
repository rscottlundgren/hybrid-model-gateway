package api

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/rscottlundgren/hybrid-model-gateway/internal/wide"
)

// LogRequests writes one main event per request, once, when the request
// finishes. Handlers below it add fields with wide.Add (the backend, model
// and token counts, for example), so the one line is the request's wide
// event.
//
// Following the telemetry standard, the event's timestamp is when the work
// started, not when the line was written.
func LogRequests(l *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &recorder{ResponseWriter: w}
		ctx, fields := wide.Start(r.Context())
		// ServeMux records the matched route on the request it is given, so
		// read Pattern from r after this, not from the caller's copy.
		r = r.WithContext(ctx)

		next.ServeHTTP(rec, r)

		status := rec.status
		if status == 0 && r.Context().Err() != nil {
			// The client left before anything was written: nginx's 499
			// ("client closed request"), not the 200 net/http would log.
			status = StatusClientClosedRequest
		} else if status == 0 {
			status = http.StatusOK // nothing written: net/http sends 200
		}
		level := slog.LevelInfo
		if status >= 500 {
			level = slog.LevelError
		}
		ctx = context.WithoutCancel(ctx)
		if !l.Enabled(ctx, level) {
			return
		}

		durationMS := float64(time.Since(start).Microseconds()) / 1000
		ev := slog.NewRecord(start, level, "request", 0)
		ev.AddAttrs(
			slog.Bool("main", true),
			slog.String("event.name", "http.server.request"),
			slog.String("http.request.method", r.Method),
			slog.String("url.path", r.URL.Path),
			slog.Int("http.response.status_code", status),
			slog.Int64("http.response.body.size", rec.bytes),
			slog.Float64("duration_ms", durationMS),
			slog.Bool("error", status >= 500),
		)
		// The route template (e.g. "GET /v1/models"), set by ServeMux once
		// it matched; absent for unmatched paths.
		if r.Pattern != "" {
			ev.AddAttrs(slog.String("http.route", r.Pattern))
		}
		if ua := r.UserAgent(); ua != "" {
			ev.AddAttrs(slog.String("user_agent.original", ua))
		}
		attrs := fields.Attrs()
		ev.AddAttrs(attrs...)
		// What happened, in plain English (issue #8), worked out from the
		// event's own fields so the two can never disagree.
		byKey := make(map[string]slog.Value, len(attrs))
		for _, a := range attrs {
			byKey[a.Key] = a.Value
		}
		outcome, sentence := explain(r.URL.Path, status, durationMS, byKey)
		ev.AddAttrs(slog.String("hmg.outcome", outcome), slog.String("hmg.explanation", sentence))
		_ = l.Handler().Handle(ctx, ev)
	})
}

// recorder notes the status code and body size a handler writes.
type recorder struct {
	http.ResponseWriter
	status int
	bytes  int64
}

func (r *recorder) WriteHeader(code int) {
	if r.status == 0 {
		r.status = code
	}
	r.ResponseWriter.WriteHeader(code)
}

func (r *recorder) Write(b []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	n, err := r.ResponseWriter.Write(b)
	r.bytes += int64(n)
	return n, err
}

// Flush passes streaming through: without it, a server-sent event stream
// would sit in a buffer until the response ended.
func (r *recorder) Flush() {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	if f, ok := r.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Unwrap lets http.ResponseController reach the real writer.
func (r *recorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

// StatusClientClosedRequest is logged when the client went away before the
// gateway wrote anything. It is below 500, so it doesn't count against the
// SLO: clients also cancel on purpose (a stop button in an editor).
const StatusClientClosedRequest = 499
