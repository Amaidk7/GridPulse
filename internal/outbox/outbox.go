package outbox

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/Amaidk7/gridpulse/internal/tracing"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type ctxKey struct{}

// WithCorrelationID: OCPP message id ko context mein rakhta hai,
// taaki har event ko pata rahe ki kis station message se bana.
func WithCorrelationID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, ctxKey{}, id)
}

func correlationFrom(ctx context.Context) string {
	v, _ := ctx.Value(ctxKey{}).(string)
	return v
}

type Event struct {
	Topic         string
	Key           string // Kafka partition key
	TenantID      uuid.UUID
	AggregateType string
	AggregateID   uuid.UUID
	EventType     string
	OccurredAt    time.Time
	Payload       any
}

// Insert outbox row likhta hai. tx wahi hona chahiye jisme business change ho raha hai.
// Current trace ka traceparent bhi row mein save hota hai, taaki publisher aur consumer
// usi trace ko aage badha sakein (outbox aur Kafka ke beech trace nahi tootta).
func Insert(ctx context.Context, tx pgx.Tx, e Event) error {
	payload, err := json.Marshal(e.Payload)
	if err != nil {
		return fmt.Errorf("marshal outbox payload: %w", err)
	}
	if e.OccurredAt.IsZero() {
		e.OccurredAt = time.Now().UTC()
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO outbox_events
		    (id, topic, message_key, tenant_id, aggregate_type, aggregate_id,
		     event_type, schema_version, occurred_at, correlation_id, payload, trace_context)
		VALUES ($1, $2, $3, $4, $5, $6, $7, 1, $8, $9, $10, $11)`,
		uuid.New(), e.Topic, e.Key, e.TenantID, e.AggregateType, e.AggregateID,
		e.EventType, e.OccurredAt.UTC(), correlationFrom(ctx), payload, tracing.Inject(ctx))
	return err
}
