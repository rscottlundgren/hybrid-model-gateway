package api

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rscottlundgren/hybrid-model-gateway/internal/backend"
	"github.com/rscottlundgren/hybrid-model-gateway/internal/breaker"
	"github.com/rscottlundgren/hybrid-model-gateway/internal/logging"
	"github.com/rscottlundgren/hybrid-model-gateway/internal/openai"
	"github.com/rscottlundgren/hybrid-model-gateway/internal/router"
)

// hangingHome is a home node behind a dead tunnel: it sends the given text,
// then nothing more, until the call is abandoned.
type hangingHome struct{ pieces []string }

func (*hangingHome) Name() string     { return "home" }
func (*hangingHome) ModelID() string  { return "qwen" }
func (*hangingHome) Provider() string { return "ollama" }
func (*hangingHome) Chat(ctx context.Context, _ *openai.ChatRequest) (*backend.Result, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}
func (h *hangingHome) ChatStream(ctx context.Context, _ *openai.ChatRequest, onText func(string) error) (*backend.Result, error) {
	for _, p := range h.pieces {
		if err := onText(p); err != nil {
			return nil, err
		}
	}
	<-ctx.Done()
	return nil, ctx.Err()
}

const shortUser = `"messages":[{"role":"user","content":"hi"}]`

// A request already waiting on the home node when the breaker opens (the
// probe found the node gone) is abandoned and answered by Bedrock.
func TestBreakerOpeningRescuesACallInFlight(t *testing.T) {
	b := breaker.New(1, time.Hour)
	bedrock := &providerFake{fakeStreamer{res: &backend.Result{Text: "from bedrock", FinishReason: "stop"}}}
	d := Deps{Home: &hangingHome{}, Bedrock: bedrock, HomeBreaker: b,
		Route: router.Rule{MaxHomePromptTokens: 2000}, HomeFirstTokenTimeout: time.Hour}
	time.AfterFunc(50*time.Millisecond, func() { b.Failure("probe: no route to host") })

	start := time.Now()
	ev := postLogged(t, d, `{"model":"hmg-auto",`+shortUser+`}`)
	checkFields(t, ev, map[string]any{"http.response.status_code": float64(200),
		"hmg.route.reason": HomeFailedRetried, "hmg.route.home_error": errHomeLost.Error()})
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("took %v; want the open breaker to end the wait at once", took)
	}
}

// An answer that starts and then stops is abandoned after the stall
// timeout; a non-streamed client has seen nothing, so Bedrock answers.
func TestStalledHomeAnswerGoesToBedrock(t *testing.T) {
	bedrock := &providerFake{fakeStreamer{res: &backend.Result{Text: "from bedrock", FinishReason: "stop"}}}
	d := Deps{Home: &hangingHome{pieces: []string{"half an ans"}}, Bedrock: bedrock,
		Route: router.Rule{MaxHomePromptTokens: 2000}, HomeFirstTokenTimeout: time.Hour,
		HomeStallTimeout: 50 * time.Millisecond}
	ev := postLogged(t, d, `{"model":"hmg-auto",`+shortUser+`}`)
	checkFields(t, ev, map[string]any{"http.response.status_code": float64(200),
		"hmg.route.reason": HomeFailedRetried, "hmg.route.home_error": errHomeStalled.Error()})
}

// A client that leaves before anything is written is logged as 499, not 200.
func TestClientThatLeftIsLogged499(t *testing.T) {
	var buf bytes.Buffer
	h := LogRequests(logging.New(&buf, slog.LevelInfo), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader("{}")).WithContext(ctx)
	h.ServeHTTP(httptest.NewRecorder(), req)
	checkFields(t, lastEvent(t, &buf), map[string]any{"http.response.status_code": float64(499), "error": false})
}
