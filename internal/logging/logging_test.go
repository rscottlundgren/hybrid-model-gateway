package logging

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"regexp"
	"testing"
)

func TestParseLevel(t *testing.T) {
	cases := map[string]slog.Level{
		"trace": LevelTrace,
		"DEBUG": slog.LevelDebug,
		"info":  slog.LevelInfo,
		"Warn":  slog.LevelWarn,
		"error": slog.LevelError,
		"FATAL": LevelFatal,
	}
	for in, want := range cases {
		got, err := ParseLevel(in)
		if err != nil {
			t.Errorf("ParseLevel(%q): %v", in, err)
			continue
		}
		if got != want {
			t.Errorf("ParseLevel(%q) = %v, want %v", in, got, want)
		}
	}
	if _, err := ParseLevel("loud"); err == nil {
		t.Error(`ParseLevel("loud"): want an error`)
	}
}

func TestRecordShape(t *testing.T) {
	cases := []struct {
		level  slog.Level
		text   string
		number float64 // JSON numbers decode as float64
	}{
		{LevelTrace, "TRACE", 1},
		{slog.LevelDebug, "DEBUG", 5},
		{slog.LevelInfo, "INFO", 9},
		{slog.LevelWarn, "WARN", 13},
		{slog.LevelError, "ERROR", 17},
		{LevelFatal, "FATAL", 21},
	}
	for _, c := range cases {
		var buf bytes.Buffer
		New(&buf, LevelTrace).Log(t.Context(), c.level, "hello", "event.name", "test.event")

		var rec map[string]any
		if err := json.Unmarshal(buf.Bytes(), &rec); err != nil {
			t.Fatalf("%s: not one JSON object: %v\n%s", c.text, err, buf.String())
		}
		if rec["severity_text"] != c.text {
			t.Errorf("severity_text = %v, want %s", rec["severity_text"], c.text)
		}
		if rec["severity_number"] != c.number {
			t.Errorf("%s: severity_number = %v, want %v", c.text, rec["severity_number"], c.number)
		}
		if rec["message"] != "hello" {
			t.Errorf("%s: message = %v, want hello", c.text, rec["message"])
		}
		if rec["event.name"] != "test.event" {
			t.Errorf("%s: event.name = %v, want a flat dotted key", c.text, rec["event.name"])
		}
		ts, _ := rec["timestamp"].(string)
		if !regexp.MustCompile(`^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d\.\d{3}Z$`).MatchString(ts) {
			t.Errorf("%s: timestamp = %q, want RFC 3339 UTC with milliseconds", c.text, ts)
		}
		for _, old := range []string{"time", "level", "msg"} {
			if _, ok := rec[old]; ok {
				t.Errorf("%s: slog's default key %q should have been renamed", c.text, old)
			}
		}
	}
}

func TestMinimumLevel(t *testing.T) {
	var buf bytes.Buffer
	l := New(&buf, slog.LevelInfo)
	l.Debug("hidden")
	if buf.Len() != 0 {
		t.Errorf("DEBUG written at minimum INFO: %s", buf.String())
	}
}
