package wide

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"testing"
)

func keys(as []slog.Attr) string {
	s := ""
	for _, a := range as {
		s += fmt.Sprintf("%s=%v ", a.Key, a.Value)
	}
	return s
}

func TestAddKeepsOrderAndReplaces(t *testing.T) {
	ctx, ev := Start(t.Context())
	Add(ctx, slog.String("gen_ai.request.model", "hmg-bedrock"), slog.Int("gen_ai.usage.input_tokens", 0))
	Add(ctx, slog.Bool("hmg.stream", true))
	Add(ctx, slog.Int("gen_ai.usage.input_tokens", 29)) // replaces, keeps its place

	want := "gen_ai.request.model=hmg-bedrock gen_ai.usage.input_tokens=29 hmg.stream=true "
	if got := keys(ev.Attrs()); got != want {
		t.Errorf("attrs = %q\nwant    %q", got, want)
	}
}

func TestAddWithoutEventDoesNothing(t *testing.T) {
	Add(context.Background(), slog.String("k", "v")) // must not panic
}

func TestAttrsIsACopy(t *testing.T) {
	ctx, ev := Start(t.Context())
	Add(ctx, slog.String("k", "v"))
	got := ev.Attrs()
	got[0] = slog.String("k", "changed")
	if ev.Attrs()[0].Value.String() != "v" {
		t.Error("changing the returned slice changed the event")
	}
}

func TestAddIsSafeAcrossGoroutines(t *testing.T) {
	ctx, ev := Start(t.Context())
	var wg sync.WaitGroup
	for i := range 50 {
		wg.Go(func() { Add(ctx, slog.Int(fmt.Sprint("k", i%10), i)) })
	}
	wg.Wait()
	if n := len(ev.Attrs()); n != 10 {
		t.Errorf("got %d fields, want 10 distinct keys", n)
	}
}
