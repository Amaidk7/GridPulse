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
	"github.com/Amaidk7/gridpulse/internal/observability"
	"github.com/Amaidk7/gridpulse/internal/smartcharging"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("config: %v", err)
	}
	logger := observability.NewLogger(cfg.LogLevel, "smart-charging")

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := database.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		logger.Error("database connection failed", "err", err)
		os.Exit(1)
	}
	defer pool.Close()
	defer observability.Start(ctx, "smart-charging", ":9106", logger, pool)()

	svc := &smartcharging.Service{DB: pool, Log: logger}
	interval := time.Duration(cfg.SmartChargingIntervalSeconds) * time.Second
	logger.Info("smart-charging worker started", "interval", interval.String())
	svc.Run(ctx, interval)
	logger.Info("smart-charging worker stopped")
}
