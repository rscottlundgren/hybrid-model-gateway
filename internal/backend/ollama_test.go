package backend

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// fakeOllama is an Ollama server that records the request it was sent and
// answers with a fixed status and body.
func fakeOllama(t *testing.T, status int, body string) (*Ollama, *ollamaRequest) {
	t.Helper()
	var got ollamaRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/chat" {
			t.Errorf("request = %s %s, want POST /api/chat", r.Method, r.URL.Path)
		}
		b, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(b, &got); err != nil {
			t.Errorf("request body is not JSON: %s", b)
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return NewOllama(srv.URL+"/", "qwen2.5-coder:7b"), &got
}

const ollamaAnswer = `{"model":"qwen2.5-coder:7b","created_at":"2026-12-12T17:00:00Z",
	"message":{"role":"assistant","content":"for i := range 10 {}"},
	"done":true,"done_reason":"stop","total_duration":2900000000,"load_duration":5000000,
	"prompt_eval_count":31,"prompt_eval_duration":1400000000,"eval_count":9,"eval_duration":1400000000}`

func TestOllamaChat(t *testing.T) {
	o, got := fakeOllama(t, 200, ollamaAnswer)
	res, err := o.Chat(t.Context(), request(t, `{"model":"hmg-home","max_tokens":64,"temperature":0.2,"stop":"\n\n",
		"messages":[{"role":"developer","content":"Answer in Go."},{"role":"user","content":"A loop?"}]}`))
	if err != nil {
		t.Fatal(err)
	}

	want := Result{Model: "qwen2.5-coder:7b", Text: "for i := range 10 {}", FinishReason: "stop", InputTokens: 31, OutputTokens: 9}
	if *res != want {
		t.Errorf("result = %+v\nwant     %+v", *res, want)
	}

	// What Ollama was sent: the configured model, developer renamed to
	// system, no streaming, and the parameters as options.
	if got.Model != "qwen2.5-coder:7b" || got.Stream || len(got.Messages) != 2 ||
		got.Messages[0].Role != "system" || got.Messages[1].Content != "A loop?" {
		t.Errorf("sent %+v", *got)
	}
	if got.Options["num_predict"] != float64(64) || got.Options["temperature"] != 0.2 {
		t.Errorf("options = %v", got.Options)
	}
	if stop, _ := got.Options["stop"].([]any); len(stop) != 1 || stop[0] != "\n\n" {
		t.Errorf("stop = %v", got.Options["stop"])
	}
}

func TestOllamaChatWithoutOptions(t *testing.T) {
	o, got := fakeOllama(t, 200, ollamaAnswer)
	if _, err := o.Chat(t.Context(), request(t, `{"model":"m","messages":[{"role":"user","content":"hi"}]}`)); err != nil {
		t.Fatal(err)
	}
	if got.Options != nil {
		t.Errorf("options = %v, want none so Ollama uses the model's defaults", got.Options)
	}
}

func TestOllamaChatLength(t *testing.T) {
	o, _ := fakeOllama(t, 200, strings.Replace(ollamaAnswer, `"done_reason":"stop"`, `"done_reason":"length"`, 1))
	res, err := o.Chat(t.Context(), request(t, `{"model":"m","messages":[{"role":"user","content":"hi"}]}`))
	if err != nil || res.FinishReason != "length" {
		t.Errorf("finish = %v, err %v; want length", res, err)
	}
}

func TestOllamaChatErrors(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		want   string
	}{
		{"unknown model", 404, `{"error":"model \"qwen9\" not found, try pulling it first"}`, `model "qwen9" not found`},
		{"not JSON", 500, `upstream broke`, "500 Internal Server Error: upstream broke"},
		{"error in a 200", 200, `{"error":"out of memory"}`, "out of memory"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			o, _ := fakeOllama(t, c.status, c.body)
			_, err := o.Chat(t.Context(), request(t, `{"model":"m","messages":[{"role":"user","content":"hi"}]}`))
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("err = %v, want it to contain %q", err, c.want)
			}
		})
	}
}

func TestOllamaChatNodeDown(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close() // nothing listens there now

	_, err := NewOllama(url, "m").Chat(t.Context(), request(t, `{"model":"m","messages":[{"role":"user","content":"hi"}]}`))
	if err == nil || !strings.Contains(err.Error(), "connection refused") {
		t.Errorf("err = %v, want connection refused", err)
	}
}

// compact puts a multi-line JSON literal on one line, as a stream needs.
func compact(s string) string {
	var b bytes.Buffer
	if err := json.Compact(&b, []byte(s)); err != nil {
		panic(err)
	}
	return b.String()
}

func TestOllamaPing(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/version" {
			w.WriteHeader(404)
			return
		}
		_, _ = io.WriteString(w, `{"version":"0.40.22"}`)
	}))
	defer srv.Close()
	if err := NewOllama(srv.URL, "m").Ping(t.Context()); err != nil {
		t.Errorf("Ping = %v", err)
	}
	srv.Close()
	if err := NewOllama(srv.URL, "m").Ping(t.Context()); err == nil {
		t.Error("Ping to a closed server succeeded")
	}
}
