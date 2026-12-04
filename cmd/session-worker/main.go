package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/Amaidk7/gridpulse/internal/config"
	"github.com/Amaidk7/gridpulse/internal/database"
	"github.com/Amaidk7/gridpulse/internal/events"
	"github.com/Amaidk7/gridpulse/internal/kafka"
	"github.com/Amaidk7/gridpulse/internal/observability"
	"github.com/Amaidk7/gridpulse/internal/worker"
)

const consumerGroup = "gridpulse-session-worker"

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("config: %v", err)
	}
	logger := observability.NewLogger(cfg.LogLevel, "session-worker")

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := database.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		logger.Error("database connection failed", "err", err)
		os.Exit(1)
	}
	defer pool.Close()

	client, err := kafka.NewConsumer(cfg.KafkaBrokers, consumerGroup, events.TopicChargingSession)
	if err != nil {
		logger.Error("kafka client failed", "err", err)
		os.Exit(1)
	}
	defer client.Close()

	proj := &worker.EnergyProjection{DB: pool, Log: logger}
	runner := &worker.Runner{
		Client:   client,
		Log:      logger,
		Handle:   proj.Handle,
		DLQTopic: events.TopicDLQ,
	}
	logger.Info("session worker started", "group", consumerGroup, "topic", events.TopicChargingSession)
	_ = runner.Run(ctx)
	logger.Info("session worker stopped")
}