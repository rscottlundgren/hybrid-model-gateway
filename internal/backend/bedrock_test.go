package backend

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime/types"

	"github.com/rscottlundgren/hybrid-model-gateway/internal/openai"
)

func request(t *testing.T, body string) *openai.ChatRequest {
	t.Helper()
	var r openai.ChatRequest
	if err := json.Unmarshal([]byte(body), &r); err != nil {
		t.Fatal(err)
	}
	return &r
}

// text returns the text of a Converse message.
func text(m types.Message) string {
	return m.Content[0].(*types.ContentBlockMemberText).Value
}

func TestToConverseMapsRolesAndSettings(t *testing.T) {
	in, err := toConverse(request(t, `{
		"model":"hmg-bedrock",
		"messages":[
			{"role":"system","content":"Be brief."},
			{"role":"developer","content":"Use Go."},
			{"role":"user","content":"Hi"},
			{"role":"user","content":"Write a loop."},
			{"role":"assistant","content":""},
			{"role":"assistant","content":"for {}"},
			{"role":"user","content":"Thanks"}
		],
		"max_tokens":256, "temperature":0.2, "stop":["END"]
	}`), "model-x")
	if err != nil {
		t.Fatal(err)
	}

	if aws.ToString(in.ModelId) != "model-x" {
		t.Errorf("ModelId = %q", aws.ToString(in.ModelId))
	}
	if len(in.System) != 2 {
		t.Errorf("System blocks = %d, want 2 (system + developer)", len(in.System))
	}

	// Two user turns joined, the empty assistant turn dropped.
	wantRoles := []types.ConversationRole{"user", "assistant", "user"}
	wantText := []string{"Hi\n\nWrite a loop.", "for {}", "Thanks"}
	if len(in.Messages) != len(wantRoles) {
		t.Fatalf("messages = %d, want %d", len(in.Messages), len(wantRoles))
	}
	for i, m := range in.Messages {
		if m.Role != wantRoles[i] || text(m) != wantText[i] {
			t.Errorf("messages[%d] = %s %q, want %s %q", i, m.Role, text(m), wantRoles[i], wantText[i])
		}
	}

	ic := in.InferenceConfig
	if aws.ToInt32(ic.MaxTokens) != 256 || aws.ToFloat32(ic.Temperature) != 0.2 || len(ic.StopSequences) != 1 {
		t.Errorf("InferenceConfig = max %d, temp %v, stop %v",
			aws.ToInt32(ic.MaxTokens), aws.ToFloat32(ic.Temperature), ic.StopSequences)
	}
}

func TestToConverseRejects(t *testing.T) {
	cases := map[string]string{
		"assistant first": `{"model":"m","messages":[{"role":"assistant","content":"hi"},{"role":"user","content":"x"}]}`,
		"only system":     `{"model":"m","messages":[{"role":"system","content":"x"}]}`,
		"all empty":       `{"model":"m","messages":[{"role":"user","content":"  "}]}`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := toConverse(request(t, body), "m"); !errors.Is(err, ErrBadConversation) {
				t.Errorf("err = %v, want ErrBadConversation", err)
			}
		})
	}
}

func TestFinishReason(t *testing.T) {
	cases := map[types.StopReason]string{
		types.StopReasonEndTurn:             "stop",
		types.StopReasonStopSequence:        "stop",
		types.StopReasonMaxTokens:           "length",
		types.StopReasonContentFiltered:     "content_filter",
		types.StopReasonGuardrailIntervened: "content_filter",
		types.StopReasonToolUse:             "tool_calls",
	}
	for in, want := range cases {
		if got := finishReason(in); got != want {
			t.Errorf("finishReason(%s) = %q, want %q", in, got, want)
		}
	}
}

// fakeConverser records the request and returns a canned answer.
type fakeConverser struct {
	got *bedrockruntime.ConverseInput
	out *bedrockruntime.ConverseOutput
	err error
}

func (f *fakeConverser) Converse(_ context.Context, in *bedrockruntime.ConverseInput,
	_ ...func(*bedrockruntime.Options)) (*bedrockruntime.ConverseOutput, error) {
	f.got = in
	return f.out, f.err
}

func TestBedrockChat(t *testing.T) {
	fake := &fakeConverser{out: &bedrockruntime.ConverseOutput{
		Output: &types.ConverseOutputMemberMessage{Value: types.Message{
			Role: types.ConversationRoleAssistant,
			Content: []types.ContentBlock{
				&types.ContentBlockMemberText{Value: "gateway "},
				&types.ContentBlockMemberText{Value: "test ok"},
			},
		}},
		StopReason: types.StopReasonEndTurn,
		Usage:      &types.TokenUsage{InputTokens: aws.Int32(14), OutputTokens: aws.Int32(6)},
	}}
	b := &Bedrock{client: fake, modelID: "us.anthropic.claude-haiku-4-5-20251001-v1:0"}

	res, err := b.Chat(t.Context(), request(t, `{"model":"hmg-bedrock","messages":[{"role":"user","content":"Reply: gateway test ok"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if aws.ToString(fake.got.ModelId) != b.modelID {
		t.Errorf("sent ModelId %q, want %q", aws.ToString(fake.got.ModelId), b.modelID)
	}
	want := Result{Model: b.modelID, Text: "gateway test ok", FinishReason: "stop", InputTokens: 14, OutputTokens: 6}
	if *res != want {
		t.Errorf("result = %+v\nwant     %+v", *res, want)
	}
}

func TestBedrockChatWrapsErrors(t *testing.T) {
	boom := errors.New("throttled")
	b := &Bedrock{client: &fakeConverser{err: boom}, modelID: "m"}
	_, err := b.Chat(t.Context(), request(t, `{"model":"m","messages":[{"role":"user","content":"hi"}]}`))
	if !errors.Is(err, boom) {
		t.Errorf("err = %v, want it to wrap the Bedrock error", err)
	}
}
