-- Needed so that uuid equality can be part of a GiST exclusion constraint
CREATE EXTENSION IF NOT EXISTS btree_gist;

CREATE TABLE reservations (
    id                UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id         UUID NOT NULL REFERENCES tenants(id),
    connector_id      UUID NOT NULL REFERENCES connectors(id),
    id_tag_hash       TEXT NOT NULL,                 -- which driver's RFID tag may use the slot (hash only)
    requested_by      TEXT NOT NULL,                 -- who made the booking
    start_at          TIMESTAMPTZ NOT NULL,          -- always UTC in storage
    end_at            TIMESTAMPTZ NOT NULL,
    status            TEXT NOT NULL DEFAULT 'active'
                      CHECK (status IN ('active', 'cancelled', 'expired', 'fulfilled')),
    status_reason     TEXT NOT NULL DEFAULT '',
    session_id        UUID REFERENCES charging_sessions(id),
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    status_changed_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (end_at > start_at),

    -- THE invariant: no two live reservations of one connector may overlap in time.
    -- '[)' = start included, end excluded, so back-to-back bookings are allowed.
    CONSTRAINT reservations_no_overlap EXCLUDE USING gist (
        connector_id WITH =,
        tstzrange(start_at, end_at, '[)') WITH &&
    ) WHERE (status IN ('active', 'fulfilled'))
);
CREATE INDEX idx_reservations_connector_start ON reservations (connector_id, start_at);
CREATE INDEX idx_reservations_tenant_start    ON reservations (tenant_id, start_at DESC);
-- for the no-show job
CREATE INDEX idx_reservations_active_start    ON reservations (start_at) WHERE status = 'active';