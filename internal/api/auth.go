package api

import (
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/rscottlundgren/hybrid-model-gateway/internal/keys"
	"github.com/rscottlundgren/hybrid-model-gateway/internal/openai"
	"github.com/rscottlundgren/hybrid-model-gateway/internal/wide"
)

// RequireKey lets a request through only with a valid gateway API key, sent
// the way OpenAI clients send theirs: "Authorization: Bearer hmg_..."
// (ADR-0003). /healthz stays open for the load balancer.
//
// The main event gets the key's public ID and owner, never the key; a
// refusal gets hmg.auth.result saying why. If the key store can't be read,
// the answer is 503, not 401: the key may well be good.
func RequireKey(c *keys.Checker, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			next.ServeHTTP(w, r)
			return
		}
		key, ok := bearer(r)
		if !ok {
			refuse(w, r, "missing", "missing API key: send it as Authorization: Bearer hmg_...")
			return
		}
		rec, err := c.Check(r.Context(), key)
		switch {
		case errors.Is(err, keys.ErrMalformed), errors.Is(err, keys.ErrUnknown):
			refuse(w, r, "invalid", "invalid API key")
			return
		case errors.Is(err, keys.ErrRevoked):
			refuse(w, r, "revoked", "this API key has been revoked")
			return
		case err != nil:
			wide.Add(r.Context(), slog.String("hmg.auth.result", "error"), slog.String("error.message", err.Error()))
			openai.WriteError(w, http.StatusServiceUnavailable, openai.ErrServer, "cannot check API keys right now; try again")
			return
		}
		wide.Add(r.Context(),
			slog.String("hmg.auth.result", "ok"),
			slog.String("hmg.api_key.id", rec.ID),
			slog.String("hmg.api_key.owner", rec.Owner))
		next.ServeHTTP(w, r)
	})
}

func bearer(r *http.Request) (string, bool) {
	scheme, token, ok := strings.Cut(r.Header.Get("Authorization"), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || token == "" {
		return "", false
	}
	return strings.TrimSpace(token), true
}

func refuse(w http.ResponseWriter, r *http.Request, result, msg string) {
	wide.Add(r.Context(), slog.String("hmg.auth.result", result))
	openai.WriteError(w, http.StatusUnauthorized, openai.ErrInvalidRequest, msg)
}
