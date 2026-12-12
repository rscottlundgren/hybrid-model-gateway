package backend

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime/types"
)

// fakeEvents is a Converse event stream with a fixed list of events.
type fakeEvents struct {
	ch     chan types.ConverseStreamOutput
	err    error
	closed bool
}

func newFakeEvents(err error, evs ...types.ConverseStreamOutput) *fakeEvents {
	ch := make(chan types.ConverseStreamOutput, len(evs))
	for _, e := range evs {
		ch <- e
	}
	close(ch)
	return &fakeEvents{ch: ch, err: err}
}

func (f *fakeEvents) Events() <-chan types.ConverseStreamOutput { return f.ch }
func (f *fakeEvents) Close() error                              { f.closed = true; return nil }
func (f *fakeEvents) Err() error                                { return f.err }

func delta(s string) types.ConverseStreamOutput {
	return &types.ConverseStreamOutputMemberContentBlockDelta{Value: types.ContentBlockDeltaEvent{
		Delta: &types.ContentBlockDeltaMemberText{Value: s},
	}}
}

func stopEvent(r types.StopReason) types.ConverseStreamOutput {
	return &types.ConverseStreamOutputMemberMessageStop{Value: types.MessageStopEvent{StopReason: r}}
}

func usage(in, out int32) types.ConverseStreamOutput {
	return &types.ConverseStreamOutputMemberMetadata{Value: types.ConverseStreamMetadataEvent{
		Usage: &types.TokenUsage{InputTokens: aws.Int32(in), OutputTokens: aws.Int32(out)},
	}}
}

// streaming returns a Bedrock backend whose stream is fake, and records the
// request it was given.
func streaming(es *fakeEvents) (*Bedrock, **bedrockruntime.ConverseStreamInput) {
	var got *bedrockruntime.ConverseStreamInput
	b := &Bedrock{modelID: "model-x", stream: func(_ context.Context, in *bedrockruntime.ConverseStreamInput) (eventSource, error) {
		got = in
		return es, nil
	}}
	return b, &got
}

func TestChatStreamPassesTextAndEndsWithUsage(t *testing.T) {
	es := newFakeEvents(nil,
		&types.ConverseStreamOutputMemberMessageStart{},
		delta("Cancel"), delta(""), delta("lation "), delta("and deadlines."),
		stopEvent(types.StopReasonMaxTokens),
		usage(29, 7),
	)
	b, got := streaming(es)

	var pieces []string
	res, err := b.ChatStream(t.Context(), request(t, `{"model":"hmg-bedrock","messages":[{"role":"system","content":"Be brief."},{"role":"user","content":"Why context?"}],"max_tokens":7}`),
		func(s string) error { pieces = append(pieces, s); return nil })
	if err != nil {
		t.Fatal(err)
	}

	if want := []string{"Cancel", "lation ", "and deadlines."}; strings.Join(pieces, "|") != strings.Join(want, "|") {
		t.Errorf("pieces = %q, want %q (empty deltas skipped)", pieces, want)
	}
	if want := (Result{Model: "model-x", FinishReason: "length", InputTokens: 29, OutputTokens: 7}); *res != want {
		t.Errorf("result = %+v\nwant     %+v", *res, want)
	}
	// The streamed request is built by the same mapping as Chat.
	in := *got
	if aws.ToString(in.ModelId) != "model-x" || len(in.System) != 1 || len(in.Messages) != 1 ||
		aws.ToInt32(in.InferenceConfig.MaxTokens) != 7 {
		t.Errorf("request = model %q, %d system, %d messages", aws.ToString(in.ModelId), len(in.System), len(in.Messages))
	}
	if !es.closed {
		t.Error("event stream was not closed")
	}
}

func TestChatStreamStopsWhenTheClientGoesAway(t *testing.T) {
	es := newFakeEvents(nil, delta("one"), delta("two"), delta("three"))
	b, _ := streaming(es)
	gone := errors.New("client went away")

	calls := 0
	_, err := b.ChatStream(t.Context(), request(t, `{"model":"m","messages":[{"role":"user","content":"hi"}]}`),
		func(string) error { calls++; return gone })
	if !errors.Is(err, gone) || calls != 1 {
		t.Errorf("err = %v after %d calls, want the client's error after 1", err, calls)
	}
	if !es.closed {
		t.Error("event stream was not closed")
	}
}

func TestChatStreamReportsStreamErrors(t *testing.T) {
	boom := errors.New("connection reset")
	b, _ := streaming(newFakeEvents(boom, delta("partial")))
	_, err := b.ChatStream(t.Context(), request(t, `{"model":"m","messages":[{"role":"user","content":"hi"}]}`),
		func(string) error { return nil })
	if !errors.Is(err, boom) {
		t.Errorf("err = %v, want it to wrap the stream error", err)
	}
}

func TestChatStreamHonorsCancellation(t *testing.T) {
	// A stream that never sends anything: only cancellation can end it.
	es := &fakeEvents{ch: make(chan types.ConverseStreamOutput)}
	b, _ := streaming(es)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := b.ChatStream(ctx, request(t, `{"model":"m","messages":[{"role":"user","content":"hi"}]}`),
		func(string) error { return nil })
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
}

func TestChatStreamRejectsBadConversation(t *testing.T) {
	b, got := streaming(newFakeEvents(nil))
	_, err := b.ChatStream(t.Context(), request(t, `{"model":"m","messages":[{"role":"assistant","content":"hi"}]}`),
		func(string) error { return nil })
	if !errors.Is(err, ErrBadConversation) || *got != nil {
		t.Errorf("err = %v, request sent = %v; want ErrBadConversation and nothing sent", err, *got != nil)
	}
}

func TestThrottlingIsMarked(t *testing.T) {
	throttle := &types.ThrottlingException{Message: aws.String("Too many requests")}
	for name, b := range map[string]*Bedrock{
		// Refused before the stream starts (the usual case)...
		"at start": {modelID: "model-x", stream: func(context.Context, *bedrockruntime.ConverseStreamInput) (eventSource, error) {
			return nil, fmt.Errorf("operation error: %w", throttle)
		}},
		// ...or reported by the stream itself.
		"in stream": func() *Bedrock { b, _ := streaming(newFakeEvents(throttle)); return b }(),
	} {
		_, err := b.ChatStream(t.Context(), request(t, `{"model":"m","messages":[{"role":"user","content":"hi"}]}`),
			func(string) error { return nil })
		if !errors.Is(err, ErrThrottled) || !errors.As(err, &throttle) {
			t.Errorf("%s: err = %v, want ErrThrottled wrapping the Bedrock error", name, err)
		}
	}

	// Other failures are not throttling.
	b, _ := streaming(newFakeEvents(errors.New("connection reset")))
	_, err := b.ChatStream(t.Context(), request(t, `{"model":"m","messages":[{"role":"user","content":"hi"}]}`),
		func(string) error { return nil })
	if errors.Is(err, ErrThrottled) {
		t.Errorf("err = %v, should not be ErrThrottled", err)
	}
}
