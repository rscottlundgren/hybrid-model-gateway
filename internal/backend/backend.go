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
