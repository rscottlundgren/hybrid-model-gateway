package backend

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net"
	"net/http"
	"strings"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/rscottlundgren/hybrid-model-gateway/internal/openai"
	"github.com/rscottlundgren/hybrid-model-gateway/internal/wide"
)

// Ollama answers from the home node's Ollama server through its native
// /api/chat endpoint. The native API is used instead of Ollama's
// OpenAI-compatible one because only it reports how the time was spent
// (loading the model, reading the prompt, writing the answer).
type Ollama struct {
	base   string // e.g. http://localhost:11434, no trailing slash
	model  string
	client *http.Client
}

// NewOllama returns a backend for the Ollama server at baseURL.
//
// The client connects with a short timeout, so a node that is off fails
// fast, but sets no overall timeout: a long answer from a CPU-only model
// can take minutes, and the request's context already ends it when the
// client gives up.
func NewOllama(baseURL, model string) *Ollama {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.DialContext = (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	return &Ollama{base: strings.TrimRight(baseURL, "/"), model: model, client: &http.Client{Transport: tr}}
}

func (o *Ollama) Name() string     { return "home" }
func (o *Ollama) ModelID() string  { return o.model }
func (o *Ollama) Provider() string { return "ollama" }

// Chat returns one complete answer.
func (o *Ollama) Chat(ctx context.Context, req *openai.ChatRequest) (*Result, error) {
	resp, err := o.post(ctx, req, false)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	var out ollamaResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, fmt.Errorf("ollama: reading the answer: %w", err)
	}
	if out.Error != "" {
		return nil, fmt.Errorf("ollama: %s", out.Error)
	}
	recordTimings(ctx, &out)
	res := out.result()
	res.Text = out.Message.Content
	return res, nil
}

// Ping asks Ollama for its version: the cheapest call that proves the
// tunnel, the node and the server are all up. The circuit breaker's probe
// uses it.
func (o *Ollama) Ping(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, o.base+"/api/version", nil)
	if err != nil {
		return err
	}
	resp, err := o.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("ollama: %s", resp.Status)
	}
	return nil
}

// ChatStream streams the answer. Ollama sends one JSON object per line:
// pieces of text with done=false, then a last line with done=true, the
// finish reason and the token counts.
func (o *Ollama) ChatStream(ctx context.Context, req *openai.ChatRequest, onText func(string) error) (*Result, error) {
	resp, err := o.post(ctx, req, true)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 64<<10), 1<<20) // a line holds one piece; 1 MiB is plenty
	for sc.Scan() {
		if len(bytes.TrimSpace(sc.Bytes())) == 0 {
			continue
		}
		var line ollamaResponse
		if err := json.Unmarshal(sc.Bytes(), &line); err != nil {
			return nil, fmt.Errorf("ollama: reading the stream: %w", err)
		}
		if line.Error != "" {
			return nil, fmt.Errorf("ollama: %s", line.Error)
		}
		if line.Message.Content != "" {
			if err := onText(line.Message.Content); err != nil {
				return nil, err // usually: the client went away
			}
		}
		if line.Done {
			recordTimings(ctx, &line)
			return line.result(), nil
		}
	}
	// A cancelled context closes the body, so the read error says why;
	// report the context's error rather than the read's.
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("ollama: reading the stream: %w", err)
	}
	return nil, errors.New("ollama: the stream ended before the answer was done")
}

