package api

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/rscottlundgren/hybrid-model-gateway/internal/backend"
	"github.com/rscottlundgren/hybrid-model-gateway/internal/openai"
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

	var be backend.Backend
	switch req.Model {
	case "hmg-bedrock":
		be = d.Bedrock
	case "hmg-home":
		openai.WriteError(w, http.StatusNotImplemented, openai.ErrNotImplemented, "the home model is not connected yet")
		return
	default:
		openai.WriteError(w, http.StatusNotFound, openai.ErrInvalidRequest,
			"model "+req.Model+" does not exist; GET /v1/models lists the models")
		return
	}
	if be == nil {
		openai.WriteError(w, http.StatusServiceUnavailable, openai.ErrServer, req.Model+" is not configured")
		return
	}

	if req.Stream {
		st, ok := be.(backend.Streamer)
		if !ok {
			openai.WriteError(w, http.StatusBadRequest, openai.ErrInvalidRequest, req.Model+" does not support streaming")
			return
		}
		streamChat(w, r, &req, st)
		return
	}

	res, err := be.Chat(r.Context(), &req)
	if err != nil {
		writeBackendError(w, r, be, err)
		return
	}

	// The response names the gateway model the client asked for; the model
	// that actually answered goes in a header (and, later, the wide event).
	w.Header().Set("X-HMG-Backend", be.Name())
	w.Header().Set("X-HMG-Backend-Model", res.Model)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(openai.ChatResponse{
		ID:      "chatcmpl-" + randomID(),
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
	id, created := "chatcmpl-"+randomID(), time.Now().Unix()
	chunk := func(c openai.ChunkChoice) openai.ChatChunk {
		return openai.ChatChunk{ID: id, Object: "chat.completion.chunk", Created: created,
			Model: req.Model, Choices: []openai.ChunkChoice{c}}
	}

	// Headers go out with the first event, so the model must be known
	// before the answer is; backends that know it up front say so.
	model := ""
	if m, ok := be.(interface{ ModelID() string }); ok {
		model = m.ModelID()
	}

	var stream *openai.Stream
	start := func() error {
		if stream != nil {
			return nil
		}
		w.Header().Set("X-HMG-Backend", be.Name())
		if model != "" {
			w.Header().Set("X-HMG-Backend-Model", model)
		}
		stream = openai.StartStream(w)
		return stream.Send(chunk(openai.ChunkChoice{Delta: openai.Delta{Role: "assistant"}}))
	}

	res, err := be.ChatStream(r.Context(), req, func(text string) error {
		if err := start(); err != nil {
			return err
		}
		return stream.Send(chunk(openai.ChunkChoice{Delta: openai.Delta{Content: text}}))
	})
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

// randomID returns 12 random bytes as hex, for completion IDs.
func randomID() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
