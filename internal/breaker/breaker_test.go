package breaker

import (
	"sync"
	"testing"
	"time"
)

// clock is a settable time source.
type clock struct{ t time.Time }

func (c *clock) now() time.Time      { return c.t }
func (c *clock) add(d time.Duration) { c.t = c.t.Add(d) }
func newBreaker(c *clock) (*Breaker, *[]Transition) {
	var log []Transition
	b := New(3, 10*time.Second)
	b.Now = c.now
	b.OnTransition = func(t Transition) { log = append(log, t) }
	return b, &log
}

func TestOpensAfterThresholdFailuresInARow(t *testing.T) {
	c := &clock{t: time.Unix(0, 0)}
	b, log := newBreaker(c)

	b.Failure("a")
	b.Failure("b")
	b.Success("reset") // a success breaks the run
	b.Failure("c")
	b.Failure("d")
	if b.State() != Closed || !b.Allow() {
		t.Fatal("two failures in a row must not open it")
	}
	b.Failure("e")
	if b.State() != Open || b.Allow() {
		t.Fatal("three failures in a row must open it and refuse calls")
	}
	if len(*log) != 1 || (*log)[0] != (Transition{From: Closed, To: Open, Reason: "e", Failures: 3}) {
		t.Errorf("transitions = %+v", *log)
	}
}

func TestHalfOpenTrialCloses(t *testing.T) {
	c := &clock{t: time.Unix(0, 0)}
	b, log := newBreaker(c)
	for range 3 {
		b.Failure("down")
	}

	c.add(9 * time.Second)
	if b.Allow() {
		t.Fatal("still cooling down: must refuse")
	}
	c.add(1 * time.Second)
	if !b.Allow() {
		t.Fatal("cool-down over: one trial must be allowed")
	}
	if b.Allow() {
		t.Fatal("only one trial at a time")
	}
	b.Success("probe ok")
	if b.State() != Closed || !b.Allow() || !b.Allow() {
		t.Fatal("a successful trial must close it")
	}
	want := []State{Open, HalfOpen, Closed}
	for i, tr := range *log {
		if tr.To != want[i] {
			t.Errorf("transition %d to %v, want %v", i, tr.To, want[i])
		}
	}
}

func TestFailedTrialReopens(t *testing.T) {
	c := &clock{t: time.Unix(0, 0)}
	b, _ := newBreaker(c)
	for range 3 {
		b.Failure("down")
	}
	c.add(10 * time.Second)
	if !b.Allow() {
		t.Fatal("trial expected")
	}
	b.Failure("still down")
	if b.State() != Open || b.Allow() {
		t.Fatal("a failed trial must open it again")
	}
	c.add(10 * time.Second)
	if b.State() != HalfOpen {
		t.Fatal("and cool down again from the new opening")
	}
}

func TestConcurrentUse(t *testing.T) {
	b := New(3, time.Millisecond)
	var wg sync.WaitGroup
	for i := range 200 {
		wg.Go(func() {
			if b.Allow() {
				if i%3 == 0 {
					b.Failure("x")
				} else {
					b.Success("y")
				}
			}
			_ = b.State()
		})
	}
	wg.Wait()
}

func TestReleaseFreesTheTrial(t *testing.T) {
	c := &clock{t: time.Unix(0, 0)}
	b, _ := newBreaker(c)
	for range 3 {
		b.Failure("down")
	}
	c.add(10 * time.Second)
	if !b.Allow() || b.Allow() {
		t.Fatal("want exactly one trial")
	}
	b.Release() // the trial's client hung up: no verdict
	if b.State() != HalfOpen || !b.Allow() {
		t.Fatal("after Release, still half-open, and the next trial is allowed")
	}
}

func TestOpenedSignalsEachOpening(t *testing.T) {
	b := New(1, time.Hour)
	first := b.Opened()
	select {
	case <-first:
		t.Fatal("signalled while closed")
	default:
	}
	b.Failure("down")
	select {
	case <-first:
	default:
		t.Fatal("not signalled when the breaker opened")
	}
	b.Success("back")
	select {
	case <-b.Opened():
		t.Fatal("still signalled after the breaker closed again")
	default:
	}
}
