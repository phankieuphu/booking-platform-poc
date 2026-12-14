// Command worker processes the transactional outbox (payment reconciliation, notifications) and
// releases expired holds. It has no HTTP ingress.
package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/rontech/booking-platform-poc/backend/internal/modules/billing"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/cache"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/clock"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/config"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/db"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/logging"
	"github.com/rontech/booking-platform-poc/backend/internal/worker"
)

func main() {
	cfg := config.Load()
	logging.Setup(cfg.LogLevel, "worker")
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	database, err := db.Open(ctx, cfg.DatabaseURL, "")
	if err != nil {
		slog.Error("database unavailable", "err", err)
		os.Exit(1)
	}
	defer database.Close()
	c, err := cache.New(cfg.RedisURL)
	if err != nil {
		slog.Error("invalid REDIS_URL", "err", err)
		os.Exit(1)
	}
	defer c.Close()
	clk := clock.Real{}
	w := &worker.Worker{DB: database, Clock: clk, Cache: c, BatchSize: cfg.WorkerBatchSize,
		Payments: &billing.Payments{DB: database, Provider: &billing.Simulator{DB: database}, Clock: clk}}
	slog.Info("worker started", "poll", cfg.WorkerPollInterval.String())
	w.Run(ctx, cfg.WorkerPollInterval, 30*time.Second)
	slog.Info("worker stopped")
}
