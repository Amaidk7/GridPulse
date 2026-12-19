package main

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/Amaidk7/gridpulse/internal/auth"
	"github.com/Amaidk7/gridpulse/internal/config"
	"github.com/Amaidk7/gridpulse/internal/database"
	"github.com/Amaidk7/gridpulse/internal/events"
	"github.com/Amaidk7/gridpulse/internal/kafka"
	"github.com/Amaidk7/gridpulse/internal/live"
	"github.com/Amaidk7/gridpulse/internal/observability"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/Amaidk7/gridpulse/internal/metrics"
	"github.com/Amaidk7/gridpulse/internal/tracing"
)

var topics = []string{
	events.TopicStationLifecycle,
	events.TopicConnectorStatus,
	events.TopicChargingSession,
	events.TopicStationFault,
	events.TopicCommandResult,
	events.TopicSitePower,
}

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("config: %v", err)
	}
	logger := observability.NewLogger(cfg.LogLevel, "live-gateway")

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Ab database bhi chahiye: session cookie ko verify karne ke liye
	pool, err := database.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		logger.Error("database connection failed", "err", err)
		os.Exit(1)
	}
	defer pool.Close()
	defer observability.Start(ctx, "live-gateway", ":9107", logger, pool)()

	client, err := kafka.NewDirectConsumer(cfg.KafkaBrokers, topics...)
	if err != nil {
		logger.Error("kafka client failed", "err", err)
		os.Exit(1)
	}
	defer client.Close()

	hub := live.NewHub()
	go consume(ctx, client, hub, logger)

	mux := http.NewServeMux()
	mux.Handle("GET /stream", live.Handler(hub, &auth.Store{DB: pool}))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	})

	srv := &http.Server{Addr: cfg.LiveAddr, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	srv.RegisterOnShutdown(hub.Close)

	go func() {
		logger.Info("live gateway listening", "addr", cfg.LiveAddr, "topics", len(topics))
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("live gateway failed", "err", err)
			stop()
		}
	}()

	<-ctx.Done()
	logger.Info("shutting down live gateway")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdownCtx)
}

func consume(ctx context.Context, client *kgo.Client, hub *live.Hub, log *slog.Logger) {
	for {
		fetches := client.PollFetches(ctx)
		if fetches.IsClientClosed() || ctx.Err() != nil {
			return
		}
		fetches.EachError(func(topic string, part int32, err error) {
			log.Warn("fetch error", "topic", topic, "partition", part, "err", err)
		})
		fetches.EachRecord(func(r *kgo.Record) {
			var env events.Envelope
			if err := json.Unmarshal(r.Value, &env); err != nil || env.EventType == "" {
				return
			}
			// Event ke saath uska tenant: hub sirf usi tenant ke clients ko dega
			_, span := tracing.Tracer().Start(tracing.ExtractMap(ctx, kafka.HeaderMap(r.Headers)), "live.fanout",
				trace.WithSpanKind(trace.SpanKindProducer),
				trace.WithAttributes(attribute.String("event.type", env.EventType)))
			hub.Publish(live.Message{Event: env.EventType, Tenant: env.TenantID, Data: r.Value})
			metrics.LiveEvents.Inc()
			span.End()
		})
	}
}
