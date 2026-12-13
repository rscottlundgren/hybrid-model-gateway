package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/rscottlundgren/hybrid-model-gateway/internal/backend"
	"github.com/rscottlundgren/hybrid-model-gateway/internal/breaker"
	"github.com/rscottlundgren/hybrid-model-gateway/internal/router"
)

// dialErr builds the error net/http returns when connecting fails.
func dialErr(errno syscall.Errno) error {
	return fmt.Errorf("ollama chat: %w", &net.OpError{Op: "dial", Net: "tcp", Err: os.NewSyscallError("connect", errno)})
}

func TestCauseOfUsesTheErrorsType(t *testing.T) {
	for name, tc := range map[string]struct {
		err  error
		want string
	}{
		"no route":        {dialErr(syscall.EHOSTUNREACH), CauseTunnelDown},
		"refused":         {dialErr(syscall.ECONNREFUSED), CauseOllamaDown},
		"dial timeout":    {fmt.Errorf("x: %w", os.ErrDeadlineExceeded), CauseTunnelDown},
		"breaker opened":  {errHomeLost, CauseHomeLost},
		"stalled":         {errHomeStalled, CauseHomeStalled},
		"slow start":      {errFirstTokenTimeout, CauseHomeSlowStart},
		"throttled":       {fmt.Errorf("bedrock converse: %w: 429", backend.ErrThrottled), CauseBedrockCapacity},
		"bad turn":        {fmt.Errorf("%w: role", backend.ErrBadConversation), CauseBadRequest},
		"client canceled": {context.Canceled, CauseClientLeft},
		"anything else":   {errors.New("access denied"), CauseBackendError},
	} {
		if got := causeOf(tc.err); got != tc.want {
			t.Errorf("%s: cause = %q, want %q", name, got, tc.want)
		}
		if tc.want != "" && causeText[tc.want] == "" {
			t.Errorf("%s: cause %q has no plain-English text", name, tc.want)
		}
	}
}

func TestExplainOutcomes(t *testing.T) {
	str := slog.StringValue
	for name, tc := range map[string]struct {
		path    string
		status  int
		f       fields
		outcome string
		says    string
	}{
		"home":       {"/v1/chat/completions", 200, fields{"hmg.route.reason": str("short_prompt"), "hmg.backend": str("home"), "hmg.route.estimated_prompt_tokens": slog.Int64Value(38)}, OutcomeServed, "Answered at home in 0.9 s: a short prompt (~38 tokens)"},
		"long":       {"/v1/chat/completions", 200, fields{"hmg.route.reason": str("long_prompt"), "hmg.backend": str("bedrock")}, OutcomeServed, "too long for the home model"},
		"rerouted":   {"/v1/chat/completions", 200, fields{"hmg.route.reason": str(HomeUnhealthy), "hmg.backend": str("bedrock")}, OutcomeRerouted, "known to be down"},
		"recovered":  {"/v1/chat/completions", 200, fields{"hmg.route.reason": str(HomeFailedRetried), "hmg.route.home_cause": str(CauseHomeLost), "hmg.backend": str("bedrock")}, OutcomeRecovered, "stopped answering mid-request"},
		"throttled":  {"/v1/chat/completions", 503, fields{"hmg.error.cause": str(CauseBedrockCapacity), "hmg.backend": str("bedrock")}, OutcomeFailed, "request limit was reached"},
		"named home": {"/v1/chat/completions", 503, fields{"hmg.route.reason": str(HomeUnhealthy)}, OutcomeFailed, "asked for it by name"},
		"no key":     {"/", 401, fields{"hmg.auth.result": str("missing")}, OutcomeRefused, "no API key"},
		"revoked":    {"/v1/models", 401, fields{"hmg.auth.result": str("revoked")}, OutcomeRefused, "revoked"},
		"left":       {"/v1/chat/completions", StatusClientClosedRequest, fields{}, OutcomeClientLeft, "disconnected after 0.9 s"},
		"health":     {"/healthz", 200, fields{}, OutcomeServed, "Health check"},
	} {
		outcome, sentence := explain(tc.path, tc.status, 900, tc.f)
		if outcome != tc.outcome || !strings.Contains(sentence, tc.says) {
			t.Errorf("%s: (%q, %q), want outcome %q saying %q", name, outcome, sentence, tc.outcome, tc.says)
		}
	}
}

// End to end: a home call rescued when the breaker opens is logged as
// recovered, with its cause, and the sentence says the client saw nothing.
func TestMainEventExplainsARecovery(t *testing.T) {
	b := breaker.New(1, time.Hour)
	bedrock := &providerFake{fakeStreamer{res: &backend.Result{Text: "ok", FinishReason: "stop"}}}
	d := Deps{Home: &hangingHome{}, Bedrock: bedrock, HomeBreaker: b,
		Route: router.Rule{MaxHomePromptTokens: 2000}, HomeFirstTokenTimeout: time.Hour}
	time.AfterFunc(20*time.Millisecond, func() { b.Failure("probe: no route to host") })
	ev := postLogged(t, d, `{"model":"hmg-auto",`+shortUser+`}`)
	checkFields(t, ev, map[string]any{"hmg.outcome": OutcomeRecovered, "hmg.route.home_cause": CauseHomeLost})
	if s, _ := ev["hmg.explanation"].(string); !strings.Contains(s, "The client saw no error") {
		t.Errorf("explanation = %q", s)
	}
}

func TestThousands(t *testing.T) {
	for n, want := range map[int64]string{8: "8", 999: "999", 2485: "2,485", 1234567: "1,234,567", -2485: "-2,485"} {
		if got := thousands(n); got != want {
			t.Errorf("thousands(%d) = %q, want %q", n, got, want)
		}
	}
}
