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

	"github.com/redis/go-redis/v9"

	"github.com/Amaidk7/gridpulse/internal/auth"
	"github.com/Amaidk7/gridpulse/internal/commands"
	"github.com/Amaidk7/gridpulse/internal/config"
	"github.com/Amaidk7/gridpulse/internal/database"
	"github.com/Amaidk7/gridpulse/internal/httpapi"
	"github.com/Amaidk7/gridpulse/internal/observability"
	"github.com/Amaidk7/gridpulse/internal/reservation"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("config: %v", err)
	}
	logger := observability.NewLogger(cfg.LogLevel, "api")

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := database.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		logger.Error("database connection failed", "err", err)
		os.Exit(1)
	}
	defer pool.Close()
	defer observability.Start(ctx, "api", ":9101", logger, pool)()

	// Redis chhote timeouts ke saath: band ho to login atakta nahi, fallback limiter kaam karta hai
	rdb := redis.NewClient(&redis.Options{
		Addr:         cfg.RedisAddr,
		DialTimeout:  300 * time.Millisecond,
		ReadTimeout:  300 * time.Millisecond,
		WriteTimeout: 300 * time.Millisecond,
		MaxRetries:   -1,
	})
	defer rdb.Close()

	store := &auth.Store{DB: pool}
	limiter := &auth.FallbackLimiter{
		Primary:   &auth.RedisLimiter{Client: rdb, Window: auth.LoginWindow},
		Secondary: auth.NewMemoryLimiter(auth.LoginWindow),
		Log:       logger,
	}

	handler := httpapi.NewRouter(httpapi.Deps{
		DB:           pool,
		Log:          logger,
		Auth:         &auth.Authenticator{Store: store, Log: logger},
		AuthHandlers: &auth.Handlers{Store: store, Limiter: limiter, Log: logger, SecureCookie: cfg.CookieSecure, SessionTTL: auth.SessionTTL},
		Commands:     commands.NewRepo(pool),
		Reservations: reservation.NewRepo(pool),
	})

	srv := &http.Server{Addr: cfg.HTTPAddr, Handler: otelhttp.NewHandler(handler, "api",
			otelhttp.WithSpanNameFormatter(func(_ string, r *http.Request) string {
				return r.Method + " " + r.URL.Path
			})), ReadHeaderTimeout: 5 * time.Second}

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