-- Transactional outbox: events are written in the SAME transaction as the business change
CREATE TABLE outbox_events (
    seq            BIGSERIAL NOT NULL UNIQUE,      -- publish order
    id             UUID PRIMARY KEY,               -- event_id
    topic          TEXT NOT NULL,
    message_key    TEXT NOT NULL,                  -- Kafka partition key
    tenant_id      UUID NOT NULL,
    aggregate_type TEXT NOT NULL,
    aggregate_id   UUID NOT NULL,
    event_type     TEXT NOT NULL,
    schema_version INT  NOT NULL DEFAULT 1,
    occurred_at    TIMESTAMPTZ NOT NULL,
    correlation_id TEXT NOT NULL DEFAULT '',       -- OCPP message id that caused the event
    payload        JSONB NOT NULL,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    published_at   TIMESTAMPTZ,
    attempts       INT  NOT NULL DEFAULT 0,
    last_error     TEXT
);
-- Partial index: only unpublished rows, so polling stays fast as history grows
CREATE INDEX idx_outbox_unpublished ON outbox_events (seq) WHERE published_at IS NULL;

-- Inbox: which events each consumer has already processed
CREATE TABLE event_inbox (
    consumer_name TEXT NOT NULL,
    event_id      UUID NOT NULL,
    processed_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (consumer_name, event_id)
);

-- Projection built by the session-worker from SessionStopped events
CREATE TABLE station_energy_daily (
    tenant_id  UUID   NOT NULL REFERENCES tenants(id),
    station_id UUID   NOT NULL REFERENCES stations(id),
    day        DATE   NOT NULL,                    -- UTC day
    energy_wh  BIGINT NOT NULL DEFAULT 0,
    sessions   INT    NOT NULL DEFAULT 0,
    PRIMARY KEY (station_id, day)
);