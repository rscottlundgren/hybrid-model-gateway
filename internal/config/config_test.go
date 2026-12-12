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

func TestLoadOllama(t *testing.T) {
	cfg, err := load(env(nil))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.OllamaURL != "" || cfg.OllamaModel != "qwen3-coder:30b" {
		t.Errorf("defaults: OllamaURL = %q, OllamaModel = %q; want unset and qwen3-coder:30b", cfg.OllamaURL, cfg.OllamaModel)
	}

	cfg, err = load(env(map[string]string{
		"HMG_OLLAMA_URL":   "http://10.8.0.2:11434/",
		"HMG_OLLAMA_MODEL": "qwen2.5-coder:7b",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.OllamaURL != "http://10.8.0.2:11434" || cfg.OllamaModel != "qwen2.5-coder:7b" {
		t.Errorf("OllamaURL = %q, OllamaModel = %q", cfg.OllamaURL, cfg.OllamaModel)
	}
}

func TestLoadRejectsBadOllamaURL(t *testing.T) {
	for _, v := range []string{"localhost:11434", "ftp://host", "http://", "::"} {
		_, err := load(env(map[string]string{"HMG_OLLAMA_URL": v}))
		if err == nil || !strings.Contains(err.Error(), "HMG_OLLAMA_URL") {
			t.Errorf("HMG_OLLAMA_URL=%q: err = %v, want one naming the variable", v, err)
		}
	}
}

func TestLoadRouteThreshold(t *testing.T) {
	cfg, err := load(env(nil))
	if err != nil || cfg.RouteMaxHomePromptTokens != 2000 {
		t.Errorf("default = %d, err %v; want 2000", cfg.RouteMaxHomePromptTokens, err)
	}
	cfg, err = load(env(map[string]string{"HMG_ROUTE_MAX_HOME_PROMPT_TOKENS": "0"}))
	if err != nil || cfg.RouteMaxHomePromptTokens != 0 {
		t.Errorf("0 (send everything to Bedrock) = %d, err %v", cfg.RouteMaxHomePromptTokens, err)
	}
	for _, v := range []string{"lots", "-1", "1.5"} {
		if _, err := load(env(map[string]string{"HMG_ROUTE_MAX_HOME_PROMPT_TOKENS": v})); err == nil ||
			!strings.Contains(err.Error(), "HMG_ROUTE_MAX_HOME_PROMPT_TOKENS") {
			t.Errorf("%q: err = %v, want one naming the variable", v, err)
		}
	}
}
