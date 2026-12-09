package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand"
	"strconv"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/Amaidk7/gridpulse/internal/events"
	"github.com/Amaidk7/gridpulse/internal/kafka"
	"github.com/Amaidk7/gridpulse/internal/metrics"
	"github.com/Amaidk7/gridpulse/internal/tracing"
)

// PermanentError: retry se theek nahi hoga (jaise kharab payload). Seedha DLQ jayega.
type PermanentError struct{ Err error }

func (e PermanentError) Error() string { return "permanent: " + e.Err.Error() }
func (e PermanentError) Unwrap() error { return e.Err }

type Runner struct {
	Name     string // metrics aur traces ke liye consumer ka naam
	Client   *kgo.Client
	Log      *slog.Logger
	Handle   func(ctx context.Context, env events.Envelope) error
	DLQTopic string
	// Delay sirf development ke liye: har event se pehle jaanbujh ke deri, taaki lag
	// aur ConsumerLagHigh alert dikhaya ja sake. Production mein 0.
	Delay time.Duration
}

func partitionKey(topic string, partition int32) string {
	return topic + "/" + strconv.Itoa(int(partition))
}

func (r *Runner) Run(ctx context.Context) error {
	for {
		fetches := r.Client.PollFetches(ctx)
		if fetches.IsClientClosed() || ctx.Err() != nil {
			return nil
		}
		fetches.EachError(func(topic string, part int32, err error) {
			r.Log.Error("fetch error", "topic", topic, "partition", part, "err", err)
		})

		// Har partition ka high watermark: isse lag nikalta hai (lag = high watermark - agla offset)
		highWater := make(map[string]int64)
		fetches.EachPartition(func(p kgo.FetchTopicPartition) {
			highWater[partitionKey(p.Topic, p.Partition)] = p.HighWatermark
		})

		iter := fetches.RecordIter()
		for !iter.Done() {
			rec := iter.Next()
			if r.Delay > 0 {
				select {
				case <-ctx.Done():
					return nil
				case <-time.After(r.Delay):
				}
			}
			if err := r.process(ctx, rec); err != nil {
				return nil // sirf shutdown (ctx cancel) pe error aata hai
			}
			if err := r.Client.CommitRecords(ctx, rec); err != nil && ctx.Err() == nil {
				r.Log.Error("offset commit failed", "err", err)
			}
			if high, ok := highWater[partitionKey(rec.Topic, rec.Partition)]; ok {
				lag := high - (rec.Offset + 1)
				if lag < 0 {
					lag = 0
				}
				metrics.KafkaConsumerLag.
					WithLabelValues(r.Name, rec.Topic, strconv.Itoa(int(rec.Partition))).
					Set(float64(lag))
			}
		}
	}
}

func (r *Runner) process(ctx context.Context, rec *kgo.Record) error {
	// Publisher ke span ko parent banao: ek hi trace
	ctx = tracing.ExtractMap(ctx, kafka.HeaderMap(rec.Headers))
	ctx, span := tracing.Tracer().Start(ctx, "event.process",
		trace.WithSpanKind(trace.SpanKindConsumer),
		trace.WithAttributes(
			attribute.String("consumer", r.Name),
			attribute.String("messaging.destination", rec.Topic),
			attribute.Int("messaging.kafka.partition", int(rec.Partition)),
			attribute.Int64("messaging.kafka.offset", rec.Offset)))
	defer span.End()

	var env events.Envelope
	if err := json.Unmarshal(rec.Value, &env); err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, "undecodable envelope")
		metrics.EventsHandled.WithLabelValues(r.Name, "dlq").Inc()
		return r.deadLetter(ctx, rec, fmt.Errorf("decode envelope: %w", err))
	}
	span.SetAttributes(attribute.String("event.type", env.EventType))

	for attempt := 1; ; attempt++ {
		started := time.Now()
		err := r.Handle(ctx, env)
		metrics.EventProcessingDuration.WithLabelValues(r.Name, env.EventType).Observe(time.Since(started).Seconds())
		if err == nil {
			metrics.EventsHandled.WithLabelValues(r.Name, "ok").Inc()
			return nil
		}
		span.RecordError(err)

		var perm PermanentError
		if errors.As(err, &perm) {
			span.SetStatus(codes.Error, "permanent failure, sent to DLQ")
			metrics.EventsHandled.WithLabelValues(r.Name, "dlq").Inc()
			return r.deadLetter(ctx, rec, err)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		metrics.EventsHandled.WithLabelValues(r.Name, "retry").Inc()
		wait := backoff(attempt)
		r.Log.Warn("handler failed, will retry", "event_id", env.EventID,
			"attempt", attempt, "wait", wait.String(), "err", err)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
	}
}

func (r *Runner) deadLetter(ctx context.Context, rec *kgo.Record, cause error) error {
	for attempt := 1; ; attempt++ {
		dl := &kgo.Record{
			Topic: r.DLQTopic,
			Key:   rec.Key,
			Value: rec.Value,
			Headers: []kgo.RecordHeader{
				{Key: "dlq_error", Value: []byte(cause.Error())},
				{Key: "source_topic", Value: []byte(rec.Topic)},
				{Key: "source_partition", Value: []byte(strconv.Itoa(int(rec.Partition)))},
				{Key: "source_offset", Value: []byte(strconv.FormatInt(rec.Offset, 10))},
			},
		}
		err := r.Client.ProduceSync(ctx, dl).FirstErr()
		if err == nil {
			r.Log.Error("event sent to DLQ", "topic", rec.Topic, "partition", rec.Partition,
				"offset", rec.Offset, "cause", cause.Error())
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		wait := backoff(attempt)
		r.Log.Warn("DLQ publish failed, will retry", "err", err, "wait", wait.String())
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
	}
}

func backoff(attempt int) time.Duration {
	shift := attempt - 1
	if shift > 5 {
		shift = 5
	}
	d := 500 * time.Millisecond << uint(shift)
	if d > 15*time.Second {
		d = 15 * time.Second
	}
	jitter := time.Duration(rand.Int63n(int64(d)/4 + 1))
	return d + jitter
}
