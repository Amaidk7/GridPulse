package observability

import (
	"context"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Amaidk7/gridpulse/internal/metrics"
	"github.com/Amaidk7/gridpulse/internal/tracing"
)

// Start: metrics server (alag port), DB pool metrics aur tracing shuru karta hai.
// Return hui function exit par defer karo (bachi hui traces flush hoti hain):
//
//	defer observability.Start(ctx, "api", ":9101", logger, pool)()
func Start(ctx context.Context, service, metricsAddr string, log *slog.Logger, pool *pgxpool.Pool) func() {
	if pool != nil {
		metrics.RegisterPool(service, pool)
	}
	go metrics.Serve(ctx, metricsAddr, log)

	shutdown, err := tracing.Init(ctx, service, log)
	if err != nil {
		log.Warn("tracing disabled", "err", err)
		return func() {}
	}
	return func() {
		c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = shutdown(c)
	}
}
