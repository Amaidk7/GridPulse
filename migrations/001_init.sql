CREATE TABLE tenants (
    id         UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    name       TEXT NOT NULL,
    status     TEXT NOT NULL DEFAULT 'active',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE sites (
    id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id    UUID NOT NULL REFERENCES tenants(id),
    name         TEXT NOT NULL,
    address      TEXT,
    max_power_kw NUMERIC(8,2) NOT NULL CHECK (max_power_kw > 0),
    timezone     TEXT NOT NULL DEFAULT 'UTC',
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE stations (
    id                UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id         UUID NOT NULL REFERENCES tenants(id),
    site_id           UUID NOT NULL REFERENCES sites(id),
    station_code      TEXT NOT NULL,
    vendor            TEXT,
    model             TEXT,
    firmware          TEXT,
    auth_token_hash   TEXT NOT NULL,   -- SHA-256 of the station's password, never the password itself
    last_seen_at      TIMESTAMPTZ,
    connection_status TEXT NOT NULL DEFAULT 'offline'
                      CHECK (connection_status IN ('online', 'offline')),
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, station_code)
);
CREATE INDEX idx_stations_tenant_site ON stations (tenant_id, site_id);

CREATE TABLE connectors (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    station_id       UUID NOT NULL REFERENCES stations(id) ON DELETE CASCADE,
    connector_no     INT NOT NULL CHECK (connector_no > 0),
    status           TEXT NOT NULL DEFAULT 'Unavailable',
    error_code       TEXT NOT NULL DEFAULT 'NoError',
    current_power_kw NUMERIC(8,2) NOT NULL DEFAULT 0,
    UNIQUE (station_id, connector_no)
);
CREATE INDEX idx_connectors_status ON connectors (status);