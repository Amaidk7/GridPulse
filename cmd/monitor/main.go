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
	"github.com/Amaidk7/gridpulse/internal/monitor"
	"github.com/Amaidk7/gridpulse/internal/observability"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("config: %v", err)
	}
	logger := observability.NewLogger(cfg.LogLevel, "monitor")

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := database.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		logger.Error("database connection failed", "err", err)
		os.Exit(1)
	}
	defer pool.Close()
	defer observability.Start(ctx, "monitor", ":9105", logger, pool)()

	m := &monitor.Monitor{
		DB:  pool,
		Log: logger,
		Cfg: monitor.Config{
			Interval:       time.Duration(cfg.MonitorIntervalSeconds) * time.Second,
			HeartbeatGrace: time.Duration(cfg.HeartbeatGraceSeconds) * time.Second,
			SessionStale:   time.Duration(cfg.SessionStaleSeconds) * time.Second,
			StormWindow:    time.Duration(cfg.StormWindowSeconds) * time.Second,
			StormThreshold: cfg.StormThreshold,
			NoShowGrace:    time.Duration(cfg.ReservationNoShowGraceSeconds) * time.Second,
		},
	}
	logger.Info("monitor started",
		"interval", m.Cfg.Interval.String(),
		"heartbeat_grace", m.Cfg.HeartbeatGrace.String(),
		"session_stale", m.Cfg.SessionStale.String(),
		"storm_window", m.Cfg.StormWindow.String(),
		"storm_threshold", m.Cfg.StormThreshold)
	m.Run(ctx)
	logger.Info("monitor stopped")
}
