// Command gateway runs the hybrid model gateway's HTTP server.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"go.opentelemetry.io/otel"

	"github.com/rscottlundgren/hybrid-model-gateway/internal/api"
	"github.com/rscottlundgren/hybrid-model-gateway/internal/backend"
	"github.com/rscottlundgren/hybrid-model-gateway/internal/breaker"
	"github.com/rscottlundgren/hybrid-model-gateway/internal/config"
	"github.com/rscottlundgren/hybrid-model-gateway/internal/keys"
	"github.com/rscottlundgren/hybrid-model-gateway/internal/logging"
	"github.com/rscottlundgren/hybrid-model-gateway/internal/router"
	"github.com/rscottlundgren/hybrid-model-gateway/internal/telemetry"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		// The configured level is unknown, so log at the default.
		logging.Fatal(logging.New(os.Stdout, slog.LevelInfo), "invalid configuration",
			"event.name", "config.load", "error.type", "config", "error.message", err.Error())
	}
	slog.SetDefault(logging.New(os.Stdout, cfg.LogLevel))

	bedrock, err := backend.NewBedrock(context.Background(), cfg.BedrockModel)
	if err != nil {
		logging.Fatal(slog.Default(), "cannot set up Bedrock",
			"event.name", "config.load", "error.message", err.Error())
	}

	// The home model is optional: without HMG_OLLAMA_URL, hmg-home answers
	// 503 and everything else works. (A nil *Ollama in the interface would
	// not be nil, hence the explicit variable.)
	var home backend.Backend
	var homeBreaker *breaker.Breaker
	probeCtx, stopProbe := context.WithCancel(context.Background())
	defer stopProbe()
	if cfg.OllamaURL != "" {
		ollama := backend.NewOllama(cfg.OllamaURL, cfg.OllamaModel)
		home = ollama
		homeBreaker = breaker.New(cfg.HomeBreakerThreshold, cfg.HomeBreakerCoolDown)
		homeBreaker.OnTransition = logBreakerTransition
		go breaker.Probe(probeCtx, homeBreaker, cfg.HomeProbeInterval, 2*time.Second, ollama.Ping)
	}

	handler := api.NewHandler(api.Deps{Bedrock: bedrock, Home: home,
		Route:       router.Rule{MaxHomePromptTokens: cfg.RouteMaxHomePromptTokens},
		HomeBreaker: homeBreaker, HomeFirstTokenTimeout: cfg.HomeFirstTokenTimeout,
		HomeStallTimeout: cfg.HomeStallTimeout})

	// API keys (ADR-0003): checked against DynamoDB when a table is set.
	if cfg.KeysTable != "" {
		awsCfg, err := awsconfig.LoadDefaultConfig(context.Background())
		if err != nil {
			logging.Fatal(slog.Default(), "cannot set up the key store",
				"event.name", "config.load", "error.message", err.Error())
		}
		store := &keys.Dynamo{Client: dynamodb.NewFromConfig(awsCfg), Table: cfg.KeysTable}
		handler = api.RequireKey(keys.NewChecker(store), handler)
	} else {
		slog.Warn("API keys are off: every request is accepted (set HMG_KEYS_TABLE)",
			"event.name", "config.load")
	}

	tp, exporter, err := telemetry.Setup(context.Background())
	if err != nil {
		logging.Fatal(slog.Default(), "cannot set up tracing",
			"event.name", "config.load", "error.message", err.Error())
	}
	otel.SetTracerProvider(tp)

	srv := &http.Server{
		Addr: cfg.Addr,
		// LogRequests is outermost so its main event covers everything;
		// Trace inside it puts the span's IDs on that event; RequireKey
		// inside both, so refused requests are logged and traced too.
		Handler:           api.LogRequests(slog.Default(), api.Trace(tp, handler)),
		ReadHeaderTimeout: 10 * time.Second,
		// Keep idle connections open longer than the ALB's 600-second idle
		// timeout, so the ALB, not the gateway, closes them (ADR-0002).
		IdleTimeout: 620 * time.Second,
		// No WriteTimeout: a streamed answer from the CPU-only home model
		// can run for minutes.
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	go func() {
		slog.Info("listening", "event.name", "process.start", "server.address", srv.Addr,
			"hmg.bedrock.model", cfg.BedrockModel, "cloud.region", bedrock.Region(),
			"otel.traces.exporter", exporter,
			"hmg.home.configured", cfg.OllamaURL != "", "hmg.ollama.url", cfg.OllamaURL,
			"hmg.ollama.model", cfg.OllamaModel,
			"hmg.route.max_home_prompt_tokens", cfg.RouteMaxHomePromptTokens,
			"hmg.auth.enabled", cfg.KeysTable != "")
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logging.Fatal(slog.Default(), "server failed",
				"event.name", "process.start", "error.message", err.Error())
		}
	}()

	<-ctx.Done()
	slog.Info("shutting down", "event.name", "process.shutdown")

	// ECS sends SIGTERM and waits 30 seconds before SIGKILL; finish what we
	// can inside that window.
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		slog.Error("shutdown incomplete", "event.name", "process.shutdown", "error.message", err.Error())
	}
	// Flush spans still waiting in the batch, inside the same window.
	if err := tp.Shutdown(shutdownCtx); err != nil {
		slog.Error("trace flush incomplete", "event.name", "process.shutdown", "error.message", err.Error())
	}
}

// logBreakerTransition logs each change of the home breaker's state. Opening
// is a warning: the home node is unreachable and traffic is going to
// Bedrock. The P4 alarm on time spent open reads these events.
func logBreakerTransition(t breaker.Transition) {
	level := slog.LevelInfo
	if t.To == breaker.Open {
		level = slog.LevelWarn
	}
	slog.Log(context.Background(), level, "home breaker "+t.To.String(),
		"event.name", "hmg.breaker.transition", "hmg.breaker.name", "home",
		"hmg.breaker.from", t.From.String(), "hmg.breaker.to", t.To.String(),
		"hmg.breaker.reason", t.Reason, "hmg.breaker.failures", t.Failures)
}
