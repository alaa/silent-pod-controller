package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os/signal"
	"syscall"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"spc/internal/client"
	"spc/internal/config"
	"spc/internal/metrics"
	"spc/internal/monitor"
)

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	// Load config
	cfg := config.Load()

	// Create k8s client
	client, err := client.NewClient(cfg.KubeContext)
	if err != nil {
		log.Fatalf("Failed to create k8s client: %v", err)
	}

	// Create metrics
	m := metrics.New(prometheus.DefaultRegisterer)

	// Create monitor
	mon := monitor.New(client, cfg, m)

	// Start HTTP server
	srv := startHTTPServer(cfg.MetricsPort)

	restartInfo := "disabled"
	if cfg.RestartAfter > 0 {
		restartInfo = cfg.RestartAfter.String()
	}
	log.Printf("Starting silent pod monitor: namespace=%s, filter=%s, interval=%s, silence_window=%s, restart_after=%s",
		cfg.Namespace, cfg.PodFilter, cfg.CheckInterval, cfg.SilenceWindow, restartInfo)

	// Start monitor (blocking in goroutine)
	go mon.Start(ctx)

	// Wait for shutdown
	<-ctx.Done()
	log.Println("Shutting down...")

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer shutdownCancel()

	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Printf("HTTP server shutdown error: %v", err)
	}

	log.Println("Shutdown complete")
}

func startHTTPServer(port string) *http.Server {
	mux := http.NewServeMux()
	mux.Handle("/metrics", promhttp.Handler())
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("ok"))
	})

	srv := &http.Server{
		Addr:    ":" + port,
		Handler: mux,
	}

	go func() {
		log.Printf("Serving metrics on :%s/metrics", port)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("HTTP server error: %v", err)
		}
	}()

	return srv
}
