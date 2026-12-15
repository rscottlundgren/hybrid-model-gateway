package openai

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestStreamFormat(t *testing.T) {
	rec := httptest.NewRecorder()
	s := StartStream(rec)

	stop := "stop"
	if err := s.Send(ChatChunk{ID: "chatcmpl-1", Object: "chat.completion.chunk", Model: "hmg-bedrock",
		Choices: []ChunkChoice{{Delta: Delta{Role: "assistant"}}}}); err != nil {
		t.Fatal(err)
	}
	_ = s.Send(ChatChunk{Object: "chat.completion.chunk", Choices: []ChunkChoice{{Delta: Delta{Content: "Hi"}}}})
	_ = s.Send(ChatChunk{Object: "chat.completion.chunk", Choices: []ChunkChoice{{FinishReason: &stop}}})
	_ = s.Send(ChatChunk{Object: "chat.completion.chunk", Choices: []ChunkChoice{},
		Usage: &Usage{PromptTokens: 3, CompletionTokens: 1, TotalTokens: 4}})
	_ = s.Done()

	if rec.Code != 200 {
		t.Errorf("status = %d", rec.Code)
	}
	for k, want := range map[string]string{
		"Content-Type": "text/event-stream", "Cache-Control": "no-cache", "X-Accel-Buffering": "no",
	} {
		if got := rec.Header().Get(k); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
	if !rec.Flushed {
		t.Error("stream was never flushed")
	}

	// Every event is "data: <payload>" followed by a blank line.
	events := strings.Split(strings.TrimSuffix(rec.Body.String(), "\n\n"), "\n\n")
	if len(events) != 5 {
		t.Fatalf("got %d events, want 5:\n%s", len(events), rec.Body)
	}
	if events[4] != "data: [DONE]" {
		t.Errorf("last event = %q, want data: [DONE]", events[4])
	}

	var chunks []map[string]any
	for _, e := range events[:4] {
		payload, ok := strings.CutPrefix(e, "data: ")
		if !ok {
			t.Fatalf("event %q has no data: prefix", e)
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(payload), &m); err != nil {
			t.Fatalf("event %q is not JSON: %v", payload, err)
		}
		chunks = append(chunks, m)
	}

	choice := func(i int) map[string]any { return chunks[i]["choices"].([]any)[0].(map[string]any) }
	if d := choice(0)["delta"].(map[string]any); d["role"] != "assistant" {
		t.Errorf("first delta = %v, want role assistant", d)
	}
	// finish_reason must be present as null, not missing, until the end.
	if v, ok := choice(1)["finish_reason"]; !ok || v != nil {
		t.Errorf("mid-stream finish_reason = %v (present %v), want null", v, ok)
	}
	if choice(2)["finish_reason"] != "stop" {
		t.Errorf("final finish_reason = %v", choice(2)["finish_reason"])
	}
	// The usage chunk has an empty choices list and the counts.
	if c := chunks[3]["choices"].([]any); len(c) != 0 {
		t.Errorf("usage chunk choices = %v, want []", c)
	}
	if u := chunks[3]["usage"].(map[string]any); u["total_tokens"] != float64(4) {
		t.Errorf("usage = %v", u)
	}
	// Chunks without usage leave the field out.
	if _, ok := chunks[1]["usage"]; ok {
		t.Error("usage should be omitted on ordinary chunks")
	}
}

func TestStreamError(t *testing.T) {
	rec := httptest.NewRecorder()
	s := StartStream(rec)
	_ = s.SendError(ErrServer, "bedrock backend failed")

	payload, _ := strings.CutPrefix(strings.TrimSpace(rec.Body.String()), "data: ")
	var e struct {
		Error struct{ Message, Type string } `json:"error"`
	}
	if err := json.Unmarshal([]byte(payload), &e); err != nil {
		t.Fatal(err)
	}
	if e.Error.Message != "bedrock backend failed" || e.Error.Type != "server_error" {
		t.Errorf("error event = %+v", e.Error)
	}
}

func TestStreamOptionsParse(t *testing.T) {
	var r ChatRequest
	if err := json.Unmarshal([]byte(`{"stream":true,"stream_options":{"include_usage":true}}`), &r); err != nil {
		t.Fatal(err)
	}
	if !r.Stream || r.StreamOptions == nil || !r.StreamOptions.IncludeUsage {
		t.Errorf("stream = %v, options = %+v", r.Stream, r.StreamOptions)
	}
}
