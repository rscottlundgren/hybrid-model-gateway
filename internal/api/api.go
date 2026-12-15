// Package api holds the gateway's HTTP routes.
package api

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/rscottlundgren/hybrid-model-gateway/internal/backend"
	"github.com/rscottlundgren/hybrid-model-gateway/internal/breaker"
	"github.com/rscottlundgren/hybrid-model-gateway/internal/router"
)

// Deps are the backends the routes call. A nil backend answers 503, so the
// gateway can start with only some of them configured.
type Deps struct {
	Bedrock backend.Backend
	// Home is the home node's model (Ollama), behind hmg-home.
	Home backend.Backend
	// Route decides where hmg-auto requests go.
	Route router.Rule
	// HomeBreaker tracks the home node's health (ADR-0004); nil means no
	// breaker, and the home node is always tried.
	HomeBreaker *breaker.Breaker
	// HomeFirstTokenTimeout is how long a streamed answer from the home node
	// may take to produce its first text before it counts as failed (and,
	// for hmg-auto, is retried on Bedrock). Zero means no limit.
	HomeFirstTokenTimeout time.Duration
	// HomeStallTimeout is how long a home answer may then go without text.
	HomeStallTimeout time.Duration
}

// NewHandler returns the gateway's routes.
func NewHandler(d Deps) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", healthz)
	mux.HandleFunc("GET /v1/models", listModels)
	mux.HandleFunc("POST /v1/chat/completions", d.chat)
	return mux
}

// model is one entry in an OpenAI-compatible model list.
type model struct {
	ID      string `json:"id"`
	Object  string `json:"object"`
	Created int64  `json:"created"`
	OwnedBy string `json:"owned_by"`
}

// modelList is the body of GET /v1/models.
type modelList struct {
	Object string  `json:"object"`
	Data   []model `json:"data"`
}

// listedSince is the "created" time reported for every model: when the
// gateway started listing it, not when the underlying model was released.
var listedSince = time.Date(2026, time.December, 11, 0, 0, 0, 0, time.UTC).Unix()

// models is static for now. The IDs are the gateway's own names; which
// model actually answers behind each one is configuration.
var models = modelList{
	Object: "list",
	Data: []model{
		{ID: "hmg-auto", Object: "model", Created: listedSince, OwnedBy: "gateway"},
		{ID: "hmg-home", Object: "model", Created: listedSince, OwnedBy: "home"},
		{ID: "hmg-bedrock", Object: "model", Created: listedSince, OwnedBy: "aws-bedrock"},
	},
}

// listModels answers GET /v1/models, which clients such as Zed, Continue
// and Aider call to fill their model pickers.
func listModels(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(models)
}

// healthz answers the load balancer's health check. It says only that the
// process is up; it does not check the backends.
func healthz(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write([]byte("ok\n"))
}
