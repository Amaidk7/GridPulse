package tracing

import (
	"context"
	"testing"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

func setup() {
	otel.SetTracerProvider(sdktrace.NewTracerProvider())
	otel.SetTextMapPropagator(propagation.TraceContext{})
}

// Outbox/Kafka ke raaste trace tootna nahi chahiye: Inject karke Extract karne par wahi trace ID milti hai.
func TestTraceContextSurvivesInjectExtract(t *testing.T) {
	setup()
	ctx, span := Tracer().Start(context.Background(), "producer")
	defer span.End()

	tp := Inject(ctx)
	if tp == "" {
		t.Fatal("an active span must produce a traceparent")
	}
	got := trace.SpanContextFromContext(Extract(context.Background(), tp))
	if !got.IsValid() || !got.IsRemote() {
		t.Fatalf("extracted span context must be valid and remote: %+v", got)
	}
	if got.TraceID() != span.SpanContext().TraceID() {
		t.Fatal("the trace ID must be the same after the hop")
	}
}

func TestExtractIgnoresGarbage(t *testing.T) {
	setup()
	for _, bad := range []string{"", "garbage", "00-xyz-abc-01"} {
		ctx := Extract(context.Background(), bad)
		if trace.SpanContextFromContext(ctx).IsValid() {
			t.Fatalf("%q must not produce a valid span context", bad)
		}
	}
}

func TestInjectWithoutSpanIsEmpty(t *testing.T) {
	setup()
	if tp := Inject(context.Background()); tp != "" {
		t.Fatalf("no span, no traceparent; got %q", tp)
	}
}
