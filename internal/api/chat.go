package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/rscottlundgren/hybrid-model-gateway/internal/backend"
	"github.com/rscottlundgren/hybrid-model-gateway/internal/openai"
	"github.com/rscottlundgren/hybrid-model-gateway/internal/wide"
)

// maxBody caps a request body. Coding prompts carry whole files as
// context, so the cap is generous; it exists to stop runaway uploads.
const maxBody = 16 << 20 // 16 MiB

// chat answers POST /v1/chat/completions.
func (d Deps) chat(w http.ResponseWriter, r *http.Request) {
	var req openai.ChatRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
	if err := dec.Decode(&req); err != nil {
		openai.WriteError(w, http.StatusBadRequest, openai.ErrInvalidRequest, "invalid JSON body: "+err.Error())
		return
	}
	if err := req.Validate(); err != nil {
		openai.WriteError(w, http.StatusBadRequest, openai.ErrInvalidRequest, err.Error())
		return
	}
	requestFields(r.Context(), &req)

	// hmg-auto lets the gateway choose; the other two name a backend. Either
	// way the main event says where the request went and why.
	var be backend.Backend
	reason := "requested"
	switch req.Model {
	case "hmg-auto":
		dec := d.Route.Pick(&req, d.Home, d.Bedrock)
		be, reason = dec.Backend, dec.Reason
		wide.Add(r.Context(), slog.Int("hmg.route.estimated_prompt_tokens", dec.PromptTokens))
	case "hmg-bedrock":
		be = d.Bedrock
	case "hmg-home":
		be = d.Home
	default:
		openai.WriteError(w, http.StatusNotFound, openai.ErrInvalidRequest,
			"model "+req.Model+" does not exist; GET /v1/models lists the models")
		return
	}
	wide.Add(r.Context(), slog.String("hmg.route.reason", reason))
	if be == nil {
		openai.WriteError(w, http.StatusServiceUnavailable, openai.ErrServer, req.Model+" is not configured")
		return
	}
	backendFields(r.Context(), be)
	w.Header().Set("X-HMG-Route", reason)

	if req.Stream {
		st, ok := be.(backend.Streamer)
		if !ok {
			openai.WriteError(w, http.StatusBadRequest, openai.ErrInvalidRequest, req.Model+" does not support streaming")
			return
		}
		streamChat(w, r, &req, st)
		return
	}

	ctx, span := startBackendSpan(r.Context(), be, &req)
	res, err := be.Chat(ctx, &req)
	endBackendSpan(span, res, err)
	if err != nil {
		writeBackendError(w, r, be, err)
		return
	}

	// The response names the gateway model the client asked for; the model
	// that actually answered goes in a header (and, later, the wide event).
	id := "chatcmpl-" + randomID()
	resultFields(r.Context(), id, res)
	w.Header().Set("X-HMG-Backend", be.Name())
	w.Header().Set("X-HMG-Backend-Model", res.Model)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(openai.ChatResponse{
		ID:      id,
		Object:  "chat.completion",
		Created: time.Now().Unix(),
		Model:   req.Model,
		Choices: []openai.Choice{{
			Message:      openai.ResponseMessage{Role: "assistant", Content: res.Text},
			FinishReason: res.FinishReason,
		}},
		Usage: openai.Usage{
			PromptTokens:     res.InputTokens,
			CompletionTokens: res.OutputTokens,
			TotalTokens:      res.InputTokens + res.OutputTokens,
		},
	})
}

// writeBackendError answers a backend failure that happened before any
// response was sent. The details stay in the log; the client gets a stable
// message.
func writeBackendError(w http.ResponseWriter, r *http.Request, be backend.Backend, err error) {
	if errors.Is(err, backend.ErrBadConversation) {
		openai.WriteError(w, http.StatusBadRequest, openai.ErrInvalidRequest, err.Error())
		return
	}
	if r.Context().Err() != nil {
		return // the client went away; nobody is listening
	}
	logBackendError(r, be, err)
	openai.WriteError(w, http.StatusBadGateway, openai.ErrServer, be.Name()+" backend failed")
}

func logBackendError(r *http.Request, be backend.Backend, err error) {
	slog.ErrorContext(r.Context(), "backend failed",
		"event.name", "gen_ai.backend.error", "gen_ai.backend", be.Name(), "error.message", err.Error())
}

