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

	"github.com/Amaidk7/gridpulse/internal/events"
)

// PermanentError: retry se theek nahi hoga (jaise kharab payload). Seedha DLQ jayega.
// Baaki errors (jaise DB down) temporary maane jaate hain aur retry hote hain.
type PermanentError struct{ Err error }

func (e PermanentError) Error() string { return "permanent: " + e.Err.Error() }
func (e PermanentError) Unwrap() error { return e.Err }

type Runner struct {
	Client   *kgo.Client
	Log      *slog.Logger
	Handle   func(ctx context.Context, env events.Envelope) error
	DLQTopic string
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

		iter := fetches.RecordIter()
		for !iter.Done() {
			rec := iter.Next()
			if err := r.process(ctx, rec); err != nil {
				return nil // sirf shutdown (ctx cancel) pe error aata hai
			}
			// Offset SIRF processing safal hone ke baad commit hota hai.
			// Commit fail ho gaya to event dobara aayega aur inbox use rok dega.
			if err := r.Client.CommitRecords(ctx, rec); err != nil && ctx.Err() == nil {
				r.Log.Error("offset commit failed", "err", err)
			}
		}
	}
}

func (r *Runner) process(ctx context.Context, rec *kgo.Record) error {
	var env events.Envelope
	if err := json.Unmarshal(rec.Value, &env); err != nil {
		return r.deadLetter(ctx, rec, fmt.Errorf("decode envelope: %w", err))
	}
	for attempt := 1; ; attempt++ {
		err := r.Handle(ctx, env)
		if err == nil {
			return nil
		}
		var perm PermanentError
		if errors.As(err, &perm) {
			return r.deadLetter(ctx, rec, err)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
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

// deadLetter kharab event ko DLQ topic mein error ki jaankari ke saath bhejta hai.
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

// backoff: 0.5s, 1s, 2s, 4s, 8s, phir 15s tak, saath mein thoda random jitter.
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