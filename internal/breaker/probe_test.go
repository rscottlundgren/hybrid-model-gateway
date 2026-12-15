package breaker

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

// The probe opens the breaker when checks fail, leaves it alone while it
// cools down, and closes it with the first good check afterwards.
func TestProbeOpensAndCloses(t *testing.T) {
	var healthy atomic.Bool
	var checks atomic.Int32
	b := New(2, 30*time.Millisecond)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go Probe(ctx, b, 5*time.Millisecond, time.Second, func(context.Context) error {
		checks.Add(1)
		if healthy.Load() {
			return nil
		}
		return errors.New("connection refused")
	})

	waitFor(t, "open", func() bool { return b.State() == Open })
	n := checks.Load()
	time.Sleep(15 * time.Millisecond) // half the cool-down
	if checks.Load() != n {
		t.Error("the probe kept checking while the breaker was open")
	}
	healthy.Store(true)
	waitFor(t, "closed", func() bool { return b.State() == Closed })
}

func TestProbeStopsWithContext(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		Probe(ctx, New(3, time.Second), time.Hour, time.Second, func(context.Context) error { return nil })
		close(done)
	}()
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Probe did not return after cancel")
	}
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("breaker never became %s", what)
		}
		time.Sleep(time.Millisecond)
	}
}
