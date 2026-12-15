package api

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/rscottlundgren/hybrid-model-gateway/internal/backend"
	"github.com/rscottlundgren/hybrid-model-gateway/internal/breaker"
	"github.com/rscottlundgren/hybrid-model-gateway/internal/router"
)

const shortAuto = `{"model":"hmg-auto","messages":[{"role":"user","content":"hi"}]}`

func openBreaker() *breaker.Breaker {
	b := breaker.New(1, time.Hour)
	b.Failure("down")
	return b
}

func TestAutoAvoidsAnOpenBreaker(t *testing.T) {
	home := &fakeBackend{res: &backend.Result{Text: "from home"}}
	bedrock := &fakeBackend{res: &backend.Result{Text: "from bedrock"}}
	d := Deps{Home: home, Bedrock: bedrock, Route: router.Rule{MaxHomePromptTokens: 100}, HomeBreaker: openBreaker()}

	rec := post(t, d, shortAuto)
	if !strings.Contains(rec.Body.String(), "from bedrock") || rec.Header().Get("X-HMG-Route") != HomeUnhealthy {
		t.Errorf("route %q, body %s; want Bedrock because home is down", rec.Header().Get("X-HMG-Route"), rec.Body)
	}
	if home.got != nil {
		t.Error("the home node was called while its breaker was open")
	}
	ev := postLogged(t, d, shortAuto)
	if ev["hmg.route.reason"] != HomeUnhealthy || ev["hmg.breaker.state"] != "open" {
		t.Errorf("event: route %v, breaker %v", ev["hmg.route.reason"], ev["hmg.breaker.state"])
	}
}

func TestNamedHomeFailsFastWhenOpen(t *testing.T) {
	home := &fakeBackend{res: &backend.Result{Text: "from home"}}
	rec := post(t, Deps{Home: home, HomeBreaker: openBreaker()}, `{"model":"hmg-home","messages":[{"role":"user","content":"hi"}]}`)
	if rec.Code != 503 || rec.Header().Get("Retry-After") != "3600" || !strings.Contains(rec.Body.String(), "home node is unavailable") {
		t.Errorf("status %d, Retry-After %q, body %s", rec.Code, rec.Header().Get("Retry-After"), rec.Body)
	}
	if home.got != nil {
		t.Error("the home node was called while its breaker was open")
	}
}

func TestHomeFailuresOpenTheBreaker(t *testing.T) {
	b := breaker.New(2, time.Hour)
	home := &fakeBackend{err: errors.New("dial tcp 10.8.0.2:11434: i/o timeout")}
	d := Deps{Home: home, Bedrock: &fakeBackend{res: &backend.Result{Text: "x"}}, Route: router.Rule{MaxHomePromptTokens: 100}, HomeBreaker: b}

	post(t, d, shortAuto)
	if b.State() != breaker.Closed {
		t.Fatal("one failure must not open it")
	}
	post(t, d, shortAuto)
	if b.State() != breaker.Open {
		t.Fatal("two failures in a row must open it")
	}
	if rec := post(t, d, shortAuto); rec.Header().Get("X-HMG-Route") != HomeUnhealthy {
		t.Errorf("the next request went %q, want around home", rec.Header().Get("X-HMG-Route"))
	}
}

func TestRefusedConversationsDontCount(t *testing.T) {
	b := breaker.New(1, time.Hour)
	home := &fakeBackend{err: fmt.Errorf("%w: first message", backend.ErrBadConversation)}
	post(t, Deps{Home: home, HomeBreaker: b}, `{"model":"hmg-home","messages":[{"role":"user","content":"hi"}]}`)
	if b.State() != breaker.Closed {
		t.Error("a request the backend rightly refused counted against the node")
	}
}

// The half-open trial belongs to the probe: a user request during it goes
// to Bedrock (hmg-auto) and leaves the breaker for the probe to close.
func TestHalfOpenSendsUsersElsewhere(t *testing.T) {
	b := breaker.New(1, time.Nanosecond)
	b.Failure("down")
	time.Sleep(time.Millisecond) // cool-down over: half-open
	home := &fakeStreamer{pieces: []string{"home"}, res: &backend.Result{FinishReason: "stop"}}
	bedrock := &fakeStreamer{pieces: []string{"bedrock"}, res: &backend.Result{FinishReason: "stop"}}
	rec := post(t, Deps{Home: home, Bedrock: bedrock, HomeBreaker: b,
		Route: router.Rule{MaxHomePromptTokens: 2000}}, `{"model":"hmg-auto",`+streamUser+`}`)
	if body := rec.Body.String(); !strings.Contains(body, `"bedrock"`) || strings.Contains(body, `"home"`) {
		t.Errorf("answered by home while half-open; want Bedrock:\n%s", body)
	}
	if b.State() != breaker.HalfOpen {
		t.Errorf("state = %v, want the trial left to the probe", b.State())
	}
	b.Success("probe ok")
	if b.State() != breaker.Closed {
		t.Errorf("state = %v, want the probe's success to close it", b.State())
	}
}