// streamChat answers with server-sent events. The stream is started only
// when the first piece of text arrives, so a failure before that (a bad
// conversation, access denied, throttling) still gets a proper HTTP status.
// After the stream starts, a failure becomes an error event.
func streamChat(w http.ResponseWriter, r *http.Request, req *openai.ChatRequest, be backend.Streamer) {
	began := time.Now()
	id, created := "chatcmpl-"+randomID(), began.Unix()
	chunk := func(c openai.ChunkChoice) openai.ChatChunk {
		return openai.ChatChunk{ID: id, Object: "chat.completion.chunk", Created: created,
			Model: req.Model, Choices: []openai.ChunkChoice{c}}
	}

	// Headers go out with the first event, so the model must be known
	// before the answer is; backends that know it up front say so.
	model := backendModel(be)
	ctx, span := startBackendSpan(r.Context(), be, req)

	var stream *openai.Stream
	start := func() error {
		if stream != nil {
			return nil
		}
		w.Header().Set("X-HMG-Backend", be.Name())
		if model != "" {
			w.Header().Set("X-HMG-Backend-Model", model)
		}
		// How long the client waited for the first word: for a person
		// watching an editor, this is the latency that matters.
		wide.Add(r.Context(), slog.Float64("hmg.time_to_first_token_ms", ms(time.Since(began))))
		span.AddEvent("gen_ai.first_token")
		stream = openai.StartStream(w)
		return stream.Send(chunk(openai.ChunkChoice{Delta: openai.Delta{Role: "assistant"}}))
	}

	res, err := be.ChatStream(ctx, req, func(text string) error {
		if err := start(); err != nil {
			return err
		}
		return stream.Send(chunk(openai.ChunkChoice{Delta: openai.Delta{Content: text}}))
	})
	endBackendSpan(span, res, err)
	if err != nil {
		if stream == nil {
			writeBackendError(w, r, be, err)
			return
		}
		if r.Context().Err() != nil {
			return // the client went away mid-answer
		}
		logBackendError(r, be, err)
		_ = stream.SendError(openai.ErrServer, be.Name()+" backend failed")
		return
	}

	resultFields(r.Context(), id, res)

	// The model may finish without any text (an empty answer); the client
	// still gets a well-formed stream.
	if err := start(); err != nil {
		return
	}
	finish := res.FinishReason
	if err := stream.Send(chunk(openai.ChunkChoice{FinishReason: &finish})); err != nil {
		return
	}
	if req.StreamOptions != nil && req.StreamOptions.IncludeUsage {
		u := openai.Usage{PromptTokens: res.InputTokens, CompletionTokens: res.OutputTokens,
			TotalTokens: res.InputTokens + res.OutputTokens}
		if err := stream.Send(openai.ChatChunk{ID: id, Object: "chat.completion.chunk", Created: created,
			Model: req.Model, Choices: []openai.ChunkChoice{}, Usage: &u}); err != nil {
			return
		}
	}
	_ = stream.Done()
}

// requestFields puts what the client asked for on the main event. Prompts
// never go on it: they can hold code and secrets.
func requestFields(ctx context.Context, req *openai.ChatRequest) {
	wide.Add(ctx,
		slog.String("gen_ai.operation.name", "chat"),
		slog.String("gen_ai.request.model", req.Model),
		slog.Bool("hmg.stream", req.Stream),
		slog.Int("hmg.request.messages", len(req.Messages)),
	)
	if n := req.MaxOutputTokens(); n != nil {
		wide.Add(ctx, slog.Int("gen_ai.request.max_tokens", *n))
	}
	if req.Temperature != nil {
		wide.Add(ctx, slog.Float64("gen_ai.request.temperature", *req.Temperature))
	}
}

// backendFields names the backend that will answer.
func backendFields(ctx context.Context, be backend.Backend) {
	wide.Add(ctx, slog.String("hmg.backend", be.Name()))
	if p, ok := be.(interface{ Provider() string }); ok {
		wide.Add(ctx, slog.String("gen_ai.provider.name", p.Provider()))
	}
}

// resultFields records what the backend answered with. Cost is not here: it
// is worked out when the events are queried, from the model and tokens.
func resultFields(ctx context.Context, id string, res *backend.Result) {
	wide.Add(ctx,
		slog.String("gen_ai.response.id", id),
		slog.String("gen_ai.response.model", res.Model),
		slog.Any("gen_ai.response.finish_reasons", []string{res.FinishReason}),
		slog.Int("gen_ai.usage.input_tokens", res.InputTokens),
		slog.Int("gen_ai.usage.output_tokens", res.OutputTokens),
	)
}

// ms converts a duration to milliseconds with microsecond precision.
func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }

// randomID returns 12 random bytes as hex, for completion IDs.
func randomID() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