// post sends the request to /api/chat and returns the response if Ollama
// accepted it. A refusal (unknown model, bad options) becomes an error with
// Ollama's own message.
func (o *Ollama) post(ctx context.Context, req *openai.ChatRequest, stream bool) (*http.Response, error) {
	body, err := json.Marshal(toOllama(req, o.model, stream))
	if err != nil {
		return nil, err
	}
	hreq, err := http.NewRequestWithContext(ctx, http.MethodPost, o.base+"/api/chat", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	hreq.Header.Set("Content-Type", "application/json")

	resp, err := o.client.Do(hreq)
	if err != nil {
		return nil, fmt.Errorf("ollama: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		var e struct {
			Error string `json:"error"`
		}
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		if json.Unmarshal(b, &e) != nil || e.Error == "" {
			e.Error = strings.TrimSpace(string(b))
		}
		return nil, fmt.Errorf("ollama: %s: %s", resp.Status, e.Error)
	}
	return resp, nil
}

// ollamaRequest is the body of POST /api/chat.
type ollamaRequest struct {
	Model    string          `json:"model"`
	Messages []ollamaMessage `json:"messages"`
	Stream   bool            `json:"stream"`
	Options  map[string]any  `json:"options,omitempty"`
}

type ollamaMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// ollamaResponse is the answer, or with streaming, one line of it.
type ollamaResponse struct {
	Model           string        `json:"model"`
	Message         ollamaMessage `json:"message"`
	Done            bool          `json:"done"`
	DoneReason      string        `json:"done_reason"`
	PromptEvalCount int           `json:"prompt_eval_count"`
	EvalCount       int           `json:"eval_count"`
	Error           string        `json:"error"`

	// Where the time went, in nanoseconds, on the final answer or line.
	LoadDuration       int64 `json:"load_duration"`
	PromptEvalDuration int64 `json:"prompt_eval_duration"`
	EvalDuration       int64 `json:"eval_duration"`
}

// toOllama maps an OpenAI request onto /api/chat. Ollama takes the
// conversation as it is; only "developer" needs renaming, and the sampling
// parameters move into options (max_tokens is num_predict).
func toOllama(req *openai.ChatRequest, model string, stream bool) ollamaRequest {
	out := ollamaRequest{Model: model, Stream: stream}
	for _, m := range req.Messages {
		role := m.Role
		if role == "developer" {
			role = "system"
		}
		out.Messages = append(out.Messages, ollamaMessage{Role: role, Content: string(m.Content)})
	}
	opts := map[string]any{}
	if n := req.MaxOutputTokens(); n != nil {
		opts["num_predict"] = *n
	}
	if req.Temperature != nil {
		opts["temperature"] = *req.Temperature
	}
	if len(req.Stop) > 0 {
		opts["stop"] = []string(req.Stop)
	}
	if len(opts) > 0 {
		out.Options = opts
	}
	return out
}

// recordTimings puts Ollama's own account of the time on the main event and
// the backend span. They explain a slow answer: a cold start (the model
// loading into memory), a long prompt, or just a CPU generating tokens.
func recordTimings(ctx context.Context, r *ollamaResponse) {
	ms := func(ns int64) float64 { return float64(ns/1000) / 1000 }
	perSecond := func(n int, ns int64) float64 {
		if ns <= 0 {
			return 0
		}
		return math.Round(float64(n)/(float64(ns)/1e9)*10) / 10
	}
	fields := []struct {
		key string
		val float64
	}{
		{"hmg.ollama.load_ms", ms(r.LoadDuration)},
		{"hmg.ollama.prompt_ms", ms(r.PromptEvalDuration)},
		{"hmg.ollama.generation_ms", ms(r.EvalDuration)},
		{"hmg.ollama.prompt_tokens_per_s", perSecond(r.PromptEvalCount, r.PromptEvalDuration)},
		{"hmg.ollama.generation_tokens_per_s", perSecond(r.EvalCount, r.EvalDuration)},
	}
	span := trace.SpanFromContext(ctx)
	for _, f := range fields {
		wide.Add(ctx, slog.Float64(f.key, f.val))
		span.SetAttributes(attribute.Float64(f.key, f.val))
	}
}

// result maps Ollama's final fields onto a backend-neutral result.
func (r *ollamaResponse) result() *Result {
	reason := "stop"
	if r.DoneReason == "length" {
		reason = "length"
	}
	return &Result{Model: r.Model, FinishReason: reason, InputTokens: r.PromptEvalCount, OutputTokens: r.EvalCount}
}
