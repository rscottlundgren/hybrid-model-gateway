// Package wide collects the fields of a request's main event.
//
// The middleware starts an Event for each request and writes it once, when
// the request finishes. Code anywhere below it (the chat handler, a backend)
// adds fields through the request's context, so one line ends up describing
// the whole request: the "wide event".
package wide

import (
	"context"
	"log/slog"
	"sync"
)

// Event holds fields for one main event. It is safe for concurrent use.
type Event struct {
	mu    sync.Mutex
	attrs []slog.Attr
}

type key struct{}

// Start returns a context that carries a new, empty Event.
func Start(ctx context.Context) (context.Context, *Event) {
	e := &Event{}
	return context.WithValue(ctx, key{}, e), e
}

// Add sets fields on the context's Event. A field that is already set is
// replaced, so the event never has the same key twice. Without an Event (a
// test calling a handler directly, say) Add does nothing.
func Add(ctx context.Context, attrs ...slog.Attr) {
	e, _ := ctx.Value(key{}).(*Event)
	if e == nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, a := range attrs {
		e.set(a)
	}
}

func (e *Event) set(a slog.Attr) {
	for i := range e.attrs {
		if e.attrs[i].Key == a.Key {
			e.attrs[i] = a
			return
		}
	}
	e.attrs = append(e.attrs, a)
}

// Attrs returns a copy of the fields, in the order they were first set.
func (e *Event) Attrs() []slog.Attr {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]slog.Attr(nil), e.attrs...)
}
