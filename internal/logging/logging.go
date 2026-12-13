// Package logging writes the gateway's logs as one flat JSON object per line,
// with OpenTelemetry's severity model:
//
//	{"timestamp":"2026-12-12T02:30:00.123Z","severity_text":"INFO",
//	 "severity_number":9,"message":"listening","event.name":"process.start"}
//
// Go's slog names four levels; OpenTelemetry has six. TRACE and FATAL are
// slog levels four below Debug and four above Error.
package logging

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"

	"go.opentelemetry.io/otel/trace"
)

// The two OpenTelemetry levels slog does not name.
const (
	LevelTrace = slog.LevelDebug - 4
	LevelFatal = slog.LevelError + 4
)

// severity maps an slog level to OpenTelemetry's severity text and the
// lowest number of its range (TRACE 1-4, DEBUG 5-8, INFO 9-12, WARN 13-16,
// ERROR 17-20, FATAL 21-24).
func severity(l slog.Level) (string, int) {
	switch {
	case l < slog.LevelDebug:
		return "TRACE", 1
	case l < slog.LevelInfo:
		return "DEBUG", 5
	case l < slog.LevelWarn:
		return "INFO", 9
	case l < slog.LevelError:
		return "WARN", 13
	case l < LevelFatal:
		return "ERROR", 17
	default:
		return "FATAL", 21
	}
}

// ParseLevel reads a level name: trace, debug, info, warn, error or fatal,
// in any case.
func ParseLevel(s string) (slog.Level, error) {
	switch strings.ToLower(s) {
	case "trace":
		return LevelTrace, nil
	case "fatal":
		return LevelFatal, nil
	case "debug", "info", "warn", "error":
		var l slog.Level
		err := l.UnmarshalText([]byte(s))
		return l, err
	}
	return 0, fmt.Errorf("unknown log level %q", s)
}

// New returns a logger that writes records at or above min to w.
func New(w io.Writer, min slog.Level) *slog.Logger {
	h := slog.NewJSONHandler(w, &slog.HandlerOptions{
		Level:       min,
		ReplaceAttr: replaceAttr,
	})
	return slog.New(otelHandler{h})
}

// replaceAttr renames slog's built-in keys to the standard's names.
func replaceAttr(groups []string, a slog.Attr) slog.Attr {
	if len(groups) > 0 {
		return a
	}
	switch a.Key {
	case slog.TimeKey:
		return slog.String("timestamp", a.Value.Time().UTC().Format("2006-01-02T15:04:05.000Z"))
	case slog.LevelKey:
		text, _ := severity(a.Value.Any().(slog.Level))
		return slog.String("severity_text", text)
	case slog.MessageKey:
		a.Key = "message"
	}
	return a
}

// otelHandler adds severity_number, which ReplaceAttr cannot do because it
// turns one attribute into one attribute, and the trace and span IDs of the
// request a line was logged for, so every line of a request (a backend
// error, say) can be found from its trace ID, not only its main event.
type otelHandler struct{ slog.Handler }

func (h otelHandler) Handle(ctx context.Context, r slog.Record) error {
	_, n := severity(r.Level)
	r.AddAttrs(slog.Int("severity_number", n))
	if sc := trace.SpanContextFromContext(ctx); sc.IsValid() && !hasAttr(r, "trace_id") {
		r.AddAttrs(slog.String("trace_id", sc.TraceID().String()), slog.String("span_id", sc.SpanID().String()))
	}
	return h.Handler.Handle(ctx, r)
}

func hasAttr(r slog.Record, key string) bool {
	found := false
	r.Attrs(func(a slog.Attr) bool {
		found = a.Key == key
		return !found
	})
	return found
}

func (h otelHandler) WithAttrs(as []slog.Attr) slog.Handler {
	return otelHandler{h.Handler.WithAttrs(as)}
}

func (h otelHandler) WithGroup(name string) slog.Handler {
	return otelHandler{h.Handler.WithGroup(name)}
}

// Fatal logs at FATAL and exits with status 1. Use it only when the process
// cannot start or cannot work at all.
func Fatal(l *slog.Logger, msg string, args ...any) {
	l.Log(context.Background(), LevelFatal, msg, args...)
	os.Exit(1)
}

// Compile-time check that otelHandler is a full slog.Handler.
var _ slog.Handler = otelHandler{}
