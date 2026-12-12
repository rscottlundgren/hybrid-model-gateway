// Package config reads the gateway's settings from environment variables.
//
// Every setting has a default that works on a laptop, so `go run` needs no
// setup. In ECS the task definition sets the variables. Settings are added
// here in the bundle that first uses them, so none sit unused.
package config

import (
	"fmt"
	"log/slog"
	"os"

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
	}

	if v := getenv("HMG_ADDR"); v != "" {
		cfg.Addr = v
	}

	if v := getenv("HMG_BEDROCK_MODEL"); v != "" {
		cfg.BedrockModel = v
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
