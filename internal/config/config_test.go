package config

import (
	"log/slog"
	"strings"
	"testing"
)

// env returns a lookup function over a fixed set of variables.
func env(vars map[string]string) func(string) string {
	return func(k string) string { return vars[k] }
}

func TestLoadDefaults(t *testing.T) {
	cfg, err := load(env(nil))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Addr != ":8080" {
		t.Errorf("Addr = %q, want %q", cfg.Addr, ":8080")
	}
	if cfg.LogLevel != slog.LevelInfo {
		t.Errorf("LogLevel = %v, want %v", cfg.LogLevel, slog.LevelInfo)
	}
}

func TestLoadOverrides(t *testing.T) {
	cfg, err := load(env(map[string]string{
		"HMG_ADDR":      ":9090",
		"HMG_LOG_LEVEL": "DEBUG",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Addr != ":9090" {
		t.Errorf("Addr = %q, want %q", cfg.Addr, ":9090")
	}
	if cfg.LogLevel != slog.LevelDebug {
		t.Errorf("LogLevel = %v, want %v", cfg.LogLevel, slog.LevelDebug)
	}
}

func TestLoadRejectsBadLogLevel(t *testing.T) {
	_, err := load(env(map[string]string{"HMG_LOG_LEVEL": "loud"}))
	if err == nil {
		t.Fatal("want an error for HMG_LOG_LEVEL=loud, got nil")
	}
	if !strings.Contains(err.Error(), "HMG_LOG_LEVEL") {
		t.Errorf("error %q should name the variable", err)
	}
}
