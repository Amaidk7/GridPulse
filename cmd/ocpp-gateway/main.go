package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Amaidk7/gridpulse/internal/config"
	"github.com/Amaidk7/gridpulse/internal/database"
	"github.com/Amaidk7/gridpulse/internal/observability"
	"github.com/Amaidk7/gridpulse/internal/ocpp/connection"
	"github.com/Amaidk7/gridpulse/internal/ocpp/handlers"
	"github.com/Amaidk7/gridpulse/internal/station"
	"github.com/Amaidk7/gridpulse/internal/connector"
	"github.com/Amaidk7/gridpulse/internal/idtag"
	"github.com/Amaidk7/gridpulse/internal/session"
	"github.com/Amaidk7/gridpulse/internal/commands"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("config: %v", err)
	}
	logger := observability.NewLogger(cfg.LogLevel, "ocpp-gateway")

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := database.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		logger.Error("database connection failed", "err", err)
		os.Exit(1)
	}
	defer pool.Close()
	defer observability.Start(ctx, "ocpp-gateway", ":9102", logger, pool)()

	repo := station.NewRepo(pool)
	srv := &connection.Server{
		Ctx:      ctx,
		Stations: repo,
		Commands: commands.NewRepo(pool),
		Handler: &handlers.Handler{
			Stations:          repo,
			Connectors:        connector.NewRepo(pool),
			IDTags:            idtag.NewRepo(pool),
			Sessions:          session.NewRepo(pool),
			HeartbeatInterval: cfg.HeartbeatIntervalSeconds,
			Log:               logger,
		},
		Log: logger,
	}

	httpSrv := &http.Server{
		Addr:              cfg.OCPPAddr,
		Handler:           srv.Routes(),
		ReadHeaderTimeout: 5 * time.Second,
	}

	go srv.RunDispatcher(ctx)
	go srv.RunCredentialWatcher(ctx)
	go func() {
		logger.Info("ocpp gateway listening", "addr", cfg.OCPPAddr)
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("gateway failed", "err", err)
			stop()
		}
	}()

	<-ctx.Done()
	logger.Info("shutting down gateway")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(shutdownCtx)
	time.Sleep(500 * time.Millisecond) // let connection goroutines mark stations offline
}
