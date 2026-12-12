package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestHealthz(t *testing.T) {
	srv := httptest.NewServer(NewHandler(Deps{}))
	defer srv.Close()

	t.Run("GET answers ok", func(t *testing.T) {
		resp, err := http.Get(srv.URL + "/healthz")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()

		if resp.StatusCode != http.StatusOK {
			t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusOK)
		}
		body, _ := io.ReadAll(resp.Body)
		if string(body) != "ok\n" {
			t.Errorf("body = %q, want %q", body, "ok\n")
		}
	})

	t.Run("POST is not allowed", func(t *testing.T) {
		resp, err := http.Post(srv.URL+"/healthz", "text/plain", nil)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()

		if resp.StatusCode != http.StatusMethodNotAllowed {
			t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusMethodNotAllowed)
		}
	})
}

func TestListModels(t *testing.T) {
	srv := httptest.NewServer(NewHandler(Deps{}))
	defer srv.Close()

	resp, err := http.Get(srv.URL + "/v1/models")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusOK)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", ct)
	}

	// Decode into a generic shape, not the package's own types, so the test
	// checks the JSON that OpenAI clients actually read.
	var got struct {
		Object string `json:"object"`
		Data   []struct {
			ID      string `json:"id"`
			Object  string `json:"object"`
			Created int64  `json:"created"`
			OwnedBy string `json:"owned_by"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}

	if got.Object != "list" {
		t.Errorf("object = %q, want %q", got.Object, "list")
	}
	ids := map[string]bool{}
	for _, m := range got.Data {
		ids[m.ID] = true
		if m.Object != "model" {
			t.Errorf("%s: object = %q, want %q", m.ID, m.Object, "model")
		}
		if m.Created <= 0 {
			t.Errorf("%s: created = %d, want a Unix time", m.ID, m.Created)
		}
		if m.OwnedBy == "" {
			t.Errorf("%s: owned_by is empty", m.ID)
		}
	}
	for _, want := range []string{"hmg-auto", "hmg-home", "hmg-bedrock"} {
		if !ids[want] {
			t.Errorf("model %q not listed", want)
		}
	}
}
