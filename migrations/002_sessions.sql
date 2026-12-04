-- Stale/late StatusNotification ko pehchanne ke liye
ALTER TABLE connectors ADD COLUMN status_updated_at TIMESTAMPTZ;

-- Audit: har status badlav ka record
CREATE TABLE connector_status_history (
    id           BIGSERIAL PRIMARY KEY,
    connector_id UUID NOT NULL REFERENCES connectors(id) ON DELETE CASCADE,
    station_id   UUID NOT NULL REFERENCES stations(id) ON DELETE CASCADE,
    old_status   TEXT NOT NULL,
    new_status   TEXT NOT NULL,
    error_code   TEXT NOT NULL,
    expected     BOOLEAN NOT NULL,          -- false = unexpected transition, review karo
    occurred_at  TIMESTAMPTZ NOT NULL,      -- charger ne jo time bheja
    recorded_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX idx_status_history_connector
    ON connector_status_history (connector_id, occurred_at DESC);

-- Test RFID tags (sirf hash store hota hai)
CREATE TABLE id_tags (
    tenant_id   UUID NOT NULL REFERENCES tenants(id),
    id_tag_hash TEXT NOT NULL,
    status      TEXT NOT NULL CHECK (status IN ('Accepted', 'Blocked', 'Expired', 'Invalid')),
    expires_at  TIMESTAMPTZ,
    PRIMARY KEY (tenant_id, id_tag_hash)
);

CREATE TABLE charging_sessions (
    id             UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id      UUID NOT NULL REFERENCES tenants(id),
    station_id     UUID NOT NULL REFERENCES stations(id),
    connector_id   UUID NOT NULL REFERENCES connectors(id),
    transaction_id INT GENERATED ALWAYS AS IDENTITY UNIQUE,  -- OCPP wala integer ID
    id_tag_hash    TEXT NOT NULL,
    started_at     TIMESTAMPTZ NOT NULL,
    stopped_at     TIMESTAMPTZ,
    start_wh       INT NOT NULL CHECK (start_wh >= 0),
    stop_wh        INT,
    energy_wh      INT,                                      -- NULL agar meter anomaly ho
    meter_anomaly  BOOLEAN NOT NULL DEFAULT false,
    stop_reason    TEXT,
    status         TEXT NOT NULL CHECK (status IN ('Started', 'Metering', 'Stopped')),
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX idx_sessions_tenant_started ON charging_sessions (tenant_id, started_at DESC);
CREATE INDEX idx_sessions_station_status ON charging_sessions (station_id, status);
-- Ek connector par ek hi time pe ek hi active session ho sakta hai
CREATE UNIQUE INDEX uq_active_session_per_connector
    ON charging_sessions (station_id, connector_id)
    WHERE status IN ('Started', 'Metering');

CREATE TABLE meter_samples (
    id           BIGSERIAL PRIMARY KEY,
    session_id   UUID REFERENCES charging_sessions(id),      -- NULL ho sakta hai
    station_id   UUID NOT NULL REFERENCES stations(id),
    connector_id UUID NOT NULL REFERENCES connectors(id),
    sampled_at   TIMESTAMPTZ NOT NULL,
    measurand    TEXT NOT NULL,
    phase        TEXT NOT NULL DEFAULT '',
    value        NUMERIC(14,3) NOT NULL,
    unit         TEXT NOT NULL,
    anomaly      BOOLEAN NOT NULL DEFAULT false,
    received_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX idx_samples_station_time ON meter_samples (station_id, sampled_at DESC);
CREATE INDEX idx_samples_session_time ON meter_samples (session_id, sampled_at);
-- Duplicate MeterValues ko database khud rok dega
CREATE UNIQUE INDEX uq_meter_sample_dedup
    ON meter_samples (station_id, connector_id, measurand, phase, sampled_at);