package openai

import (
	"encoding/json"
	"net/http"
)

// StreamOptions is the request's stream_options. With IncludeUsage, the
// stream ends with one extra chunk carrying token usage.
type StreamOptions struct {
	IncludeUsage bool `json:"include_usage"`
}

// ChatChunk is one server-sent event in a streamed chat completion.
type ChatChunk struct {
	ID      string        `json:"id"`
	Object  string        `json:"object"` // always "chat.completion.chunk"
	Created int64         `json:"created"`
	Model   string        `json:"model"`
	Choices []ChunkChoice `json:"choices"`
	// Usage is set only on the final usage chunk, whose Choices is empty.
	Usage *Usage `json:"usage,omitempty"`
}

// ChunkChoice is the change to the single answer in one chunk.
type ChunkChoice struct {
	Index int   `json:"index"`
	Delta Delta `json:"delta"`
	// FinishReason is null on every chunk except the one that ends the
	// answer; clients look for the null, so it is a pointer, not omitted.
	FinishReason *string `json:"finish_reason"`
}

// Delta is the new piece of the answer: the role on the first chunk, then
// text.
type Delta struct {
	Role    string `json:"role,omitempty"`
	Content string `json:"content,omitempty"`
}

// Stream writes a chat completion as server-sent events:
//
//	data: {...chunk...}
//
//	data: [DONE]
//
// Every event is flushed as soon as it is written, so tokens reach the
// client as the model produces them.
type Stream struct {
	w  http.ResponseWriter
	rc *http.ResponseController
}

// StartStream sends the event-stream headers and a 200 status. After this
// the status cannot change, so errors go into the stream as events.
func StartStream(w http.ResponseWriter) *Stream {
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	// Tells proxies such as nginx not to buffer the stream.
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	s := &Stream{w: w, rc: http.NewResponseController(w)}
	_ = s.rc.Flush()
	return s
}

// Send writes one event and flushes it. An error usually means the client
// went away; the caller should stop.
func (s *Stream) Send(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if _, err := s.w.Write(append(append([]byte("data: "), b...), '\n', '\n')); err != nil {
		return err
	}
	return s.rc.Flush()
}

// SendError reports a failure inside a stream that has already started, in
// the same envelope as a non-streamed error.
func (s *Stream) SendError(errType, msg string) error {
	var body errorResponse
	body.Error.Message = msg
	body.Error.Type = errType
	return s.Send(body)
}

// Done writes the [DONE] sentinel that tells clients the stream is over.
func (s *Stream) Done() error {
	if _, err := s.w.Write([]byte("data: [DONE]\n\n")); err != nil {
		return err
	}
	return s.rc.Flush()
}
