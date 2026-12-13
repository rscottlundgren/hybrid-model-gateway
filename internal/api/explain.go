package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"syscall"

	"github.com/rscottlundgren/hybrid-model-gateway/internal/backend"
)

// Every main event says what happened in plain English (issue #8):
//
//   hmg.outcome      one of the outcomes below
//   hmg.explanation  one sentence a person can read without knowing the code
//
// and, when something failed along the way, the cause in a small, closed
// vocabulary (hmg.route.home_cause, hmg.error.cause) instead of the raw
// error text, which stays in the event for whoever needs it.

// Outcomes: what the client experienced, and whether anything went wrong
// on the way.
const (
	OutcomeServed     = "served"      // answered as routed
	OutcomeRerouted   = "rerouted"    // answered by Bedrock because home was known to be down
	OutcomeRecovered  = "recovered"   // something failed during this request, and the client still got an answer
	OutcomeFailed     = "failed"      // the client got a server error
	OutcomeRefused    = "refused"     // the client's request was rejected (key, malformed, unknown model)
	OutcomeClientLeft = "client_left" // the client went away before the answer
)

// Causes: why a backend call failed, in words a person would use.
const (
	CauseTunnelDown      = "home_unreachable"   // no route, or connecting timed out
	CauseOllamaDown      = "home_model_stopped" // the node answered, Ollama didn't
	CauseHomeLost        = "home_lost"          // the breaker opened mid-request: the probe found the node gone
	CauseHomeStalled     = "home_stalled"       // the answer started, then stopped
	CauseHomeSlowStart   = "home_slow_start"    // no first word within the first-token timeout
	CauseBedrockCapacity = "bedrock_capacity"   // throttled: the account's request limit
	CauseBadRequest      = "bad_request"        // the conversation can't be sent as written
	CauseClientLeft      = "client_left"
	CauseBackendError    = "backend_error" // anything else
)

var causeText = map[string]string{
	CauseTunnelDown:      "the home computer couldn't be reached (the tunnel to it is down)",
	CauseOllamaDown:      "the home computer answered, but its model server (Ollama) isn't running",
	CauseHomeLost:        "the home computer stopped answering mid-request, and the health check confirmed it was down",
	CauseHomeStalled:     "the home model started answering, then stopped sending text",
	CauseHomeSlowStart:   "the home model didn't start answering in time",
	CauseBedrockCapacity: "Bedrock refused because this account's request limit was reached",
	CauseBadRequest:      "the conversation couldn't be sent to the model as written",
	CauseClientLeft:      "the client went away",
	CauseBackendError:    "the model's service returned an error",
}

// causeOf maps a backend error onto the vocabulary, from the error's type,
// never its text.
func causeOf(err error) string {
	var netErr net.Error
	switch {
	case err == nil:
		return ""
	case errors.Is(err, errHomeLost):
		return CauseHomeLost
	case errors.Is(err, errHomeStalled):
		return CauseHomeStalled
	case errors.Is(err, errFirstTokenTimeout):
		return CauseHomeSlowStart
	case errors.Is(err, backend.ErrThrottled):
		return CauseBedrockCapacity
	case errors.Is(err, backend.ErrBadConversation):
		return CauseBadRequest
	case errors.Is(err, context.Canceled):
		return CauseClientLeft
	case errors.Is(err, syscall.ECONNREFUSED):
		return CauseOllamaDown
	case errors.Is(err, syscall.EHOSTUNREACH), errors.Is(err, syscall.ENETUNREACH),
		errors.Is(err, os.ErrDeadlineExceeded), errors.As(err, &netErr) && netErr.Timeout():
		return CauseTunnelDown
	default:
		return CauseBackendError
	}
}

// fields is the main event's fields by key, for explain to read.
type fields map[string]slog.Value

func (f fields) str(k string) string {
	v, ok := f[k]
	if !ok {
		return ""
	}
	return v.String()
}

