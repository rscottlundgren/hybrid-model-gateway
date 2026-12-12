package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/rscottlundgren/hybrid-model-gateway/internal/backend"
	"github.com/rscottlundgren/hybrid-model-gateway/internal/openai"
)

// fakeStreamer sends pieces of text, then returns res or err.
type fakeStreamer struct {
	pieces []string
	res    *backend.Result
	err    error
}

func (f *fakeStreamer) Name() string    { return "fake" }
func (f *fakeStreamer) ModelID() string { return "fake-model-1" }
func (f *fakeStreamer) Chat(context.Context, *openai.ChatRequest) (*backend.Result, error) {
	return nil, errors.New("not used")
}

func (f *fakeStreamer) ChatStream(_ context.Context, _ *openai.ChatRequest, onText func(string) error) (*backend.Result, error) {
	for _, p := range f.pieces {
		if err := onText(p); err != nil {
			return nil, err
		}
	}
	return f.res, f.err
}

// events splits an event-stream body into its data payloads.
func events(t *testing.T, body string) []string {
	t.Helper()
	var out []string
	for _, e := range strings.Split(strings.TrimSpace(body), "\n\n") {
		p, ok := strings.CutPrefix(e, "data: ")
		if !ok {
			t.Fatalf("event without data: prefix: %q", e)
		}
		out = append(out, p)
	}
	return out
}

func chunkOf(t *testing.T, payload string) openai.ChatChunk {
	t.Helper()
	var c openai.ChatChunk
	if err := json.Unmarshal([]byte(payload), &c); err != nil {
		t.Fatalf("not a chunk: %s", payload)
	}
	return c
}

const streamUser = `"stream":true,"messages":[{"role":"user","content":"hi"}]`

func TestStreamChunkOrder(t *testing.T) {
	fake := &fakeStreamer{pieces: []string{"Cir", "cuit ", "breaker"},
		res: &backend.Result{FinishReason: "stop", InputTokens: 18, OutputTokens: 3}}
	rec := post(t, Deps{Bedrock: fake}, `{"model":"hmg-bedrock","stream_options":{"include_usage":true},`+streamUser+`}`)

	if rec.Code != 200 || rec.Header().Get("Content-Type") != "text/event-stream" {
		t.Fatalf("status %d, content type %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	if rec.Header().Get("X-HMG-Backend-Model") != "fake-model-1" {
		t.Errorf("X-HMG-Backend-Model = %q", rec.Header().Get("X-HMG-Backend-Model"))
	}

	ev := events(t, rec.Body.String())
	// role, three pieces, finish, usage, [DONE]
	if len(ev) != 7 || ev[6] != "[DONE]" {
		t.Fatalf("got %d events, last %q:\n%s", len(ev), ev[len(ev)-1], rec.Body)
	}
	first := chunkOf(t, ev[0])
	if first.Choices[0].Delta.Role != "assistant" || first.Object != "chat.completion.chunk" || first.Model != "hmg-bedrock" {
		t.Errorf("first chunk = %+v", first)
	}
	var text strings.Builder
	for _, p := range ev[1:4] {
		c := chunkOf(t, p)
		if c.ID != first.ID {
			t.Errorf("chunk id %q differs from %q", c.ID, first.ID)
		}
		if c.Choices[0].FinishReason != nil {
			t.Errorf("finish_reason set before the end: %s", p)
		}
		text.WriteString(c.Choices[0].Delta.Content)
	}
	if text.String() != "Circuit breaker" {
		t.Errorf("text = %q", text.String())
	}
	if fr := chunkOf(t, ev[4]).Choices[0].FinishReason; fr == nil || *fr != "stop" {
		t.Errorf("finish chunk = %s", ev[4])
	}
	if u := chunkOf(t, ev[5]).Usage; u == nil || u.TotalTokens != 21 {
		t.Errorf("usage chunk = %s", ev[5])
	}
}

func TestStreamWithoutUsageOption(t *testing.T) {
	fake := &fakeStreamer{pieces: []string{"ok"}, res: &backend.Result{FinishReason: "length", InputTokens: 1, OutputTokens: 1}}
	ev := events(t, post(t, Deps{Bedrock: fake}, `{"model":"hmg-bedrock",`+streamUser+`}`).Body.String())
	// role, piece, finish, [DONE]: no usage chunk unless asked for
	if len(ev) != 4 || strings.Contains(strings.Join(ev, ""), `"usage"`) {
		t.Errorf("events = %q", ev)
	}
	if fr := chunkOf(t, ev[2]).Choices[0].FinishReason; fr == nil || *fr != "length" {
		t.Errorf("finish chunk = %s", ev[2])
	}
}

func TestStreamEmptyAnswerIsStillWellFormed(t *testing.T) {
	fake := &fakeStreamer{res: &backend.Result{FinishReason: "stop"}}
	ev := events(t, post(t, Deps{Bedrock: fake}, `{"model":"hmg-bedrock",`+streamUser+`}`).Body.String())
	if len(ev) != 3 || chunkOf(t, ev[0]).Choices[0].Delta.Role != "assistant" || ev[2] != "[DONE]" {
		t.Errorf("events = %q", ev)
	}
}

func TestStreamFailureBeforeTextIsAnHTTPError(t *testing.T) {
	cases := []struct {
		name   string
		err    error
		status int
		msg    string
	}{
		{"backend failure", errors.New("AccessDenied: arn:aws:secret"), 502, "fake backend failed"},
		{"bad conversation", fmt.Errorf("%w: first message", backend.ErrBadConversation), 400, "first message"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rec := post(t, Deps{Bedrock: &fakeStreamer{err: c.err}}, `{"model":"hmg-bedrock",`+streamUser+`}`)
			if rec.Code != c.status || rec.Header().Get("Content-Type") != "application/json" {
				t.Errorf("status %d, content type %q; want %d JSON", rec.Code, rec.Header().Get("Content-Type"), c.status)
			}
			if !strings.Contains(rec.Body.String(), c.msg) || strings.Contains(rec.Body.String(), "arn:aws") {
				t.Errorf("body = %s", rec.Body)
			}
		})
	}
}

func TestStreamFailureAfterTextIsAnErrorEvent(t *testing.T) {
	fake := &fakeStreamer{pieces: []string{"partial"}, err: errors.New("connection reset by arn:aws:secret")}
	rec := post(t, Deps{Bedrock: fake}, `{"model":"hmg-bedrock",`+streamUser+`}`)

	if rec.Code != 200 {
		t.Errorf("status = %d; the stream had already started", rec.Code)
	}
	ev := events(t, rec.Body.String())
	last := ev[len(ev)-1]
	if !strings.Contains(last, `"error"`) || !strings.Contains(last, "fake backend failed") {
		t.Errorf("last event = %s, want an error event", last)
	}
	if strings.Contains(rec.Body.String(), "[DONE]") || strings.Contains(rec.Body.String(), "arn:aws") {
		t.Errorf("stream after failure = %s", rec.Body)
	}
}
