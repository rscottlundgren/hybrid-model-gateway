package api

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/rscottlundgren/hybrid-model-gateway/internal/backend"
	"github.com/rscottlundgren/hybrid-model-gateway/internal/logging"
	"github.com/rscottlundgren/hybrid-model-gateway/internal/openai"
)

// providerFake is a streaming fake that also names its provider, as the
// Bedrock backend does.
type providerFake struct{ fakeStreamer }

func (providerFake) Provider() string { return "aws.bedrock" }

// Chat answers with the canned result, so one fake serves both paths.
func (p *providerFake) Chat(context.Context, *openai.ChatRequest) (*backend.Result, error) {
	return p.res, p.err
}

// postLogged sends a chat request through the logging middleware and returns
// the main event it wrote.
func postLogged(t *testing.T, d Deps, body string) map[string]any {
	t.Helper()
	var buf bytes.Buffer
	h := LogRequests(logging.New(&buf, slog.LevelInfo), NewHandler(d))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body)))
	return lastEvent(t, &buf)
}

func checkFields(t *testing.T, ev map[string]any, want map[string]any) {
	t.Helper()
	for k, v := range want {
		if ev[k] != v {
			t.Errorf("%s = %v (%T), want %v", k, ev[k], ev[k], v)
		}
	}
}

func TestMainEventForChat(t *testing.T) {
	fake := &providerFake{fakeStreamer{res: &backend.Result{
		Model: "us.anthropic.claude-haiku-4-5-20251001-v1:0", Text: "ok",
		FinishReason: "stop", InputTokens: 29, OutputTokens: 43}}}
	ev := postLogged(t, Deps{Bedrock: fake},
		`{"model":"hmg-bedrock","max_tokens":200,"temperature":0.2,"messages":[{"role":"user","content":"secret prompt"}]}`)

	checkFields(t, ev, map[string]any{
		"gen_ai.operation.name":      "chat",
		"gen_ai.request.model":       "hmg-bedrock",
		"gen_ai.request.max_tokens":  float64(200),
		"gen_ai.request.temperature": 0.2,
		"gen_ai.provider.name":       "aws.bedrock",
		"gen_ai.response.model":      "us.anthropic.claude-haiku-4-5-20251001-v1:0",
		"gen_ai.usage.input_tokens":  float64(29),
		"gen_ai.usage.output_tokens": float64(43),
		"hmg.backend":                "fake",
		"hmg.stream":                 false,
		"hmg.request.messages":       float64(1),
	})
	if fr, _ := ev["gen_ai.response.finish_reasons"].([]any); len(fr) != 1 || fr[0] != "stop" {
		t.Errorf("gen_ai.response.finish_reasons = %v, want [stop]", ev["gen_ai.response.finish_reasons"])
	}
	if id, _ := ev["gen_ai.response.id"].(string); !strings.HasPrefix(id, "chatcmpl-") {
		t.Errorf("gen_ai.response.id = %v", ev["gen_ai.response.id"])
	}
	if _, ok := ev["hmg.time_to_first_token_ms"]; ok {
		t.Error("a non-streamed answer has no time to first token")
	}
	for k, v := range ev {
		if s, ok := v.(string); ok && strings.Contains(s, "secret prompt") {
			t.Errorf("the prompt leaked into the main event as %s", k)
		}
	}
}

func TestMainEventForStreamedChat(t *testing.T) {
	fake := &providerFake{fakeStreamer{pieces: []string{"a", "b"},
		res: &backend.Result{Model: "fake-model-1", FinishReason: "length", InputTokens: 5, OutputTokens: 2}}}
	ev := postLogged(t, Deps{Bedrock: fake}, `{"model":"hmg-bedrock",`+streamUser+`}`)

	checkFields(t, ev, map[string]any{
		"hmg.stream":                 true,
		"gen_ai.response.model":      "fake-model-1",
		"gen_ai.usage.output_tokens": float64(2),
	})
	if ttft, ok := ev["hmg.time_to_first_token_ms"].(float64); !ok || ttft < 0 {
		t.Errorf("hmg.time_to_first_token_ms = %v, want a duration", ev["hmg.time_to_first_token_ms"])
	}
}

func TestMainEventForFailedChat(t *testing.T) {
	fake := &providerFake{fakeStreamer{err: errors.New("throttled")}}
	ev := postLogged(t, Deps{Bedrock: fake}, `{"model":"hmg-bedrock","messages":[{"role":"user","content":"hi"}]}`)

	// What was asked and who was asked are known; no answer fields.
	checkFields(t, ev, map[string]any{
		"http.response.status_code": float64(502),
		"error":                     true,
		"gen_ai.request.model":      "hmg-bedrock",
		"gen_ai.provider.name":      "aws.bedrock",
	})
	if _, ok := ev["gen_ai.usage.output_tokens"]; ok {
		t.Error("a failed request has no token counts")
	}
}
