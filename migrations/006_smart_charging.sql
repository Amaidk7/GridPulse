-- Charger's hardware limit (the "charger_limit_kw" of the allocation formula)
ALTER TABLE connectors ADD COLUMN max_power_kw NUMERIC(8,2) NOT NULL DEFAULT 22 CHECK (max_power_kw > 0);

-- Driver/fleet priority comes from the RFID tag (higher = bigger share under the priority policy)
ALTER TABLE id_tags ADD COLUMN priority INT NOT NULL DEFAULT 1 CHECK (priority BETWEEN 1 AND 10);

CREATE TABLE site_power_policies (
    site_id          UUID PRIMARY KEY REFERENCES sites(id) ON DELETE CASCADE,
    policy           TEXT NOT NULL DEFAULT 'equal_share' CHECK (policy IN ('equal_share', 'priority')),
    non_ev_load_kw   NUMERIC(8,2) NOT NULL DEFAULT 0 CHECK (non_ev_load_kw >= 0),
    min_charge_kw    NUMERIC(8,2) NOT NULL DEFAULT 4.2 CHECK (min_charge_kw >= 0),  -- 6 A x 3 phases x 230 V ~ 4.1 kW
    vehicle_limit_kw NUMERIC(8,2) NOT NULL DEFAULT 22 CHECK (vehicle_limit_kw > 0), -- assumption: OCPP 1.6 does not tell us
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_by       TEXT NOT NULL DEFAULT 'system'
);
INSERT INTO site_power_policies (site_id) SELECT id FROM sites ON CONFLICT DO NOTHING;

-- Latest allocation per active session (what the algorithm decided + what we told the station)
CREATE TABLE power_allocations (
    session_id         UUID PRIMARY KEY REFERENCES charging_sessions(id) ON DELETE CASCADE,
    site_id            UUID NOT NULL REFERENCES sites(id),
    tenant_id          UUID NOT NULL REFERENCES tenants(id),
    requested_w        BIGINT NOT NULL,
    allocated_w        BIGINT NOT NULL,
    constrained        BOOLEAN NOT NULL,
    reason             TEXT NOT NULL DEFAULT '',
    profile_sent_w     BIGINT,                              -- last limit we commanded (NULL = never)
    profile_command_id UUID REFERENCES commands(id),
    calculated_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX idx_power_alloc_site ON power_allocations (site_id);

-- Latest totals per site (calculated_at also tells you whether the worker is alive)
CREATE TABLE site_power_snapshots (
    site_id              UUID PRIMARY KEY REFERENCES sites(id) ON DELETE CASCADE,
    limit_w              BIGINT NOT NULL,
    non_ev_load_w        BIGINT NOT NULL,
    available_w          BIGINT NOT NULL,
    allocated_w          BIGINT NOT NULL,
    active_sessions      INT NOT NULL,
    constrained_sessions INT NOT NULL,
    policy               TEXT NOT NULL,
    calculated_at        TIMESTAMPTZ NOT NULL
);