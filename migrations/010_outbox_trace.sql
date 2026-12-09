-- Carries the W3C traceparent across the outbox -> Kafka hop so a trace is not broken
ALTER TABLE outbox_events ADD COLUMN trace_context TEXT NOT NULL DEFAULT '';