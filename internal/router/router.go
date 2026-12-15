// Package router decides which backend answers an hmg-auto request.
//
// The rule (the proposal's, ADR-0005): short prompts go to the home model,
// which is free and private; long prompts go to Bedrock. Long matters twice
// at home: the CPU reads prompts at about 30 tokens a second, and the
// model's context window (4,096 tokens as Ollama runs it) would cut a long
// prompt off. A busy or unhealthy home node also sends requests to Bedrock;
// that part arrives with the circuit breaker.
package router

import (
	"github.com/rscottlundgren/hybrid-model-gateway/internal/backend"
	"github.com/rscottlundgren/hybrid-model-gateway/internal/openai"
)

// Why a request went where it did. The reason goes on the main event, so
// routing can be counted and checked afterwards.
const (
	ShortPrompt          = "short_prompt"
	LongPrompt           = "long_prompt"
	HomeNotConfigured    = "home_not_configured"
	BedrockNotConfigured = "bedrock_not_configured"
)

// Rule is the routing rule's one setting.
type Rule struct {
	// MaxHomePromptTokens is the largest estimated prompt the home model
	// takes; anything bigger goes to Bedrock.
	MaxHomePromptTokens int
}

// Decision is where a request goes, and why.
type Decision struct {
	Backend      backend.Backend
	Reason       string
	PromptTokens int // the estimate the decision used
}

// Pick chooses between the home and Bedrock backends; either may be nil
// (not configured), in which case the other is used whatever the prompt.
// It returns a nil Backend only when both are nil.
func (r Rule) Pick(req *openai.ChatRequest, home, bedrock backend.Backend) Decision {
	n := EstimateTokens(req)
	switch {
	case home == nil:
		return Decision{Backend: bedrock, Reason: HomeNotConfigured, PromptTokens: n}
	case bedrock == nil:
		return Decision{Backend: home, Reason: BedrockNotConfigured, PromptTokens: n}
	case n > r.MaxHomePromptTokens:
		return Decision{Backend: bedrock, Reason: LongPrompt, PromptTokens: n}
	default:
		return Decision{Backend: home, Reason: ShortPrompt, PromptTokens: n}
	}
}

// EstimateTokens guesses a prompt's size in tokens without a tokenizer:
// about four characters a token for English and code, plus a few tokens
// per message for the chat template. The models' own tokenizers differ
// (Claude and Qwen count the same prompt differently), so an estimate is
// all a router can share; the real counts arrive on the main event.
func EstimateTokens(req *openai.ChatRequest) int {
	chars := 0
	for _, m := range req.Messages {
		chars += len(m.Content)
	}
	return (chars+3)/4 + 4*len(req.Messages)
}
