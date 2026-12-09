package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"syscall"
	"strconv"
	"time"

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
	defer observability.Start(ctx, "session-worker", ":9104", logger, pool)()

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
		Name:     consumerGroup,
		Delay:    artificialDelay(),
	}
	logger.Info("session worker started", "group", consumerGroup, "topic", events.TopicChargingSession)
	_ = runner.Run(ctx)
	logger.Info("session worker stopped")
}



// Sirf development ke liye: lag aur alert dikhane ke liye har event par jaanbujh ke deri (milliseconds).
func artificialDelay() time.Duration {
	ms, err := strconv.Atoi(os.Getenv("WORKER_ARTIFICIAL_DELAY_MS"))
	if err != nil || ms <= 0 {
		return 0
	}
	return time.Duration(ms) * time.Millisecond
}