func (f fields) has(k string) bool { _, ok := f[k]; return ok }

// explain works out the outcome and the sentence from the main event's own
// fields, so the explanation can never disagree with the event it's on.
func explain(path string, status int, durationMS float64, f fields) (outcome, sentence string) {
	took := fmt.Sprintf("%.1f s", durationMS/1000)
	backendName := f.str("hmg.backend")
	where := "at home"
	if backendName == "bedrock" {
		where = "by Claude on Bedrock"
	}
	reason := f.str("hmg.route.reason")

	switch {
	case status == StatusClientClosedRequest:
		return OutcomeClientLeft, fmt.Sprintf("The client disconnected after %s, before the answer was ready.", took)

	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		switch f.str("hmg.auth.result") {
		case "missing":
			return OutcomeRefused, "Refused: no API key was sent."
		case "invalid":
			return OutcomeRefused, "Refused: the API key isn't one this gateway issued."
		case "revoked":
			return OutcomeRefused, "Refused: the API key has been revoked."
		}
		return OutcomeRefused, "Refused: the request wasn't authorized."

	case status >= 400 && status < 500:
		if status == http.StatusNotFound && path == "/v1/chat/completions" {
			return OutcomeRefused, "Refused: the request named a model this gateway doesn't have."
		}
		return OutcomeRefused, fmt.Sprintf("Refused: the request was malformed (%d).", status)

	case status >= 500:
		cause := f.str("hmg.error.cause")
		switch {
		case cause == CauseBedrockCapacity:
			return OutcomeFailed, "Failed: " + causeText[cause] + "; the client was told to retry shortly."
		case reason == HomeUnhealthy:
			return OutcomeFailed, "Failed: the home computer is known to be down and the request asked for it by name (hmg-home); hmg-auto would have used Bedrock."
		case cause != "":
			return OutcomeFailed, "Failed: " + causeText[cause] + "."
		}
		return OutcomeFailed, fmt.Sprintf("Failed with %d.", status)
	}

	// Answered.
	if path != "/v1/chat/completions" {
		switch path {
		case "/healthz":
			return OutcomeServed, "Health check (the load balancer asking if the gateway is up)."
		case "/v1/models":
			return OutcomeServed, "Listed the models."
		}
		return OutcomeServed, "Answered."
	}
	tokens := ""
	if f.has("hmg.route.estimated_prompt_tokens") {
		tokens = fmt.Sprintf(" (~%s tokens)", thousands(f["hmg.route.estimated_prompt_tokens"].Int64()))
	}
	switch reason {
	case HomeFailedRetried:
		cause := f.str("hmg.route.home_cause")
		if cause == "" {
			cause = CauseBackendError
		}
		return OutcomeRecovered, fmt.Sprintf("Recovered: %s, so Claude on Bedrock answered instead (%s in all). The client saw no error.", causeText[cause], took)
	case HomeUnhealthy:
		return OutcomeRerouted, fmt.Sprintf("Answered by Claude on Bedrock in %s instead of at home: the home computer is known to be down right now, so the gateway didn't try it.", took)
	case "short_prompt":
		return OutcomeServed, fmt.Sprintf("Answered at home in %s: a short prompt%s, so it stayed free and private.", took, tokens)
	case "long_prompt":
		return OutcomeServed, fmt.Sprintf("Answered by Claude on Bedrock in %s: the prompt%s was too long for the home model.", took, tokens)
	case "requested":
		return OutcomeServed, fmt.Sprintf("Answered %s in %s, as the request asked (%s).", where, took, f.str("gen_ai.request.model"))
	}
	return OutcomeServed, fmt.Sprintf("Answered %s in %s.", where, took)
}

// thousands writes n with comma separators (2485 -> "2,485"), for people.
func thousands(n int64) string {
	s := fmt.Sprint(n)
	for i := len(s) - 3; i > 0 && s[i-1] != '-'; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}
