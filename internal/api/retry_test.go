package api

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/rscottlundgren/hybrid-model-gateway/internal/backend"
	"github.com/rscottlundgren/hybrid-model-gateway/internal/breaker"
	"github.com/rscottlundgren/hybrid-model-gateway/internal/openai"
	"github.com/rscottlundgren/hybrid-model-gateway/internal/router"
)

// hangingStreamer never produces text: only its context can end it.
type hangingStreamer struct{ fakeStreamer }

func (h *hangingStreamer) ChatStream(ctx context.Context, _ *openai.ChatRequest, _ func(string) error) (*backend.Result, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func autoDeps(home, bedrock backend.Backend) Deps {
	return Deps{Home: home, Bedrock: bedrock, Route: router.Rule{MaxHomePromptTokens: 100}, HomeBreaker: breaker.New(3, time.Hour)}
}

var tunnelDown = errors.New("dial tcp 10.8.0.2:11434: connect: no route to host")

func TestAutoRetriesOnBedrockBeforeAnyText(t *testing.T) {
	for _, stream := range []bool{false, true} {
		// providerFake answers both Chat and ChatStream from the same fields.
		home := &providerFake{fakeStreamer{err: tunnelDown}}
		bedrock := &providerFake{fakeStreamer{pieces: []string{"from bedrock"}, res: &backend.Result{Model: "claude", Text: "from bedrock", FinishReason: "stop"}}}
		d := autoDeps(home, bedrock)
		body := shortAuto
		if stream {
			body = `{"model":"hmg-auto",` + streamUser + `}`
		}

		rec := post(t, d, body)
		if rec.Code != 200 || !strings.Contains(rec.Body.String(), "from bedrock") {
			t.Errorf("stream=%v: status %d, body %s", stream, rec.Code, rec.Body)
		}
		if rec.Header().Get("X-HMG-Route") != HomeFailedRetried || rec.Header().Get("X-HMG-Backend") != "fake" {
			t.Errorf("stream=%v: route %q", stream, rec.Header().Get("X-HMG-Route"))
		}

		ev := postLogged(t, autoDeps(&providerFake{fakeStreamer{err: tunnelDown}}, bedrock), body)
		if ev["hmg.route.reason"] != HomeFailedRetried || !strings.Contains(ev["hmg.route.home_error"].(string), "no route to host") {
			t.Errorf("stream=%v: event route %v, error %v", stream, ev["hmg.route.reason"], ev["hmg.route.home_error"])
		}
		if ev["http.response.status_code"] != float64(200) {
			t.Errorf("stream=%v: a retried request that succeeded is not an error", stream)
		}
	}
}

func TestNoRetryOnceTextHasStreamed(t *testing.T) {
	home := &fakeStreamer{pieces: []string{"half an ans"}, err: tunnelDown}
	bedrock := &fakeStreamer{pieces: []string{"from bedrock"}, res: &backend.Result{FinishReason: "stop"}}
	rec := post(t, autoDeps(home, bedrock), `{"model":"hmg-auto",`+streamUser+`}`)
	if strings.Contains(rec.Body.String(), "from bedrock") || !strings.Contains(rec.Body.String(), "backend failed") {
		t.Errorf("body = %s; want the home stream to end with an error event, not a second answer", rec.Body)
	}
}

func TestNamedHomeIsNeverRetried(t *testing.T) {
	d := autoDeps(&fakeStreamer{err: tunnelDown}, &fakeStreamer{res: &backend.Result{Text: "from bedrock"}})
	rec := post(t, d, `{"model":"hmg-home","messages":[{"role":"user","content":"hi"}]}`)
	if rec.Code != 502 || strings.Contains(rec.Body.String(), "from bedrock") {
		t.Errorf("status %d, body %s; asked for home by name, so no fallback", rec.Code, rec.Body)
	}
}

func TestFirstTokenTimeout(t *testing.T) {
	b := breaker.New(1, time.Hour)
	bedrock := &fakeStreamer{pieces: []string{"from bedrock"}, res: &backend.Result{FinishReason: "stop"}}
	d := Deps{Home: &hangingStreamer{}, Bedrock: bedrock, Route: router.Rule{MaxHomePromptTokens: 100},
		HomeBreaker: b, HomeFirstTokenTimeout: 20 * time.Millisecond}

	start := time.Now()
	ev := postLogged(t, d, `{"model":"hmg-auto",`+streamUser+`}`)
	if time.Since(start) > time.Second {
		t.Fatal("the first-token timeout didn't end the hanging call")
	}
	if ev["hmg.route.reason"] != HomeFailedRetried || !strings.Contains(ev["hmg.route.home_error"].(string), "first-token timeout") {
		t.Errorf("event route %v, error %v", ev["hmg.route.reason"], ev["hmg.route.home_error"])
	}
	if b.State() != breaker.Open {
		t.Error("a home model that never answered must count as a failure")
	}
}
