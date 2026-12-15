package api

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"

	"github.com/rscottlundgren/hybrid-model-gateway/internal/backend"
)

// chatSpans posts a chat request with tracing on and returns the backend
// (client) span and the server span, found by kind: the other spans are the
// handling steps (key check, routing, streaming).
func chatSpans(t *testing.T, be backend.Backend, body string) (client, server sdktrace.ReadOnlySpan) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
	spans, _ := tracedAll(t, NewHandler(Deps{Bedrock: be}), req)
	for _, s := range spans {
		switch s.SpanKind() {
		case trace.SpanKindClient:
			client = s
		case trace.SpanKindServer:
			server = s
		}
	}
	if client == nil || server == nil {
		t.Fatalf("got %d spans without a backend span and a server span", len(spans))
	}
	return client, server
}

// The trace shows the steps of handling a request, each a child of the
// server span: routing, the backend call, and (when streamed) the stream.
func TestHandlingStepsAreSpans(t *testing.T) {
	fake := &providerFake{fakeStreamer{pieces: []string{"a"}, res: &backend.Result{FinishReason: "stop"}}}
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"hmg-bedrock",`+streamUser+`}`))
	spans, _ := tracedAll(t, NewHandler(Deps{Bedrock: fake}), req)
	names := map[string]sdktrace.ReadOnlySpan{}
	var server sdktrace.ReadOnlySpan
	for _, s := range spans {
		names[s.Name()] = s
		if s.SpanKind() == trace.SpanKindServer {
			server = s
		}
	}
	for _, want := range []string{"routing decision", "stream answer to client"} {
		s, ok := names[want]
		if !ok {
			t.Errorf("no %q span among %v", want, len(spans))
			continue
		}
		if s.Parent().SpanID() != server.SpanContext().SpanID() {
			t.Errorf("%q is not a child of the server span", want)
		}
	}
	if got := attr(names["routing decision"], "hmg.route.reason").String(); got != "requested" {
		t.Errorf("routing span reason = %q", got)
	}
}

func TestBackendSpan(t *testing.T) {
	fake := &providerFake{fakeStreamer{res: &backend.Result{
		Model: "fake-model-1", FinishReason: "stop", InputTokens: 29, OutputTokens: 43}}}
	client, server := chatSpans(t, fake,
		`{"model":"hmg-bedrock","max_tokens":200,"messages":[{"role":"user","content":"secret prompt"}]}`)

	if client.Name() != "chat fake-model-1" || client.SpanKind() != trace.SpanKindClient {
		t.Errorf("span = %q, kind %v; want \"chat fake-model-1\", client", client.Name(), client.SpanKind())
	}
	if client.Parent().SpanID() != server.SpanContext().SpanID() {
		t.Error("the backend span is not a child of the server span")
	}
	for k, want := range map[string]string{
		"gen_ai.operation.name":          "chat",
		"gen_ai.provider.name":           "aws.bedrock",
		"gen_ai.request.model":           "fake-model-1",
		"gen_ai.request.max_tokens":      "200",
		"gen_ai.response.model":          "fake-model-1",
		"gen_ai.response.finish_reasons": `["stop"]`,
		"gen_ai.usage.input_tokens":      "29",
		"gen_ai.usage.output_tokens":     "43",
	} {
		if got := attr(client, k).String(); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
	for _, a := range client.Attributes() {
		if strings.Contains(a.Value.String(), "secret prompt") {
			t.Errorf("the prompt leaked into the span as %s", a.Key)
		}
	}
}

func TestBackendSpanMarksTheFirstToken(t *testing.T) {
	fake := &providerFake{fakeStreamer{pieces: []string{"a"}, res: &backend.Result{FinishReason: "stop"}}}
	client, _ := chatSpans(t, fake, `{"model":"hmg-bedrock",`+streamUser+`}`)

	ev := client.Events()
	if len(ev) != 1 || ev[0].Name != "gen_ai.first_token" {
		t.Errorf("events = %v, want one gen_ai.first_token", ev)
	}
}

func TestBackendSpanErrors(t *testing.T) {
	cases := []struct {
		err       error
		errorType string
		isError   bool
	}{
		{errors.New("throttled"), "backend_error", true},
		{fmt.Errorf("%w: first message", backend.ErrBadConversation), "bad_conversation", true},
	}
	for _, c := range cases {
		t.Run(c.errorType, func(t *testing.T) {
			client, _ := chatSpans(t, &providerFake{fakeStreamer{err: c.err}},
				`{"model":"hmg-bedrock","messages":[{"role":"user","content":"hi"}]}`)
			if got := attr(client, "error.type").AsString(); got != c.errorType {
				t.Errorf("error.type = %q, want %q", got, c.errorType)
			}
			if (client.Status().Code == codes.Error) != c.isError {
				t.Errorf("status = %v", client.Status())
			}
			if _, ok := attrOK(client, "gen_ai.usage.output_tokens"); ok {
				t.Error("a failed call has no token counts")
			}
		})
	}
}

func attrOK(s sdktrace.ReadOnlySpan, k string) (string, bool) {
	for _, a := range s.Attributes() {
		if string(a.Key) == k {
			return a.Value.String(), true
		}
	}
	return "", false
}
