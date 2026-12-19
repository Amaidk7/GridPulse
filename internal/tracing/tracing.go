package tracing

import (
	"context"
	"log/slog"
	"os"
	"strconv"
	"sync"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

// Tracer global provider se leta hai: Init se pehle (ya tests/CLI mein) ye no-op hota hai, kuch nahi toota.
func Tracer() trace.Tracer { return otel.Tracer("gridpulse") }

// Init OTLP/HTTP exporter ke saath tracing shuru karta hai.
//   OTEL_EXPORTER_OTLP_ENDPOINT  host:port (default localhost:4318)
//   TRACING_ENABLED=false        band karne ke liye
//   TRACE_SAMPLE_RATIO           0 se 1 (default 1 = sab traces; asli load par ghatao)
func Init(ctx context.Context, service string, log *slog.Logger) (shutdown func(context.Context) error, err error) {
	noop := func(context.Context) error { return nil }
	if os.Getenv("TRACING_ENABLED") == "false" {
		return noop, nil
	}
	endpoint := os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT")
	if endpoint == "" {
		endpoint = "localhost:4318"
	}
	ratio := 1.0
	if v, perr := strconv.ParseFloat(os.Getenv("TRACE_SAMPLE_RATIO"), 64); perr == nil && v >= 0 && v <= 1 {
		ratio = v
	}

	exp, err := otlptracehttp.New(ctx, otlptracehttp.WithEndpoint(endpoint), otlptracehttp.WithInsecure())
	if err != nil {
		return noop, err
	}
	tp := sdktrace.NewTracerProvider(
		sdktrace.WithBatcher(exp),
		sdktrace.WithResource(resource.NewSchemaless(attribute.String("service.name", service))),
		// Parent ka faisla maano: ek trace ya poora sample hota hai ya poora nahi
		sdktrace.WithSampler(sdktrace.ParentBased(sdktrace.TraceIDRatioBased(ratio))),
	)
	otel.SetTracerProvider(tp)
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(propagation.TraceContext{}, propagation.Baggage{}))

	// Jaeger band ho to export ke errors har second logs na bharein: minute mein ek baar
	var mu sync.Mutex
	var last time.Time
	otel.SetErrorHandler(otel.ErrorHandlerFunc(func(e error) {
		mu.Lock()
		defer mu.Unlock()
		if time.Since(last) > time.Minute {
			last = time.Now()
			log.Warn("trace export problem (is Jaeger running?)", "err", e)
		}
	}))
	return tp.Shutdown, nil
}

// Inject current span ka traceparent string deta hai ("" agar koi span nahi / tracing band).
func Inject(ctx context.Context) string {
	carrier := propagation.MapCarrier{}
	otel.GetTextMapPropagator().Inject(ctx, carrier)
	return carrier.Get("traceparent")
}

// Extract traceparent se parent context banata hai.
func Extract(ctx context.Context, traceparent string) context.Context {
	if traceparent == "" {
		return ctx
	}
	return otel.GetTextMapPropagator().Extract(ctx, propagation.MapCarrier{"traceparent": traceparent})
}

// ExtractMap Kafka headers (map) se.
func ExtractMap(ctx context.Context, headers map[string]string) context.Context {
	return otel.GetTextMapPropagator().Extract(ctx, propagation.MapCarrier(headers))
}
