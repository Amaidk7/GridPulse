-- Connection tracking: generation counter lets us ignore events from superseded sockets
ALTER TABLE stations ADD COLUMN connection_generation BIGINT NOT NULL DEFAULT 0;

CREATE TABLE connection_events (
    id          BIGSERIAL PRIMARY KEY,
    station_id  UUID NOT NULL REFERENCES stations(id) ON DELETE CASCADE,
    event       TEXT NOT NULL CHECK (event IN ('connected', 'disconnected', 'superseded', 'timeout')),
    generation  BIGINT NOT NULL,
    reason      TEXT NOT NULL DEFAULT '',
    occurred_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX idx_conn_events_station_time ON connection_events (station_id, occurred_at DESC);
CREATE INDEX idx_conn_events_event_time   ON connection_events (event, occurred_at DESC);

-- One table for all alert kinds (faults, missed heartbeats, stale sessions, reconnect storms)
CREATE TABLE fault_alerts (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id        UUID NOT NULL REFERENCES tenants(id),
    station_id       UUID NOT NULL REFERENCES stations(id),
    connector_id     UUID REFERENCES connectors(id),
    kind             TEXT NOT NULL CHECK (kind IN ('fault', 'heartbeat_missed', 'stale_session', 'reconnect_storm')),
    code             TEXT NOT NULL,
    severity         TEXT NOT NULL CHECK (severity IN ('critical', 'major', 'warning')),
    message          TEXT NOT NULL DEFAULT '',
    scope_key        TEXT NOT NULL,          -- station:connector:code, used for grouping
    occurrences      INT  NOT NULL DEFAULT 1,
    opened_at        TIMESTAMPTZ NOT NULL,
    last_occurred_at TIMESTAMPTZ NOT NULL,
    acknowledged_at  TIMESTAMPTZ,
    acknowledged_by  TEXT,
    resolved_at      TIMESTAMPTZ
);
-- At most ONE open alert per scope: this is what groups repeated faults
CREATE UNIQUE INDEX uq_open_alert ON fault_alerts (scope_key) WHERE resolved_at IS NULL;
CREATE INDEX idx_alerts_tenant_opened   ON fault_alerts (tenant_id, opened_at DESC, severity);
CREATE INDEX idx_alerts_station_resolved ON fault_alerts (station_id, resolved_at);

CREATE TABLE audit_logs (
    id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id     UUID NOT NULL,
    actor_id      TEXT NOT NULL,
    action        TEXT NOT NULL,
    resource_type TEXT NOT NULL,
    resource_id   TEXT NOT NULL,
    metadata      JSONB NOT NULL DEFAULT '{}',
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX idx_audit_tenant_time ON audit_logs (tenant_id, created_at DESC);