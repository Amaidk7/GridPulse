package outbox

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/Amaidk7/gridpulse/internal/events"
	"github.com/Amaidk7/gridpulse/internal/metrics"
	"github.com/Amaidk7/gridpulse/internal/tracing"
)

type Publisher struct {
	DB           *pgxpool.Pool
	Client       *kgo.Client
	Log          *slog.Logger
	BatchSize    int
	PollInterval time.Duration
}

type pendingEvent struct {
	seq           int64
	id            uuid.UUID
	topic         string
	key           string
	tenantID      uuid.UUID
	aggregateType string
	aggregateID   uuid.UUID
	eventType     string
	version       int
	occurredAt    time.Time
	correlationID string
	payload       []byte
	traceContext  string
}

func (p *Publisher) Run(ctx context.Context) error {
	for {
		n, err := p.publishBatch(ctx)
		if ctx.Err() != nil {
			return nil
		}
		var wait time.Duration
		switch {
		case err != nil:
			p.Log.Error("publish batch failed", "err", err)
			wait = 2 * time.Second
		case n == 0:
			wait = p.PollInterval
		}
		if wait > 0 {
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(wait):
			}
		}
	}
}

func (p *Publisher) publishBatch(ctx context.Context) (int, error) {
	var published int
	var produceErr error

	err := pgx.BeginFunc(ctx, p.DB, func(tx pgx.Tx) error {
		batch, err := p.claim(ctx, tx)
		if err != nil {
			return err
		}
		if len(batch) == 0 {
			return nil
		}

		spans := make(map[int64]trace.Span, len(batch))
		defer func() { // kisi bhi raaste se nikle, span khatam hone chahiye (dobara End() harmless hai)
			for _, sp := range spans {
				sp.End()
			}
		}()

		recs := make([]*kgo.Record, 0, len(batch))
		seqByRec := make(map[*kgo.Record]int64, len(batch))
		for _, e := range batch {
			value, err := envelopeJSON(e)
			if err != nil {
				return err
			}
			// Event ko banane wali request ka trace parent banao, aur apna span uska bachcha
			parent := tracing.Extract(ctx, e.traceContext)
			sctx, span := tracing.Tracer().Start(parent, "outbox.publish",
				trace.WithSpanKind(trace.SpanKindProducer),
				trace.WithAttributes(
					attribute.String("event.type", e.eventType),
					attribute.String("messaging.destination", e.topic)))
			spans[e.seq] = span

			headers := []kgo.RecordHeader{
				{Key: "event_id", Value: []byte(e.id.String())},
				{Key: "event_type", Value: []byte(e.eventType)},
			}
			if tp := tracing.Inject(sctx); tp != "" {
				headers = append(headers, kgo.RecordHeader{Key: "traceparent", Value: []byte(tp)})
			}
			rec := &kgo.Record{Topic: e.topic, Key: []byte(e.key), Value: value, Headers: headers}
			recs = append(recs, rec)
			seqByRec[rec] = e.seq
		}

		pctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		results := p.Client.ProduceSync(pctx, recs...)

		var okSeqs, failSeqs []int64
		for _, r := range results {
			seq := seqByRec[r.Record]
			if sp, ok := spans[seq]; ok {
				if r.Err != nil {
					sp.RecordError(r.Err)
					sp.SetStatus(codes.Error, "produce failed")
				}
				sp.End()
			}
			if r.Err != nil {
				failSeqs = append(failSeqs, seq)
				produceErr = r.Err
				continue
			}
			okSeqs = append(okSeqs, seq)
		}

		if len(okSeqs) > 0 {
			if _, err := tx.Exec(ctx, `
				UPDATE outbox_events
				SET published_at = now(), attempts = attempts + 1, last_error = NULL
				WHERE seq = ANY($1)`, okSeqs); err != nil {
				return err
			}
		}
		if len(failSeqs) > 0 {
			if _, err := tx.Exec(ctx, `
				UPDATE outbox_events
				SET attempts = attempts + 1, last_error = $2
				WHERE seq = ANY($1)`, failSeqs, produceErr.Error()); err != nil {
				return err
			}
		}
		published = len(okSeqs)
		metrics.OutboxPublished.Add(float64(len(okSeqs)))
		metrics.OutboxPublishFailures.Add(float64(len(failSeqs)))
		return nil
	})
	if err != nil {
		return 0, err
	}
	if produceErr != nil {
		return published, fmt.Errorf("kafka produce failed: %w", produceErr)
	}
	if published > 0 {
		p.Log.Info("published events", "count", published)
	}
	return published, nil
}

func (p *Publisher) claim(ctx context.Context, tx pgx.Tx) ([]pendingEvent, error) {
	rows, err := tx.Query(ctx, `
		SELECT seq, id, topic, message_key, tenant_id, aggregate_type, aggregate_id,
		       event_type, schema_version, occurred_at, correlation_id, payload, trace_context
		FROM outbox_events
		WHERE published_at IS NULL
		ORDER BY seq
		LIMIT $1
		FOR UPDATE SKIP LOCKED`, p.BatchSize)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var batch []pendingEvent
	for rows.Next() {
		var e pendingEvent
		if err := rows.Scan(&e.seq, &e.id, &e.topic, &e.key, &e.tenantID, &e.aggregateType,
			&e.aggregateID, &e.eventType, &e.version, &e.occurredAt, &e.correlationID,
			&e.payload, &e.traceContext); err != nil {
			return nil, err
		}
		batch = append(batch, e)
	}
	return batch, rows.Err()
}

func envelopeJSON(e pendingEvent) ([]byte, error) {
	return json.Marshal(events.Envelope{
		EventID:       e.id.String(),
		EventType:     e.eventType,
		SchemaVersion: e.version,
		OccurredAt:    e.occurredAt.UTC(),
		TenantID:      e.tenantID.String(),
		AggregateType: e.aggregateType,
		AggregateID:   e.aggregateID.String(),
		CorrelationID: e.correlationID,
		Payload:       json.RawMessage(e.payload),
	})
}
