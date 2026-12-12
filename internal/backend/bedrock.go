package backend

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime/types"

	"github.com/rscottlundgren/hybrid-model-gateway/internal/openai"
)

// converser is the one Bedrock call the backend makes. Tests substitute a
// fake, so no test needs AWS.
type converser interface {
	Converse(ctx context.Context, in *bedrockruntime.ConverseInput,
		opts ...func(*bedrockruntime.Options)) (*bedrockruntime.ConverseOutput, error)
}

// Bedrock calls a model on Amazon Bedrock through the Converse API, which
// takes the same request shape for every model family (Claude, Nova, ...),
// so changing models is configuration, not code.
type Bedrock struct {
	client  converser
	modelID string
	region  string
}

// DefaultRegion is used when neither AWS_REGION nor the AWS profile names a
// region. ECS always sets AWS_REGION; a laptop profile may not.
const DefaultRegion = "us-east-1"

// NewBedrock uses the default AWS credential chain: AWS_PROFILE on a laptop,
// the task role in ECS. No credentials are passed in or stored.
func NewBedrock(ctx context.Context, modelID string) (*Bedrock, error) {
	cfg, err := config.LoadDefaultConfig(ctx)
	if err != nil {
		return nil, fmt.Errorf("load AWS config: %w", err)
	}
	if cfg.Region == "" {
		cfg.Region = DefaultRegion
	}
	return &Bedrock{client: bedrockruntime.NewFromConfig(cfg), modelID: modelID, region: cfg.Region}, nil
}

// Region is the AWS region the backend calls.
func (b *Bedrock) Region() string { return b.region }

func (b *Bedrock) Name() string { return "bedrock" }

func (b *Bedrock) Chat(ctx context.Context, req *openai.ChatRequest) (*Result, error) {
	in, err := toConverse(req, b.modelID)
	if err != nil {
		return nil, err
	}
	out, err := b.client.Converse(ctx, in)
	if err != nil {
		return nil, fmt.Errorf("bedrock converse: %w", err)
	}
	res := fromConverse(out)
	res.Model = b.modelID
	return res, nil
}

// ErrBadConversation means the messages cannot be sent to Bedrock as given.
var ErrBadConversation = errors.New("bad conversation")

// toConverse maps an OpenAI request onto the Converse API:
//   - system and developer messages become Converse's separate system field;
//   - Converse wants turns to alternate user/assistant, so consecutive
//     messages from the same role are joined;
//   - empty messages are dropped, because Bedrock rejects empty content;
//   - the conversation must start with the user.
func toConverse(req *openai.ChatRequest, modelID string) (*bedrockruntime.ConverseInput, error) {
	in := &bedrockruntime.ConverseInput{ModelId: aws.String(modelID)}

	for _, m := range req.Messages {
		text := string(m.Content)
		if strings.TrimSpace(text) == "" {
			continue
		}
		var role types.ConversationRole
		switch m.Role {
		case "system", "developer":
			in.System = append(in.System, &types.SystemContentBlockMemberText{Value: text})
			continue
		case "user":
			role = types.ConversationRoleUser
		case "assistant":
			role = types.ConversationRoleAssistant
		default:
			return nil, fmt.Errorf("%w: role %q", ErrBadConversation, m.Role)
		}

		if n := len(in.Messages); n > 0 && in.Messages[n-1].Role == role {
			last := in.Messages[n-1].Content[0].(*types.ContentBlockMemberText)
			last.Value += "\n\n" + text
			continue
		}
		in.Messages = append(in.Messages, types.Message{
			Role:    role,
			Content: []types.ContentBlock{&types.ContentBlockMemberText{Value: text}},
		})
	}

	if len(in.Messages) == 0 {
		return nil, fmt.Errorf("%w: no user or assistant text", ErrBadConversation)
	}
	if in.Messages[0].Role != types.ConversationRoleUser {
		return nil, fmt.Errorf("%w: the first message must be from the user", ErrBadConversation)
	}

	inf := &types.InferenceConfiguration{}
	if n := req.MaxOutputTokens(); n != nil {
		inf.MaxTokens = aws.Int32(int32(*n))
	}
	if req.Temperature != nil {
		inf.Temperature = aws.Float32(float32(*req.Temperature))
	}
	if len(req.Stop) > 0 {
		inf.StopSequences = req.Stop
	}
	in.InferenceConfig = inf
	return in, nil
}

// fromConverse maps Bedrock's answer back to a backend-neutral result.
func fromConverse(out *bedrockruntime.ConverseOutput) *Result {
	res := &Result{FinishReason: finishReason(out.StopReason)}
	if msg, ok := out.Output.(*types.ConverseOutputMemberMessage); ok {
		var sb strings.Builder
		for _, c := range msg.Value.Content {
			if t, ok := c.(*types.ContentBlockMemberText); ok {
				sb.WriteString(t.Value)
			}
		}
		res.Text = sb.String()
	}
	if u := out.Usage; u != nil {
		res.InputTokens = int(aws.ToInt32(u.InputTokens))
		res.OutputTokens = int(aws.ToInt32(u.OutputTokens))
	}
	return res
}

// finishReason translates Bedrock's stop reason into OpenAI's vocabulary.
func finishReason(r types.StopReason) string {
	switch r {
	case types.StopReasonMaxTokens:
		return "length"
	case types.StopReasonContentFiltered, types.StopReasonGuardrailIntervened:
		return "content_filter"
	case types.StopReasonToolUse:
		return "tool_calls"
	default: // end_turn, stop_sequence
		return "stop"
	}
}
