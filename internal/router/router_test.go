package router

import (
	"context"
	"strings"
	"testing"

	"github.com/rscottlundgren/hybrid-model-gateway/internal/backend"
	"github.com/rscottlundgren/hybrid-model-gateway/internal/openai"
)

type named string

func (n named) Name() string { return string(n) }
func (named) Chat(context.Context, *openai.ChatRequest) (*backend.Result, error) {
	return nil, nil
}

func prompt(chars int) *openai.ChatRequest {
	return &openai.ChatRequest{Messages: []openai.Message{{Role: "user", Content: openai.Content(strings.Repeat("x", chars))}}}
}

func TestEstimateTokens(t *testing.T) {
	req := &openai.ChatRequest{Messages: []openai.Message{
		{Role: "system", Content: "Answer in Go."},  // 13 chars
		{Role: "user", Content: "Reverse a slice."}, // 16 chars
	}}
	if got, want := EstimateTokens(req), (29+3)/4+8; got != want {
		t.Errorf("EstimateTokens = %d, want %d", got, want)
	}
}

func TestPick(t *testing.T) {
	home, bedrock := named("home"), named("bedrock")
	rule := Rule{MaxHomePromptTokens: 100}
	// 4 per message overhead: 384 chars -> 96 + 4 = 100 tokens (at the limit),
	// 388 chars -> 97 + 4 = 101 (over it).
	cases := []struct {
		name          string
		req           *openai.ChatRequest
		home, bedrock backend.Backend
		want          backend.Backend
		reason        string
	}{
		{"short goes home", prompt(40), home, bedrock, home, ShortPrompt},
		{"at the limit goes home", prompt(384), home, bedrock, home, ShortPrompt},
		{"over the limit goes to Bedrock", prompt(388), home, bedrock, bedrock, LongPrompt},
		{"no home: Bedrock, however short", prompt(40), nil, bedrock, bedrock, HomeNotConfigured},
		{"no Bedrock: home, however long", prompt(4000), home, nil, home, BedrockNotConfigured},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := rule.Pick(c.req, c.home, c.bedrock)
			if d.Backend != c.want || d.Reason != c.reason {
				t.Errorf("Pick = %v (%s), want %v (%s)", d.Backend, d.Reason, c.want, c.reason)
			}
			if d.PromptTokens != EstimateTokens(c.req) {
				t.Errorf("PromptTokens = %d", d.PromptTokens)
			}
		})
	}
}
