package metrics

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// Serve /metrics ek alag port par chalata hai. Dev mein sab interfaces par (Prometheus container
// ko pahunchna hai); production mein ise NetworkPolicy se andar tak hi rakho.
func Serve(ctx context.Context, addr string, log *slog.Logger) {
	mux := http.NewServeMux()
	mux.Handle("GET /metrics", promhttp.Handler())
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("ok")) })

	srv := &http.Server{Addr: addr, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Error("metrics server failed", "addr", addr, "err", err)
	}
}

// RegisterPool database connection pool ki sehat har scrape par seedha pool se padhta hai.
func RegisterPool(service string, pool *pgxpool.Pool) {
	labels := prometheus.Labels{"service": service}
	gauge := func(name, help string, f func() float64) {
		prometheus.MustRegister(prometheus.NewGaugeFunc(
			prometheus.GaugeOpts{Name: name, Help: help, ConstLabels: labels}, f))
	}
	gauge("db_pool_acquired_connections", "Connections currently in use.",
		func() float64 { return float64(pool.Stat().AcquiredConns()) })
	gauge("db_pool_idle_connections", "Connections open but idle.",
		func() float64 { return float64(pool.Stat().IdleConns()) })
	gauge("db_pool_max_connections", "Maximum connections allowed.",
		func() float64 { return float64(pool.Stat().MaxConns()) })
	gauge("db_pool_empty_acquires", "Times a caller had to wait because the pool was empty (cumulative).",
		func() float64 { return float64(pool.Stat().EmptyAcquireCount()) })
}
