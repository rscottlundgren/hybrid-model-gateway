package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/otel/attribute"

	"go.opentelemetry.io/otel/trace"

	"github.com/rscottlundgren/hybrid-model-gateway/internal/backend"
	"github.com/rscottlundgren/hybrid-model-gateway/internal/breaker"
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
	if req.ToolsOffered() {
		// Answered in text, as tool_choice "auto" allows; noted on the event
		// so tool-heavy clients show up in the logs.
		wide.Add(r.Context(), slog.Bool("hmg.request.tools_ignored", true))
	}
	requestFields(r.Context(), &req)

	// hmg-auto lets the gateway choose; the other two name a backend. Either
	// way the main event says where the request went and why.
	var be backend.Backend
	reason := "requested"
	_, routeSpan := step(r.Context(), "routing decision")
	defer routeSpan.End() // ending again below is a no-op; this covers the early returns
	switch req.Model {
	case "hmg-auto":
		dec := d.Route.Pick(&req, d.Home, d.Bedrock)
		be, reason = dec.Backend, dec.Reason
		wide.Add(r.Context(), slog.Int("hmg.route.estimated_prompt_tokens", dec.PromptTokens))
		// The rule chose home, but the breaker says home is down: Bedrock
		// takes it, if there is a Bedrock.
		if be != nil && be == d.Home && d.Bedrock != nil && !d.homeAllowed(r) {
			be, reason = d.Bedrock, HomeUnhealthy
		}
	case "hmg-bedrock":
		be = d.Bedrock
	case "hmg-home":
		be = d.Home
		// Asked for home by name: no silent fallback, but no waiting on a
		// node that's known to be down either.
		if be != nil && !d.homeAllowed(r) {
			w.Header().Set("Retry-After", fmt.Sprint(int(d.HomeBreaker.CoolDown.Seconds())))
			openai.WriteError(w, http.StatusServiceUnavailable, openai.ErrServer,
				"the home node is unavailable right now; hmg-auto would use Bedrock instead")
			wide.Add(r.Context(), slog.String("hmg.route.reason", HomeUnhealthy))
			return
		}
	default:
		openai.WriteError(w, http.StatusNotFound, openai.ErrInvalidRequest,
			"model "+req.Model+" does not exist; GET /v1/models lists the models")
		return
	}
	wide.Add(r.Context(), slog.String("hmg.route.reason", reason))
	routeSpan.SetAttributes(attribute.String("hmg.route.reason", reason))
	if be != nil {
		routeSpan.SetAttributes(attribute.String("hmg.backend", be.Name()))
	}
	routeSpan.End()
	if be == nil {
		openai.WriteError(w, http.StatusServiceUnavailable, openai.ErrServer, req.Model+" is not configured")
		return
	}
	backendFields(r.Context(), be)
	w.Header().Set("X-HMG-Route", reason)

	// If hmg-auto sent this home and home fails before the client has seen
	// any text, Bedrock gets one try (ADR-0004).
	var fallback backend.Backend
	if req.Model == "hmg-auto" && be == d.Home && d.Bedrock != nil {
		fallback = d.Bedrock
	}

	if req.Stream {
		st, ok := be.(backend.Streamer)
		if !ok {
			openai.WriteError(w, http.StatusBadRequest, openai.ErrInvalidRequest, req.Model+" does not support streaming")
			return
		}
		var fb backend.Streamer
		if f, ok := fallback.(backend.Streamer); ok {
			fb = f
		}
		d.streamChat(w, r, &req, st, fb)
		return
	}

	res, err := d.chatOnce(r, be, &req)
	if err != nil && fallback != nil && retriable(r, err) {
		markRetry(w, r, fallback, err)
		be = fallback
		res, err = d.chatOnce(r, be, &req)
	}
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
	if errors.Is(err, backend.ErrThrottled) {
		// At capacity, not broken: 503 with Retry-After tells OpenAI clients
		// to wait and try again. It still counts against the SLO: it's the
		// gateway's capacity that fell short.
		w.Header().Set("Retry-After", strconv.Itoa(int(ThrottledRetryAfter/time.Second)))
		openai.WriteError(w, http.StatusServiceUnavailable, openai.ErrServer,
			be.Name()+" is at capacity; retry in "+ThrottledRetryAfter.String())
		return
	}
	openai.WriteError(w, http.StatusBadGateway, openai.ErrServer, be.Name()+" backend failed")
}

