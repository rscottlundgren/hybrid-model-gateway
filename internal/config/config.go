// Package config reads the gateway's settings from environment variables.
//
// Every setting has a default that works on a laptop, so `go run` needs no
// setup. In ECS the task definition sets the variables. Settings are added
// here in the bundle that first uses them, so none sit unused.
package config

import (
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/rscottlundgren/hybrid-model-gateway/internal/logging"
)

// Config is the gateway's runtime configuration.
type Config struct {
	// Addr is the address the HTTP server listens on (HMG_ADDR).
	Addr string
	// LogLevel is the minimum level written to the log (HMG_LOG_LEVEL):
	// trace, debug, info, warn, error or fatal.
	LogLevel slog.Level
	// BedrockModel is the Bedrock model or inference profile behind
	// hmg-bedrock (HMG_BEDROCK_MODEL). The default is Claude Haiku 4.5,
	// the newest Claude model the project's AWS account can call.
	BedrockModel string
	// OllamaURL is the base URL of the home node's Ollama server
	// (HMG_OLLAMA_URL), for example http://localhost:11434 through an SSH
	// tunnel, or the node's WireGuard address in AWS. Empty means the home
	// model is not configured, and hmg-home answers 503.
	OllamaURL string
	// RouteMaxHomePromptTokens is the largest estimated prompt hmg-auto
	// sends home (HMG_ROUTE_MAX_HOME_PROMPT_TOKENS); longer ones go to
	// Bedrock. The default leaves room for an answer in the home model's
	// 4,096-token context window.
	RouteMaxHomePromptTokens int
	// The home node's circuit breaker (ADR-0004): it opens after
	// HomeBreakerThreshold failures in a row (HMG_HOME_BREAKER_THRESHOLD),
	// stays open for HomeBreakerCoolDown (HMG_HOME_BREAKER_COOLDOWN), and
	// is fed by a probe every HomeProbeInterval (HMG_HOME_PROBE_INTERVAL).
	HomeBreakerThreshold int
	HomeBreakerCoolDown  time.Duration
	HomeProbeInterval    time.Duration
	// HomeFirstTokenTimeout is how long a streamed home answer may take to
	// start (HMG_HOME_FIRST_TOKEN_TIMEOUT) before it counts as failed. A
	// prompt near the routing limit takes about a minute just to read on
	// the home CPU, hence the generous default.
	HomeFirstTokenTimeout time.Duration
	// HomeStallTimeout is how long a home answer may go without sending
	// text once it has started (HMG_HOME_STALL_TIMEOUT) before it counts
	// as failed: a tunnel that dies mid-answer drops packets silently, so
	// only a deadline notices.
	HomeStallTimeout time.Duration
	// KeysTable is the DynamoDB table of API-key hashes (HMG_KEYS_TABLE).
	// Empty turns key checks off, for running on a laptop; the gateway
	// warns at startup when it does.
	KeysTable string
	// OllamaModel is the Ollama model behind hmg-home (HMG_OLLAMA_MODEL).
	// The default is Qwen3-Coder 30B: a mixture of experts that uses about
	// 3B parameters per token, so on the home node's CPU it writes about
	// twice as fast as the dense 7B coder (13 vs 6 tokens a second).
	OllamaModel string
}

// Load reads the configuration from the environment. It returns an error
// naming the variable when a value is invalid, so a bad deploy fails at
// startup instead of misbehaving later.
func Load() (Config, error) {
	return load(os.Getenv)
}

// load takes the lookup function as a parameter so tests can supply their
// own environment without touching the process's.
func load(getenv func(string) string) (Config, error) {
	cfg := Config{
		Addr:         ":8080",
		LogLevel:     slog.LevelInfo,
		BedrockModel: "us.anthropic.claude-haiku-4-5-20251001-v1:0",
		OllamaModel:  "qwen3-coder:30b",

		RouteMaxHomePromptTokens: 2000,

		HomeBreakerThreshold: 3,
		HomeBreakerCoolDown:  15 * time.Second,
		HomeProbeInterval:    5 * time.Second,

		HomeFirstTokenTimeout: 90 * time.Second,
		HomeStallTimeout:      30 * time.Second,
	}

	if v := getenv("HMG_ADDR"); v != "" {
		cfg.Addr = v
	}

	if v := getenv("HMG_BEDROCK_MODEL"); v != "" {
		cfg.BedrockModel = v
	}

	if v := getenv("HMG_OLLAMA_URL"); v != "" {
		u, err := url.Parse(v)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return Config{}, fmt.Errorf("HMG_OLLAMA_URL=%q: want an http or https URL such as http://localhost:11434", v)
		}
		cfg.OllamaURL = strings.TrimRight(v, "/")
	}

	cfg.KeysTable = getenv("HMG_KEYS_TABLE")

	if v := getenv("HMG_OLLAMA_MODEL"); v != "" {
		cfg.OllamaModel = v
	}

	if v := getenv("HMG_ROUTE_MAX_HOME_PROMPT_TOKENS"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return Config{}, fmt.Errorf("HMG_ROUTE_MAX_HOME_PROMPT_TOKENS=%q: want a whole number of tokens, 0 or more", v)
		}
		cfg.RouteMaxHomePromptTokens = n
	}

	if v := getenv("HMG_HOME_BREAKER_THRESHOLD"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return Config{}, fmt.Errorf("HMG_HOME_BREAKER_THRESHOLD=%q: want a whole number, 1 or more", v)
		}
		cfg.HomeBreakerThreshold = n
	}

	for _, d := range []struct {
		name string
		to   *time.Duration
	}{
		{"HMG_HOME_BREAKER_COOLDOWN", &cfg.HomeBreakerCoolDown},
		{"HMG_HOME_PROBE_INTERVAL", &cfg.HomeProbeInterval},
		{"HMG_HOME_FIRST_TOKEN_TIMEOUT", &cfg.HomeFirstTokenTimeout},
		{"HMG_HOME_STALL_TIMEOUT", &cfg.HomeStallTimeout},
	} {
		if v := getenv(d.name); v != "" {
			dur, err := time.ParseDuration(v)
			if err != nil || dur <= 0 {
				return Config{}, fmt.Errorf("%s=%q: want a positive duration such as 15s", d.name, v)
			}
			*d.to = dur
		}
	}

	if v := getenv("HMG_LOG_LEVEL"); v != "" {
		lvl, err := logging.ParseLevel(v)
		if err != nil {
			return Config{}, fmt.Errorf("HMG_LOG_LEVEL=%q: want trace, debug, info, warn, error or fatal", v)
		}
		cfg.LogLevel = lvl
	}

	return cfg, nil
}
