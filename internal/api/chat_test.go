package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/rscottlundgren/hybrid-model-gateway/internal/backend"
	"github.com/rscottlundgren/hybrid-model-gateway/internal/openai"
)

// fakeBackend returns a canned result or error and records the request.
type fakeBackend struct {
	res *backend.Result
	err error
	got *openai.ChatRequest
}

func (f *fakeBackend) Name() string { return "fake" }

func (f *fakeBackend) Chat(_ context.Context, req *openai.ChatRequest) (*backend.Result, error) {
	f.got = req
	return f.res, f.err
}

// post sends a chat request and returns the response.
func post(t *testing.T, d Deps, body string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
	NewHandler(d).ServeHTTP(rec, req)
	return rec
}

func TestChatAnswersFromBackend(t *testing.T) {
	fake := &fakeBackend{res: &backend.Result{
		Model: "us.anthropic.claude-haiku-4-5-20251001-v1:0", Text: "for {}",
		FinishReason: "stop", InputTokens: 14, OutputTokens: 6,
	}}
	rec := post(t, Deps{Bedrock: fake},
		`{"model":"hmg-bedrock","messages":[{"role":"user","content":"Write a Go loop."}]}`)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
	}
	if fake.got == nil || string(fake.got.Messages[0].Content) != "Write a Go loop." {
		t.Errorf("backend got %+v", fake.got)
	}
	if h := rec.Header().Get("X-HMG-Backend-Model"); h != fake.res.Model {
		t.Errorf("X-HMG-Backend-Model = %q", h)
	}

	// Decode as a client would.
	var resp struct {
		ID      string `json:"id"`
		Object  string `json:"object"`
		Model   string `json:"model"`
		Choices []struct {
			Message struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
		Usage struct {
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
			TotalTokens      int `json:"total_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(resp.ID, "chatcmpl-") || resp.Object != "chat.completion" || resp.Model != "hmg-bedrock" {
		t.Errorf("id/object/model = %q %q %q", resp.ID, resp.Object, resp.Model)
	}
	if len(resp.Choices) != 1 || resp.Choices[0].Message.Role != "assistant" ||
		resp.Choices[0].Message.Content != "for {}" || resp.Choices[0].FinishReason != "stop" {
		t.Errorf("choices = %+v", resp.Choices)
	}
	if resp.Usage.PromptTokens != 14 || resp.Usage.CompletionTokens != 6 || resp.Usage.TotalTokens != 20 {
		t.Errorf("usage = %+v", resp.Usage)
	}
}

func TestChatErrors(t *testing.T) {
	user := `"messages":[{"role":"user","content":"hi"}]`
	ok := &fakeBackend{res: &backend.Result{Text: "x"}}
	cases := []struct {
		name   string
		deps   Deps
		body   string
		status int
		msg    string
	}{
		{"bad JSON", Deps{Bedrock: ok}, `not json`, 400, "invalid JSON body"},
		{"invalid request", Deps{Bedrock: ok}, `{"model":"hmg-bedrock","messages":[]}`, 400, "messages must not be empty"},
		{"backend cannot stream", Deps{Bedrock: ok}, `{"model":"hmg-bedrock","stream":true,` + user + `}`, 400, "does not support streaming"},
		{"home not configured", Deps{Bedrock: ok}, `{"model":"hmg-home",` + user + `}`, 503, "hmg-home is not configured"},
		{"unknown model", Deps{Bedrock: ok}, `{"model":"gpt-4",` + user + `}`, 404, "does not exist"},
		{"backend missing", Deps{}, `{"model":"hmg-bedrock",` + user + `}`, 503, "not configured"},
		{"bad conversation", Deps{Bedrock: &fakeBackend{err: fmt.Errorf("%w: first message", backend.ErrBadConversation)}},
			`{"model":"hmg-bedrock",` + user + `}`, 400, "first message"},
		{"backend failure hides details", Deps{Bedrock: &fakeBackend{err: errors.New("AccessDenied: arn:aws:secret")}},
			`{"model":"hmg-bedrock",` + user + `}`, 502, "fake backend failed"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rec := post(t, c.deps, c.body)
			if rec.Code != c.status {
				t.Errorf("status = %d, want %d (body %s)", rec.Code, c.status, rec.Body)
			}
			var e struct {
				Error struct{ Message, Type string } `json:"error"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &e); err != nil {
				t.Fatalf("not an OpenAI error envelope: %s", rec.Body)
			}
			if !strings.Contains(e.Error.Message, c.msg) {
				t.Errorf("message = %q, want it to contain %q", e.Error.Message, c.msg)
			}
			if strings.Contains(e.Error.Message, "arn:aws") {
				t.Errorf("AWS details leaked to the client: %q", e.Error.Message)
			}
		})
	}
}

// Each gateway model reaches its own backend.
func TestChatPicksTheBackendByModel(t *testing.T) {
	bedrock := &fakeBackend{res: &backend.Result{Text: "from bedrock"}}
	home := &fakeBackend{res: &backend.Result{Text: "from home"}}
	d := Deps{Bedrock: bedrock, Home: home}
	for model, want := range map[string]string{"hmg-bedrock": "from bedrock", "hmg-home": "from home"} {
		rec := post(t, d, `{"model":"`+model+`","messages":[{"role":"user","content":"hi"}]}`)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), want) {
			t.Errorf("%s: status %d, body %s; want %q", model, rec.Code, rec.Body, want)
		}
	}
}
