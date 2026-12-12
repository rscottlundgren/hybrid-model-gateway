// Command gateway runs the hybrid model gateway's HTTP server.
package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os/signal"
	"syscall"
	"time"

	"github.com/rscottlundgren/hybrid-model-gateway/internal/api"
	"github.com/rscottlundgren/hybrid-model-gateway/internal/config"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("config: %v", err)
	}

	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           api.NewHandler(),
		ReadHeaderTimeout: 10 * time.Second,
		// Keep idle connections open longer than the ALB's 600-second idle
		// timeout, so the ALB, not the gateway, closes them (ADR-0002).
		IdleTimeout: 620 * time.Second,
		// No WriteTimeout: a streamed answer from the CPU-only home model
		// can run for minutes.
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	go func() {
		log.Printf("listening on %s", srv.Addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("server: %v", err)
		}
	}()

	<-ctx.Done()
	log.Print("shutting down")

	// ECS sends SIGTERM and waits 30 seconds before SIGKILL; finish what we
	// can inside that window.
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Printf("shutdown: %v", err)
	}
}