// ThrottledRetryAfter is how long a throttled client is told to wait.
// Bedrock's per-minute quotas refill continuously, so a few seconds is
// usually enough.
const ThrottledRetryAfter = 10 * time.Second

// logBackendError puts the failure on the request's main event, where the
// SLO's errors are counted and investigated, and logs the full detail.
func logBackendError(r *http.Request, be backend.Backend, err error) {
	msg := err.Error()
	if len(msg) > 500 {
		msg = msg[:500]
	}
	wide.Add(r.Context(), slog.String("error.type", errorType(err)), slog.String("error.message", msg),
		slog.String("hmg.error.cause", causeOf(err)))
	slog.ErrorContext(r.Context(), "backend failed",
		"event.name", "gen_ai.backend.error", "gen_ai.backend", be.Name(), "error.message", err.Error())
}

// streamChat answers with server-sent events. The stream is started only
// when the first piece of text arrives, so a failure before that (a bad
// conversation, access denied, throttling) still gets a proper HTTP status.
// After the stream starts, a failure becomes an error event.
func (d Deps) streamChat(w http.ResponseWriter, r *http.Request, req *openai.ChatRequest, be, fallback backend.Streamer) {
	began := time.Now()
	id, created := "chatcmpl-"+randomID(), began.Unix()
	chunk := func(c openai.ChunkChoice) openai.ChatChunk {
		return openai.ChatChunk{ID: id, Object: "chat.completion.chunk", Created: created,
			Model: req.Model, Choices: []openai.ChunkChoice{c}}
	}

	var stream *openai.Stream
	var res *backend.Result
	var err error
	// From the first word sent to the client until the stream ends.
	var streamSpan trace.Span
	defer func() {
		if streamSpan != nil {
			streamSpan.End()
		}
	}()
	for {
		// Headers go out with the first event, so the model must be known
		// before the answer is; backends that know it up front say so.
		model := backendModel(be)
		ctx, span := startBackendSpan(r.Context(), be, req)
		ctx, tick, done := d.homeWatchdog(ctx, be)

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
			_, streamSpan = step(r.Context(), "stream answer to client", attribute.String("hmg.backend", be.Name()))
			stream = openai.StartStream(w)
			return stream.Send(chunk(openai.ChunkChoice{Delta: openai.Delta{Role: "assistant"}}))
		}

		res, err = be.ChatStream(ctx, req, func(text string) error {
			tick()
			if err := start(); err != nil {
				return err
			}
			return stream.Send(chunk(openai.ChunkChoice{Delta: openai.Delta{Content: text}}))
		})
		err = done(err)
		endBackendSpan(span, res, err)
		d.homeOutcome(r, be, err)

		// Nothing has reached the client yet, so the fallback can still
		// answer as if it had been asked first.
		if err != nil && stream == nil && fallback != nil && retriable(r, err) {
			markRetry(w, r, fallback, err)
			be, fallback = fallback, nil
			continue
		}
		break
	}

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
	if stream == nil {
		w.Header().Set("X-HMG-Backend", be.Name())
		if m := backendModel(be); m != "" {
			w.Header().Set("X-HMG-Backend-Model", m)
		}
		stream = openai.StartStream(w)
		if err := stream.Send(chunk(openai.ChunkChoice{Delta: openai.Delta{Role: "assistant"}})); err != nil {
			return
		}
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

// Route reasons set by the breaker and the retry.
const (
	// HomeUnhealthy: the breaker kept the request away from the home node.
	HomeUnhealthy = "home_unhealthy"
	// HomeFailedRetried: the home node failed before any text reached the
	// client, and Bedrock answered instead.
	HomeFailedRetried = "home_failed_retried"
)

// errFirstTokenTimeout is how a home stream that never started is reported.
var errFirstTokenTimeout = errors.New("no text from the home model within the first-token timeout")

// chatOnce makes one non-streamed call: span, call, breaker outcome. A home
// call is streamed from Ollama all the same, and the text gathered here, so
// the watchdog sees it progress: a tunnel that dies mid-call drops packets
// without an error, and only a deadline (or the breaker opening) notices.
// Nothing has reached the client yet, so a failure can still be retried.
func (d Deps) chatOnce(r *http.Request, be backend.Backend, req *openai.ChatRequest) (*backend.Result, error) {
	ctx, span := startBackendSpan(r.Context(), be, req)
	var res *backend.Result
	var err error
	if st, ok := be.(backend.Streamer); ok && be == d.Home {
		wctx, tick, done := d.homeWatchdog(ctx, be)
		var text strings.Builder
		res, err = st.ChatStream(wctx, req, func(s string) error {
			tick()
			text.WriteString(s)
			return nil
		})
		if err = done(err); err == nil {
			res.Text = text.String()
		}
	} else {
		res, err = be.Chat(ctx, req)
	}
	endBackendSpan(span, res, err)
	d.homeOutcome(r, be, err)
	return res, err
}

// retriable reports whether a failed call may be tried again elsewhere: not
// if the client has gone, and not if the request itself was at fault.
func retriable(r *http.Request, err error) bool {
	return r.Context().Err() == nil && !errors.Is(err, backend.ErrBadConversation)
}

// markRetry records that the home call failed and the fallback answers.
func markRetry(w http.ResponseWriter, r *http.Request, fallback backend.Backend, err error) {
	w.Header().Set("X-HMG-Route", HomeFailedRetried)
	wide.Add(r.Context(),
		slog.String("hmg.route.reason", HomeFailedRetried),
		slog.String("hmg.route.home_error", err.Error()),
		slog.String("hmg.route.home_cause", causeOf(err)))
	backendFields(r.Context(), fallback)
}

// Why a home call was abandoned by the gateway rather than failed by Ollama.
var (
	errHomeStalled = errors.New("the home model stopped sending text within the stall timeout")
	errHomeLost    = errors.New("the home breaker opened while the call was waiting")
)

// homeWatchdog guards a call to the home node, which can die silently (a
// dead tunnel drops packets without an error). The call is abandoned if
// the first text takes longer than HomeFirstTokenTimeout, if text then
// stops for longer than HomeStallTimeout, or if the home breaker opens
// meanwhile (the probe has decided the node is down). It returns the
// context to call with, a function to call on each piece of text, and one
// to call when the call ends, which names the reason for an abandoned call
// and frees the timer.
func (d Deps) homeWatchdog(ctx context.Context, be backend.Backend) (context.Context, func(), func(error) error) {
	if be != d.Home {
		return ctx, func() {}, func(err error) error { return err }
	}
	ctx, cancel := context.WithCancelCause(ctx)
	var started atomic.Bool
	var timer *time.Timer
	if d.HomeFirstTokenTimeout > 0 {
		timer = time.AfterFunc(d.HomeFirstTokenTimeout, func() {
			if started.Load() {
				cancel(errHomeStalled)
			} else {
				cancel(errFirstTokenTimeout)
			}
		})
	}
	if d.HomeBreaker != nil {
		lost := d.HomeBreaker.Opened()
		go func() {
			select {
			case <-lost:
				cancel(errHomeLost)
			case <-ctx.Done():
			}
		}()
	}
	tick := func() {
		started.Store(true)
		if timer == nil {
			return
		}
		if d.HomeStallTimeout > 0 {
			timer.Reset(d.HomeStallTimeout)
		} else {
			timer.Stop()
		}
	}
	done := func(err error) error {
		if timer != nil {
			timer.Stop()
		}
		if err != nil {
			if c := context.Cause(ctx); errors.Is(c, errFirstTokenTimeout) || errors.Is(c, errHomeStalled) || errors.Is(c, errHomeLost) {
				err = c
			}
		}
		cancel(nil)
		return err
	}
	return ctx, tick, done
}

// homeAllowed asks the home breaker whether a request may go home, and
// records its state on the main event. Without a breaker, it may.
func (d Deps) homeAllowed(r *http.Request) bool {
	if d.HomeBreaker == nil {
		return true
	}
	// Only a closed breaker sends user requests home. The half-open trial
	// is the probe's job: a user request as the trial would wait out the
	// connect timeout whenever the node is still down.
	state := d.HomeBreaker.State()
	wide.Add(r.Context(), slog.String("hmg.breaker.state", state.String()))
	return state == breaker.Closed
}

// homeOutcome tells the home breaker how a call to the home node went.
// Failures that say nothing about the node's health, a client that went
// away or a conversation the backend rightly refused, count as neither.
func (d Deps) homeOutcome(r *http.Request, be backend.Backend, err error) {
	if d.HomeBreaker == nil || be != d.Home {
		return
	}
	switch {
	case err == nil:
		d.HomeBreaker.Success("request ok")
	case r.Context().Err() != nil, errors.Is(err, backend.ErrBadConversation):
		d.HomeBreaker.Release()
	default:
		d.HomeBreaker.Failure("request: " + err.Error())
	}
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
