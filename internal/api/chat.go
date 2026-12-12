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
	if req.Stream {
		openai.WriteError(w, http.StatusBadRequest, openai.ErrInvalidRequest, "stream: true is not supported yet")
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

	res, err := be.Chat(r.Context(), &req)
	if err != nil {
		if errors.Is(err, backend.ErrBadConversation) {
			openai.WriteError(w, http.StatusBadRequest, openai.ErrInvalidRequest, err.Error())
			return
		}
		// The details stay in the log; the client gets a stable message.
		slog.ErrorContext(r.Context(), "backend failed",
			"event.name", "gen_ai.backend.error", "gen_ai.backend", be.Name(), "error.message", err.Error())
		openai.WriteError(w, http.StatusBadGateway, openai.ErrServer, be.Name()+" backend failed")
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

// randomID returns 12 random bytes as hex, for completion IDs.
func randomID() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
