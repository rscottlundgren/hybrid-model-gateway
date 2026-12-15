package api

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/rscottlundgren/hybrid-model-gateway/internal/backend"
	"github.com/rscottlundgren/hybrid-model-gateway/internal/logging"
	"github.com/rscottlundgren/hybrid-model-gateway/internal/openai"
	"github.com/rscottlundgren/hybrid-model-gateway/internal/router"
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

// hmg-auto sends a short prompt home and a long one to Bedrock, and says so
// on the main event and in a header.
func TestAutoRoutesByPromptLength(t *testing.T) {
	home := &fakeBackend{res: &backend.Result{Model: "qwen", Text: "from home"}}
	bedrock := &fakeBackend{res: &backend.Result{Model: "claude", Text: "from bedrock"}}
	d := Deps{Home: home, Bedrock: bedrock, Route: router.Rule{MaxHomePromptTokens: 50}}
	long := strings.Repeat("go ", 100) // 300 chars, about 79 tokens

	cases := []struct {
		prompt, backend, reason string
	}{
		{"Reverse a slice.", "fake", router.ShortPrompt},
		{long, "fake", router.LongPrompt},
	}
	for _, c := range cases {
		body := `{"model":"hmg-auto","messages":[{"role":"user","content":"` + c.prompt + `"}]}`
		rec := post(t, d, body)
		if rec.Header().Get("X-HMG-Route") != c.reason {
			t.Errorf("X-HMG-Route = %q, want %q", rec.Header().Get("X-HMG-Route"), c.reason)
		}
		want := "from home"
		if c.reason == router.LongPrompt {
			want = "from bedrock"
		}
		if !strings.Contains(rec.Body.String(), want) || !strings.Contains(rec.Body.String(), `"model":"hmg-auto"`) {
			t.Errorf("%s: body = %s", c.reason, rec.Body)
		}

		ev := postLogged(t, d, body)
		if ev["hmg.route.reason"] != c.reason || ev["gen_ai.request.model"] != "hmg-auto" {
			t.Errorf("event route = %v, model %v", ev["hmg.route.reason"], ev["gen_ai.request.model"])
		}
		if n, _ := ev["hmg.route.estimated_prompt_tokens"].(float64); n <= 0 {
			t.Errorf("estimated tokens = %v", ev["hmg.route.estimated_prompt_tokens"])
		}
	}
}

func TestNamedModelsAreRequestedRoutes(t *testing.T) {
	ev := postLogged(t, Deps{Bedrock: &fakeBackend{res: &backend.Result{Text: "x"}}},
		`{"model":"hmg-bedrock","messages":[{"role":"user","content":"hi"}]}`)
	if ev["hmg.route.reason"] != "requested" {
		t.Errorf("hmg.route.reason = %v, want requested", ev["hmg.route.reason"])
	}
	if _, ok := ev["hmg.route.estimated_prompt_tokens"]; ok {
		t.Error("only hmg-auto estimates")
	}
}

func TestAutoWithNothingConfigured(t *testing.T) {
	rec := post(t, Deps{}, `{"model":"hmg-auto","messages":[{"role":"user","content":"hi"}]}`)
	if rec.Code != 503 || !strings.Contains(rec.Body.String(), "hmg-auto is not configured") {
		t.Errorf("status %d, body %s", rec.Code, rec.Body)
	}
}

func TestBackendFailureStatusAndEvent(t *testing.T) {
	for _, tc := range []struct {
		name       string
		err        error
		status     int
		retryAfter string
		errType    string
	}{
		{"throttled", fmt.Errorf("bedrock converse: %w: 429", backend.ErrThrottled), http.StatusServiceUnavailable, "10", "throttled"},
		{"broken", errors.New("bedrock converse: access denied"), http.StatusBadGateway, "", "backend_error"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := &providerFake{fakeStreamer{err: tc.err}}
			var buf bytes.Buffer
			h := LogRequests(logging.New(&buf, slog.LevelInfo), NewHandler(Deps{Bedrock: fake}))
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/chat/completions",
				strings.NewReader(`{"model":"hmg-bedrock","messages":[{"role":"user","content":"hi"}]}`)))

			if rec.Code != tc.status || rec.Header().Get("Retry-After") != tc.retryAfter {
				t.Errorf("status %d, Retry-After %q; want %d, %q", rec.Code, rec.Header().Get("Retry-After"), tc.status, tc.retryAfter)
			}
			// The cause is on the main event itself, not only on a separate
			// log line.
			ev := lastEvent(t, &buf)
			checkFields(t, ev, map[string]any{"main": true, "error.type": tc.errType, "error.message": tc.err.Error()})
		})
	}
}

func TestOfferedToolsAreIgnoredAndNoted(t *testing.T) {
	fake := &providerFake{fakeStreamer{res: &backend.Result{Text: "ok", FinishReason: "stop"}}}
	ev := postLogged(t, Deps{Bedrock: fake},
		`{"model":"hmg-bedrock","tools":[{"type":"function","function":{"name":"read_file"}}],"messages":[{"role":"user","content":"hi"}]}`)
	checkFields(t, ev, map[string]any{"http.response.status_code": float64(200), "hmg.request.tools_ignored": true})
}
