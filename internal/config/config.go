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
	"strings"
)

// Config is the gateway's runtime configuration.
type Config struct {
	// Addr is the address the HTTP server listens on (HMG_ADDR).
	Addr string
	// LogLevel is the minimum level written to the log (HMG_LOG_LEVEL):
	// debug, info, warn or error.
	LogLevel slog.Level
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
		Addr:     ":8080",
		LogLevel: slog.LevelInfo,
	}

	if v := getenv("HMG_ADDR"); v != "" {
		cfg.Addr = v
	}

	if v := getenv("HMG_LOG_LEVEL"); v != "" {
		var lvl slog.Level
		if err := lvl.UnmarshalText([]byte(strings.ToLower(v))); err != nil {
			return Config{}, fmt.Errorf("HMG_LOG_LEVEL=%q: want debug, info, warn or error", v)
		}
		cfg.LogLevel = lvl
	}

	return cfg, nil
}
