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
	"github.com/Amaidk7/gridpulse/internal/httpapi"
	"github.com/Amaidk7/gridpulse/internal/observability"
	"github.com/Amaidk7/gridpulse/internal/commands"
	"github.com/Amaidk7/gridpulse/internal/reservation"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("config: %v", err)
	}
	logger := observability.NewLogger(cfg.LogLevel, "api")

	// ctx is cancelled when you press Ctrl+C or the OS sends SIGTERM.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := database.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		logger.Error("database connection failed", "err", err)
		os.Exit(1)
	}
	defer pool.Close()

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { // liveness
		_, _ = w.Write([]byte("ok"))
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) { // readiness
		if err := pool.Ping(r.Context()); err != nil {
			http.Error(w, "database not ready", http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte("ready"))
	})
	
	mux.HandleFunc("GET /api/v1/stations", httpapi.ListStations(pool, logger))
	mux.HandleFunc("GET /api/v1/sessions", httpapi.ListSessions(pool, logger))
	mux.HandleFunc("GET /api/v1/alerts", httpapi.ListAlerts(pool, logger))
	mux.HandleFunc("POST /api/v1/alerts/{id}/acknowledge", httpapi.AcknowledgeAlert(pool, logger))

	commandRepo := commands.NewRepo(pool)
	mux.HandleFunc("POST /api/v1/stations/{code}/commands", httpapi.CreateCommand(pool, commandRepo, logger))
	mux.HandleFunc("GET /api/v1/commands/{id}", httpapi.GetCommand(pool, logger))
	mux.HandleFunc("GET /api/v1/stations/{code}/events", httpapi.StationEvents(pool, logger))
	mux.HandleFunc("GET /api/v1/sites", httpapi.ListSites(pool, logger))
	mux.HandleFunc("GET /api/v1/sites/{id}/power", httpapi.GetSitePower(pool, logger))
	mux.HandleFunc("PUT /api/v1/sites/{id}/power-policy", httpapi.PutPowerPolicy(pool, logger))

	reservationRepo := reservation.NewRepo(pool)
	mux.HandleFunc("POST /api/v1/reservations", httpapi.CreateReservation(pool, reservationRepo, logger))
	mux.HandleFunc("GET /api/v1/reservations", httpapi.ListReservations(pool, logger))
	mux.HandleFunc("GET /api/v1/reservations/{id}", httpapi.GetReservation(pool, logger))
	mux.HandleFunc("DELETE /api/v1/reservations/{id}", httpapi.CancelReservation(reservationRepo, logger))
	mux.HandleFunc("GET /api/v1/connectors/availability", httpapi.ConnectorAvailability(pool, logger))
	mux.HandleFunc("GET /api/v1/overview", httpapi.GetOverview(pool, logger))
	mux.HandleFunc("GET /api/v1/stations/{code}", httpapi.GetStation(pool, logger))
	mux.HandleFunc("GET /api/v1/sessions/{tx}", httpapi.GetSession(pool, logger))

	srv := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}

	go func() {
		logger.Info("api listening", "addr", cfg.HTTPAddr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("http server failed", "err", err)
			stop()
		}
	}()

	<-ctx.Done()
	logger.Info("shutting down api")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdownCtx)
}
