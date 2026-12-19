package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Amaidk7/gridpulse/internal/config"
	"github.com/Amaidk7/gridpulse/internal/database"
	"github.com/Amaidk7/gridpulse/internal/kafka"
	"github.com/Amaidk7/gridpulse/internal/observability"
	"github.com/Amaidk7/gridpulse/internal/outbox"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("config: %v", err)
	}
	logger := observability.NewLogger(cfg.LogLevel, "outbox-publisher")

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := database.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		logger.Error("database connection failed", "err", err)
		os.Exit(1)
	}
	defer pool.Close()
	defer observability.Start(ctx, "outbox-publisher", ":9103", logger, pool)()

	client, err := kafka.NewProducer(cfg.KafkaBrokers)
	if err != nil {
		logger.Error("kafka client failed", "err", err)
		os.Exit(1)
	}
	defer client.Close()

	pub := &outbox.Publisher{
		DB:           pool,
		Client:       client,
		Log:          logger,
		BatchSize:    100,
		PollInterval: 500 * time.Millisecond,
	}
	go outbox.RunBacklogSampler(ctx, pool, 5*time.Second, logger)
	logger.Info("outbox publisher started", "brokers", cfg.KafkaBrokers)
	_ = pub.Run(ctx)
	logger.Info("outbox publisher stopped")
}
