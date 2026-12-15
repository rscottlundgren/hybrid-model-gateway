// Package openai holds the parts of the OpenAI chat-completions API that the
// gateway speaks: the request clients send, the response they expect, and
// the error shape they know how to show.
//
// Only what the gateway uses is modeled. Unknown request fields are ignored,
// as OpenAI-compatible servers usually do, so clients that send extra
// options still work.
package openai

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
)

// ChatRequest is the body of POST /v1/chat/completions.
type ChatRequest struct {
	Model    string    `json:"model"`
	Messages []Message `json:"messages"`
	// MaxCompletionTokens replaces MaxTokens in newer clients; either works.
	MaxTokens           *int           `json:"max_tokens,omitempty"`
	MaxCompletionTokens *int           `json:"max_completion_tokens,omitempty"`
	Temperature         *float64       `json:"temperature,omitempty"`
	Stop                Stop           `json:"stop,omitempty"`
	Stream              bool           `json:"stream,omitempty"`
	StreamOptions       *StreamOptions `json:"stream_options,omitempty"`
	// Tools and ToolChoice are read only to decide whether the request can
	// be answered: the gateway calls no tools. Offered tools are ignored
	// and the model answers in text, which OpenAI's API allows whenever
	// tool_choice is "auto" (the default) or "none". A request that
	// requires a tool call is refused.
	Tools      json.RawMessage `json:"tools,omitempty"`
	ToolChoice json.RawMessage `json:"tool_choice,omitempty"`
}

// Message is one turn of the conversation.
type Message struct {
	Role    string  `json:"role"`
	Content Content `json:"content"`
}

// Content is a message's text. Clients send it either as a plain string or
// as a list of typed parts ([{"type":"text","text":"..."}]); both decode to
// the same text. Only text parts are supported.
type Content string

func (c *Content) UnmarshalJSON(b []byte) error {
	if bytes.Equal(b, []byte("null")) {
		*c = ""
		return nil
	}
	var s string
	if err := json.Unmarshal(b, &s); err == nil {
		*c = Content(s)
		return nil
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if err := json.Unmarshal(b, &parts); err != nil {
		return errors.New("content must be a string or a list of parts")
	}
	var sb strings.Builder
	for _, p := range parts {
		if p.Type != "text" {
			return fmt.Errorf("content part type %q is not supported; only text is", p.Type)
		}
		sb.WriteString(p.Text)
	}
	*c = Content(sb.String())
	return nil
}

// Stop is the stop parameter: a single string or a list of strings.
type Stop []string

func (s *Stop) UnmarshalJSON(b []byte) error {
	var one string
	if err := json.Unmarshal(b, &one); err == nil {
		*s = Stop{one}
		return nil
	}
	var many []string
	if err := json.Unmarshal(b, &many); err != nil {
		return errors.New("stop must be a string or a list of strings")
	}
	*s = many
	return nil
}

// Roles the gateway accepts. "developer" is OpenAI's newer name for system.
var roles = map[string]bool{"system": true, "developer": true, "user": true, "assistant": true}

// Validate reports the first problem with a request, in words a client can
// show to its user.
func (r *ChatRequest) Validate() error {
	if r.Model == "" {
		return errors.New("model is required")
	}
	if len(r.Messages) == 0 {
		return errors.New("messages must not be empty")
	}
	for i, m := range r.Messages {
		if !roles[m.Role] {
			return fmt.Errorf("messages[%d].role %q is not supported", i, m.Role)
		}
	}
	if r.ToolsOffered() && r.toolCallRequired() {
		return errors.New("tool calling is not supported yet: this request requires a tool call (tool_choice)")
	}
	return nil
}

// ToolsOffered reports whether the client sent tool definitions, which the
// gateway ignores (see Tools).
func (r *ChatRequest) ToolsOffered() bool {
	return len(r.Tools) > 0 && !bytes.Equal(r.Tools, []byte("null")) && !bytes.Equal(r.Tools, []byte("[]"))
}

// toolCallRequired reports whether tool_choice forces a tool call: the
// string "required", or an object naming a function.
func (r *ChatRequest) toolCallRequired() bool {
	var choice any
	if len(r.ToolChoice) == 0 || json.Unmarshal(r.ToolChoice, &choice) != nil {
		return false
	}
	switch c := choice.(type) {
	case string:
		return c == "required"
	case map[string]any:
		return true
	}
	return false
}

// MaxOutputTokens returns the requested output limit, preferring the newer
// field, or nil when the client set neither.
func (r *ChatRequest) MaxOutputTokens() *int {
	if r.MaxCompletionTokens != nil {
		return r.MaxCompletionTokens
	}
	return r.MaxTokens
}

// ChatResponse is a non-streaming chat completion.
type ChatResponse struct {
	ID      string   `json:"id"`
	Object  string   `json:"object"` // always "chat.completion"
	Created int64    `json:"created"`
	Model   string   `json:"model"`
	Choices []Choice `json:"choices"`
	Usage   Usage    `json:"usage"`
}

// Choice is one answer. The gateway always returns exactly one.
type Choice struct {
	Index        int             `json:"index"`
	Message      ResponseMessage `json:"message"`
	FinishReason string          `json:"finish_reason"` // "stop" or "length"
}

// ResponseMessage is the assistant's reply.
type ResponseMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// Usage counts tokens, which is what cost is computed from.
type Usage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
}

// Error types clients recognize.
const (
	ErrInvalidRequest = "invalid_request_error"
	ErrServer         = "server_error"
	ErrNotImplemented = "not_implemented"
)

// errorResponse is OpenAI's error envelope: {"error": {...}}.
type errorResponse struct {
	Error struct {
		Message string `json:"message"`
		Type    string `json:"type"`
	} `json:"error"`
}

// WriteError writes an error in the shape OpenAI clients parse and display.
func WriteError(w http.ResponseWriter, status int, errType, msg string) {
	var body errorResponse
	body.Error.Message = msg
	body.Error.Type = errType
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
