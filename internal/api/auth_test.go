package api

import (
	"bytes"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rscottlundgren/hybrid-model-gateway/internal/keys"
	"github.com/rscottlundgren/hybrid-model-gateway/internal/logging"
)

// authed runs a request through LogRequests and RequireKey, as main.go wires
// them, and returns the response and the main event.
func authed(t *testing.T, store keys.Store, path, header string) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	var buf bytes.Buffer
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("through")) })
	h := LogRequests(logging.New(&buf, slog.LevelInfo), RequireKey(keys.NewChecker(store), ok))
	req := httptest.NewRequest(http.MethodGet, path, nil)
	if header != "" {
		req.Header.Set("Authorization", header)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec, lastEvent(t, &buf)
}

func TestRequireKey(t *testing.T) {
	store := keys.NewMemStore()
	good, r := keys.New("rscott", time.Now())
	_ = store.Put(t.Context(), r)
	revoked, r2 := keys.New("old laptop", time.Now())
	r2.Disabled = true
	_ = store.Put(t.Context(), r2)
	unknown, _ := keys.New("nobody", time.Now())

	cases := []struct {
		name, header string
		status       int
		result       string
	}{
		{"valid", "Bearer " + good, 200, "ok"},
		{"scheme is case-insensitive", "bearer " + good, 200, "ok"},
		{"missing", "", 401, "missing"},
		{"not bearer", "Basic " + good, 401, "missing"},
		{"someone else's key", "Bearer sk-proj-abc123", 401, "invalid"},
		{"unknown", "Bearer " + unknown, 401, "invalid"},
		{"revoked", "Bearer " + revoked, 401, "revoked"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rec, ev := authed(t, store, "/v1/models", c.header)
			if rec.Code != c.status || ev["hmg.auth.result"] != c.result {
				t.Errorf("status %d, result %v; want %d, %s (body %s)", rec.Code, ev["hmg.auth.result"], c.status, c.result, rec.Body)
			}
			if c.status == 401 && !strings.Contains(rec.Body.String(), `"type":"invalid_request_error"`) {
				t.Errorf("401 body is not an OpenAI error: %s", rec.Body)
			}
			if c.status == 200 && (ev["hmg.api_key.id"] != r.ID || ev["hmg.api_key.owner"] != "rscott") {
				t.Errorf("event key fields = %v, %v", ev["hmg.api_key.id"], ev["hmg.api_key.owner"])
			}
			for k, v := range ev {
				if s, ok := v.(string); ok && (strings.Contains(s, good) || strings.Contains(s, revoked)) {
					t.Errorf("a key leaked into the main event as %s", k)
				}
			}
		})
	}
}

func TestHealthzNeedsNoKey(t *testing.T) {
	if rec, _ := authed(t, keys.NewMemStore(), "/healthz", ""); rec.Code != 200 {
		t.Errorf("status %d", rec.Code)
	}
}

func TestKeyStoreDownIs503(t *testing.T) {
	store := keys.NewMemStore()
	store.Fail = errors.New("ProvisionedThroughputExceeded")
	key, _ := keys.New("rscott", time.Now())
	rec, ev := authed(t, store, "/v1/models", "Bearer "+key)
	if rec.Code != 503 || ev["hmg.auth.result"] != "error" || ev["error"] != true {
		t.Errorf("status %d, result %v, error %v", rec.Code, ev["hmg.auth.result"], ev["error"])
	}
}
