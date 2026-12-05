CREATE TABLE commands (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id        UUID NOT NULL REFERENCES tenants(id),
    station_id       UUID NOT NULL REFERENCES stations(id),
    command_type     TEXT NOT NULL,
    request_payload  JSONB NOT NULL,           -- exact OCPP payload (idTag is removed once sent)
    status           TEXT NOT NULL CHECK (status IN
                       ('pending', 'sent', 'accepted', 'rejected', 'timed_out', 'failed')),
    requested_by     TEXT NOT NULL,
    message_id       TEXT,                     -- OCPP message id used to match the station's reply
    response_payload JSONB,
    error            TEXT,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    sent_at          TIMESTAMPTZ,
    response_at      TIMESTAMPTZ,              -- when the station replied
    finished_at      TIMESTAMPTZ,              -- when the command reached a final status
    confirmed_at     TIMESTAMPTZ,              -- when the effect was actually observed (e.g. StopTransaction)
    timeout_at       TIMESTAMPTZ NOT NULL
);
CREATE INDEX idx_commands_pending ON commands (station_id, created_at) WHERE status = 'pending';
CREATE INDEX idx_commands_active_timeout ON commands (timeout_at) WHERE status IN ('pending', 'sent');
CREATE UNIQUE INDEX uq_commands_message ON commands (station_id, message_id) WHERE message_id IS NOT NULL;
CREATE INDEX idx_commands_station_created ON commands (station_id, created_at DESC);