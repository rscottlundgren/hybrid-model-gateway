package backend

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// streamLines is an Ollama stream: pieces of text, then the last line.
func streamLines(pieces []string, last string) string {
	var b strings.Builder
	for _, p := range pieces {
		b.WriteString(`{"model":"qwen2.5-coder:7b","message":{"role":"assistant","content":"` + p + `"},"done":false}` + "\n")
	}
	b.WriteString(last + "\n")
	return b.String()
}

const lastLine = `{"model":"qwen2.5-coder:7b","message":{"role":"assistant","content":""},"done":true,"done_reason":"stop","prompt_eval_count":31,"eval_count":3}`

func TestOllamaChatStream(t *testing.T) {
	o, got := fakeOllama(t, 200, streamLines([]string{"for ", "", "range ", "10"}, lastLine))
	var pieces []string
	res, err := o.ChatStream(t.Context(), request(t, `{"model":"m","stream":true,"messages":[{"role":"user","content":"hi"}]}`),
		func(s string) error { pieces = append(pieces, s); return nil })
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(pieces, "|") != "for |range |10" {
		t.Errorf("pieces = %q (empty pieces skipped)", pieces)
	}
	want := Result{Model: "qwen2.5-coder:7b", FinishReason: "stop", InputTokens: 31, OutputTokens: 3}
	if *res != want {
		t.Errorf("result = %+v\nwant     %+v", *res, want)
	}
	if !got.Stream {
		t.Error("Ollama was not asked to stream")
	}
}

func TestOllamaChatStreamStopsWhenTheClientGoesAway(t *testing.T) {
	o, _ := fakeOllama(t, 200, streamLines([]string{"one", "two", "three"}, lastLine))
	gone := errors.New("client went away")
	calls := 0
	_, err := o.ChatStream(t.Context(), request(t, `{"model":"m","messages":[{"role":"user","content":"hi"}]}`),
		func(string) error { calls++; return gone })
	if !errors.Is(err, gone) || calls != 1 {
		t.Errorf("err = %v after %d calls, want the client's error after 1", err, calls)
	}
}

func TestOllamaChatStreamErrors(t *testing.T) {
	cases := []struct {
		name, body, want string
	}{
		{"error line mid-stream", streamLines([]string{"par"}, `{"error":"model runner crashed"}`), "model runner crashed"},
		{"cut short", streamLines([]string{"par"}, ``), "ended before the answer was done"},
		{"garbage", "not json\n", "reading the stream"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			o, _ := fakeOllama(t, 200, c.body)
			_, err := o.ChatStream(t.Context(), request(t, `{"model":"m","messages":[{"role":"user","content":"hi"}]}`),
				func(string) error { return nil })
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("err = %v, want it to contain %q", err, c.want)
			}
		})
	}
}

func TestOllamaChatStreamRefused(t *testing.T) {
	o, _ := fakeOllama(t, 404, `{"error":"model 'qwen9' not found"}`)
	_, err := o.ChatStream(t.Context(), request(t, `{"model":"m","messages":[{"role":"user","content":"hi"}]}`),
		func(string) error { t.Error("no text expected"); return nil })
	if err == nil || !strings.Contains(err.Error(), "not found") {
		t.Errorf("err = %v", err)
	}
}

// A model that is thinking sends nothing for a while; only cancellation
// can end the wait, and it must end it promptly.
func TestOllamaChatStreamHonorsCancellation(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, streamLines([]string{"first"}, ""))
		w.(http.Flusher).Flush()
		<-release
	}))
	defer srv.Close()
	defer close(release)

	ctx, cancel := context.WithCancel(t.Context())
	_, err := NewOllama(srv.URL, "m").ChatStream(ctx, request(t, `{"model":"m","messages":[{"role":"user","content":"hi"}]}`),
		func(string) error { cancel(); return nil }) // cancel after the first piece
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
}
