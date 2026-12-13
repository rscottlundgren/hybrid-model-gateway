// Package breaker is the circuit breaker the gateway keeps for the home
// node (ADR-0004).
//
//	closed     calls go through; Threshold failures in a row open it
//	open       calls are refused (hmg-auto goes to Bedrock instead) until
//	           CoolDown has passed
//	half-open  one call at a time is let through as a trial: a success
//	           closes the breaker, a failure opens it again
//
// Successes and failures come from real requests and from the active probe
// alike. A Breaker is safe for concurrent use.
package breaker

import (
	"sync"
	"time"
)

// State is the breaker's state.
type State int

const (
	Closed State = iota
	Open
	HalfOpen
)

func (s State) String() string {
	switch s {
	case Closed:
		return "closed"
	case Open:
		return "open"
	default:
		return "half_open"
	}
}

// Transition describes a change of state, for logs and telemetry.
type Transition struct {
	From, To State
	// Reason is the failure or success that caused it, e.g. "probe: connection refused".
	Reason string
	// Failures is the run of consecutive failures at the time.
	Failures int
}

// Breaker tracks one dependency's health.
type Breaker struct {
	// Threshold is the number of consecutive failures that opens the breaker.
	Threshold int
	// CoolDown is how long the breaker stays open before a trial.
	CoolDown time.Duration
	// OnTransition, if set, is called (outside the lock) on every change of state.
	OnTransition func(Transition)
	// Now is the clock; tests replace it.
	Now func() time.Time

	mu       sync.Mutex
	state    State
	failures int
	openedAt time.Time
	trial    bool // a half-open trial is in flight

	// lost is closed when the breaker opens, so calls in flight can give
	// up at once instead of waiting on a dependency known to be down; a
	// new one is made when the breaker closes again.
	lost       chan struct{}
	lostClosed bool
}

// New returns a closed breaker.
func New(threshold int, coolDown time.Duration) *Breaker {
	return &Breaker{Threshold: threshold, CoolDown: coolDown, Now: time.Now}
}

// State returns the current state, moving from open to half-open if the
// cool-down has passed.
func (b *Breaker) State() State {
	b.mu.Lock()
	t := b.tick()
	s := b.state
	b.mu.Unlock()
	b.emit(t)
	return s
}

// Allow reports whether a call may go to the dependency now. In half-open,
// only one trial at a time is allowed; its outcome must be reported with
// Success or Failure.
func (b *Breaker) Allow() bool {
	b.mu.Lock()
	t := b.tick()
	ok := false
	switch b.state {
	case Closed:
		ok = true
	case HalfOpen:
		if !b.trial {
			b.trial, ok = true, true
		}
	}
	b.mu.Unlock()
	b.emit(t)
	return ok
}

// Success records a successful call: it resets the failure count and closes
// a half-open breaker.
func (b *Breaker) Success(reason string) {
	b.mu.Lock()
	t := b.tick()
	b.failures = 0
	var t2 *Transition
	if b.state != Closed {
		t2 = b.set(Closed, reason)
	}
	b.trial = false
	b.mu.Unlock()
	b.emit(t)
	b.emit(t2)
}

// Failure records a failed call: enough in a row open the breaker, and a
// failed trial opens it again at once.
func (b *Breaker) Failure(reason string) {
	b.mu.Lock()
	t := b.tick()
	b.failures++
	var t2 *Transition
	switch {
	case b.state == HalfOpen:
		t2 = b.set(Open, reason)
	case b.state == Closed && b.failures >= b.Threshold:
		t2 = b.set(Open, reason)
	}
	b.trial = false
	b.mu.Unlock()
	b.emit(t)
	b.emit(t2)
}

// Release ends a call whose outcome says nothing about the dependency's
// health (the client hung up, or sent a request the dependency rightly
// refused), so a half-open trial isn't left waiting for a verdict.
func (b *Breaker) Release() {
	b.mu.Lock()
	b.trial = false
	b.mu.Unlock()
}

// tick moves an open breaker to half-open once the cool-down has passed.
// Call with the lock held.
func (b *Breaker) tick() *Transition {
	if b.state == Open && b.now().Sub(b.openedAt) >= b.CoolDown {
		return b.set(HalfOpen, "cool-down over")
	}
	return nil
}

// Opened returns a channel that is closed when the breaker next opens (or
// already is, while it isn't closed). A call to the dependency can select
// on it to abandon the wait when the breaker decides the dependency is
// down.
func (b *Breaker) Opened() <-chan struct{} {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.lost == nil {
		b.lost = make(chan struct{})
	}
	return b.lost
}

// set changes state. Call with the lock held.
func (b *Breaker) set(s State, reason string) *Transition {
	t := &Transition{From: b.state, To: s, Reason: reason, Failures: b.failures}
	b.state = s
	if b.lost == nil {
		b.lost = make(chan struct{})
	}
	switch {
	case s == Open:
		b.openedAt = b.now()
		if !b.lostClosed {
			close(b.lost)
			b.lostClosed = true
		}
	case s == Closed && b.lostClosed:
		b.lost = make(chan struct{})
		b.lostClosed = false
	}
	return t
}

func (b *Breaker) now() time.Time {
	if b.Now == nil {
		return time.Now()
	}
	return b.Now()
}

func (b *Breaker) emit(t *Transition) {
	if t != nil && b.OnTransition != nil {
		b.OnTransition(*t)
	}
}
