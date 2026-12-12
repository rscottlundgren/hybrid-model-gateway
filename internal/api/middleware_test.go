package api

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/rscottlundgren/hybrid-model-gateway/internal/logging"
	"github.com/rscottlundgren/hybrid-model-gateway/internal/wide"
)

// serve runs h behind LogRequests and returns the server and the log buffer.
func serve(t *testing.T, h http.Handler) (*httptest.Server, *bytes.Buffer) {
	t.Helper()
	var buf bytes.Buffer
	srv := httptest.NewServer(LogRequests(logging.New(&buf, slog.LevelInfo), h))
	t.Cleanup(srv.Close)
	return srv, &buf
}

// lastEvent decodes the last log line.
func lastEvent(t *testing.T, buf *bytes.Buffer) map[string]any {
	t.Helper()
	lines := bytes.Split(bytes.TrimSpace(buf.Bytes()), []byte("\n"))
	var ev map[string]any
	if err := json.Unmarshal(lines[len(lines)-1], &ev); err != nil {
		t.Fatalf("log line is not JSON: %v\n%s", err, buf.String())
	}
	return ev
}

func get(t *testing.T, url string) {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
}

func TestLogRequestsMainEvent(t *testing.T) {
	srv, buf := serve(t, NewHandler(Deps{}))
	start := time.Now().UTC().Truncate(time.Millisecond)
	get(t, srv.URL+"/v1/models")

	ev := lastEvent(t, buf)
	want := map[string]any{
		"main":                      true,
		"event.name":                "http.server.request",
		"http.request.method":       "GET",
		"url.path":                  "/v1/models",
		"http.route":                "GET /v1/models",
		"http.response.status_code": float64(200),
		"error":                     false,
		"severity_text":             "INFO",
	}
	for k, v := range want {
		if ev[k] != v {
			t.Errorf("%s = %v, want %v", k, ev[k], v)
		}
	}
	if size, _ := ev["http.response.body.size"].(float64); size <= 0 {
		t.Errorf("http.response.body.size = %v, want > 0", ev["http.response.body.size"])
	}
	if _, ok := ev["duration_ms"].(float64); !ok {
		t.Errorf("duration_ms = %v, want a number", ev["duration_ms"])
	}
	// timestamp is the start of the work, so it can't be before we sent it.
	ts, err := time.Parse(time.RFC3339Nano, ev["timestamp"].(string))
	if err != nil || ts.Before(start) {
		t.Errorf("timestamp = %v, want the request's start (at or after %v)", ev["timestamp"], start)
	}
}

func TestLogRequestsServerErrorIsAnError(t *testing.T) {
	srv, buf := serve(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "boom", http.StatusBadGateway)
	}))
	get(t, srv.URL+"/x")

	ev := lastEvent(t, buf)
	if ev["severity_text"] != "ERROR" || ev["error"] != true {
		t.Errorf("severity_text = %v, error = %v; want ERROR, true", ev["severity_text"], ev["error"])
	}
	if ev["http.response.status_code"] != float64(502) {
		t.Errorf("status = %v, want 502", ev["http.response.status_code"])
	}
}

func TestLogRequestsClientErrorIsNotAnError(t *testing.T) {
	srv, buf := serve(t, NewHandler(Deps{}))
	get(t, srv.URL+"/nope")

	ev := lastEvent(t, buf)
	if ev["severity_text"] != "INFO" || ev["error"] != false {
		t.Errorf("404: severity_text = %v, error = %v; want INFO, false", ev["severity_text"], ev["error"])
	}
	if _, ok := ev["http.route"]; ok {
		t.Errorf("unmatched path should have no http.route, got %v", ev["http.route"])
	}
}

func TestLogRequestsDefaultsTo200(t *testing.T) {
	srv, buf := serve(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	get(t, srv.URL+"/")

	if got := lastEvent(t, buf)["http.response.status_code"]; got != float64(200) {
		t.Errorf("status = %v, want 200 when the handler writes nothing", got)
	}
}

// A streamed response must reach the client while the handler is still
// running. If the middleware broke Flush, the first chunk would arrive only
// when the handler returned, and this test would time out.
func TestLogRequestsPassesStreamingThrough(t *testing.T) {
	release := make(chan struct{})
	srv, _ := serve(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: first\n\n"))
		if err := http.NewResponseController(w).Flush(); err != nil {
			t.Errorf("Flush through the middleware: %v", err)
		}
		<-release // hold the response open
		_, _ = w.Write([]byte("data: second\n\n"))
	}))
	defer close(release)

	resp, err := http.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	got := make(chan string, 1)
	go func() {
		line, _ := bufio.NewReader(resp.Body).ReadString('\n')
		got <- line
	}()
	select {
	case line := <-got:
		if line != "data: first\n" {
			t.Errorf("first line = %q, want %q", line, "data: first\n")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("first chunk did not arrive while the handler was still running")
	}
}

// Fields a handler adds through the context land on the main event, after
// the HTTP fields, with the last value for a repeated key.
func TestLogRequestsCarriesHandlerFields(t *testing.T) {
	srv, buf := serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		wide.Add(r.Context(), slog.String("gen_ai.request.model", "hmg-bedrock"), slog.Int("gen_ai.usage.output_tokens", 1))
		wide.Add(r.Context(), slog.Int("gen_ai.usage.output_tokens", 43))
	}))
	get(t, srv.URL+"/")

	ev := lastEvent(t, buf)
	if ev["gen_ai.request.model"] != "hmg-bedrock" || ev["gen_ai.usage.output_tokens"] != float64(43) {
		t.Errorf("handler fields = %v, %v", ev["gen_ai.request.model"], ev["gen_ai.usage.output_tokens"])
	}
	if ev["main"] != true || ev["http.response.status_code"] != float64(200) {
		t.Errorf("HTTP fields missing: %v", ev)
	}
	if n := bytes.Count(buf.Bytes(), []byte(`"gen_ai.usage.output_tokens"`)); n != 1 {
		t.Errorf("gen_ai.usage.output_tokens appears %d times, want once", n)
	}
}
