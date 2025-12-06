package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/gurgel/postbird/internal/api"
	"github.com/gurgel/postbird/internal/config"
	"github.com/gurgel/postbird/internal/queue"
	"github.com/gurgel/postbird/internal/storage"
	"github.com/gurgel/postbird/internal/worker"
)

func main() {
	// Setup structured logging
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		Level: slog.LevelInfo,
	}))
	slog.SetDefault(logger)

	logger.Info("starting postbird webhook dispatcher")

	// Load configuration
	cfg := config.Load()
	logger.Info("configuration loaded",
		"host", cfg.Server.Host,
		"port", cfg.Server.Port,
		"db_driver", cfg.Database.Driver,
		"workers", cfg.Worker.Count,
	)

	// Initialize storage
	var store storage.Storage
	var err error

	switch cfg.Database.Driver {
	case "sqlite":
		store, err = storage.NewSQLiteStore(cfg.Database.DSN)
	default:
		logger.Error("unsupported database driver", "driver", cfg.Database.Driver)
		os.Exit(1)
	}

	if err != nil {
		logger.Error("failed to initialize storage", "error", err)
		os.Exit(1)
	}
	defer store.Close()
	logger.Info("storage initialized")

	// Initialize queue
	q := queue.NewMemoryQueue(cfg.Queue.BufferSize)
	logger.Info("queue initialized", "type", cfg.Queue.Type, "buffer_size", cfg.Queue.BufferSize)

	// Initialize worker pool
	workerCfg := worker.PoolConfig{
		Workers:        cfg.Worker.Count,
		RequestTimeout: cfg.Worker.RequestTimeout,
	}
	pool := worker.NewPool(workerCfg, q, store, logger)
	pool.Start()
	logger.Info("worker pool started", "workers", cfg.Worker.Count)

	// Initialize API handler and router
	handler := api.NewHandler(store, q, logger)
	router := api.NewRouter(handler, logger)

	// Create HTTP server
	addr := fmt.Sprintf("%s:%d", cfg.Server.Host, cfg.Server.Port)
	srv := &http.Server{
		Addr:         addr,
		Handler:      router,
		ReadTimeout:  cfg.Server.ReadTimeout,
		WriteTimeout: cfg.Server.WriteTimeout,
	}

	// Start server in goroutine
	go func() {
		logger.Info("HTTP server starting", "addr", addr)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			logger.Error("HTTP server error", "error", err)
			os.Exit(1)
		}
	}()

	// Print startup banner
	printBanner(addr)

	// Wait for interrupt signal
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	logger.Info("shutting down...")

	// Graceful shutdown
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// Shutdown HTTP server
	if err := srv.Shutdown(ctx); err != nil {
		logger.Error("HTTP server shutdown error", "error", err)
	}

	// Stop worker pool
	pool.Stop()

	// Close queue
	q.Close()

	// Get final stats
	delivered, failed, retried := pool.Stats()
	logger.Info("final statistics",
		"delivered", delivered,
		"failed", failed,
		"retried", retried,
	)

	logger.Info("postbird stopped")
}

func printBanner(addr string) {
	banner := `
    ____             __  __    _          __
   / __ \____  _____/ /_/ /_  (_)________/ /
  / /_/ / __ \/ ___/ __/ __ \/ / ___/ __  /
 / ____/ /_/ (__  ) /_/ /_/ / / /  / /_/ /
/_/    \____/____/\__/_.___/_/_/   \__,_/

    Webhook Dispatcher Service

`
	fmt.Print(banner)
	fmt.Printf("    🚀 Server running at http://%s\n", addr)
	fmt.Printf("    📊 Metrics at http://%s/metrics\n", addr)
	fmt.Printf("    ❤️  Health at http://%s/health\n\n", addr)
}

