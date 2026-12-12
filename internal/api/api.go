// Package api holds the gateway's HTTP routes.
package api

import "net/http"

// NewHandler returns the gateway's routes.
func NewHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", healthz)
	return mux
}

// healthz answers the load balancer's health check. It says only that the
// process is up; it does not check the backends.
func healthz(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write([]byte("ok\n"))
}
