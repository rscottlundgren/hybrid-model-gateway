// Package backend holds the model backends the gateway routes to: Amazon
// Bedrock now, the home node's Ollama later. Each takes an OpenAI-shaped
// request and returns a backend-neutral result, so the HTTP layer and the
// router never see a provider's API.
package backend

import (
	"context"

	"github.com/rscottlundgren/hybrid-model-gateway/internal/openai"
)

// Backend answers chat requests.
type Backend interface {
	// Name identifies the backend in logs and telemetry ("bedrock", "home").
	Name() string
	// Chat returns one complete answer.
	Chat(ctx context.Context, req *openai.ChatRequest) (*Result, error)
}

// Streamer is a Backend that can also stream its answer. onText receives
// each new piece of text as the model produces it; if it returns an error
// (usually: the client went away), the backend stops and returns it. The
// Result carries no Text, only the model, finish reason and token counts.
type Streamer interface {
	Backend
	ChatStream(ctx context.Context, req *openai.ChatRequest, onText func(string) error) (*Result, error)
}

// Result is a backend's answer, before it is shaped for the client.
type Result struct {
	// Model is the model that actually answered, e.g. a Bedrock model ID.
	Model string
	Text  string
	// FinishReason uses OpenAI's values: "stop", "length",
	// "content_filter" or "tool_calls".
	FinishReason string
	InputTokens  int
	OutputTokens int
}
