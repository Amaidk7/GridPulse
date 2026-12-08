-- Dev/test data for the cross-tenant isolation tests. Fixed ids, safe to run many times.
INSERT INTO tenants (id, name)
VALUES ('bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb', 'Tenant B (isolation test)')
ON CONFLICT DO NOTHING;

INSERT INTO sites (id, tenant_id, name, address, max_power_kw, timezone) VALUES
 ('bbbbbbbb-0000-0000-0000-000000000001', 'bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb',
  'B Site', 'Mumbai', 100, 'Asia/Kolkata')
ON CONFLICT DO NOTHING;

-- CP-DEL-001 here has the SAME code as tenant A's station on purpose
INSERT INTO stations (id, tenant_id, site_id, station_code, vendor, model, auth_token_hash) VALUES
 ('bbbbbbbb-0000-0000-0000-0000000000a1', 'bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb',
  'bbbbbbbb-0000-0000-0000-000000000001', 'CP-B-001', 'B Vendor', 'B-1',
  encode(sha256('secretB-one'::bytea), 'hex')),
 ('bbbbbbbb-0000-0000-0000-0000000000a2', 'bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb',
  'bbbbbbbb-0000-0000-0000-000000000001', 'CP-DEL-001', 'B Vendor', 'B-2',
  encode(sha256('secretB-two'::bytea), 'hex'))
ON CONFLICT DO NOTHING;

INSERT INTO connectors (id, station_id, connector_no) VALUES
 ('bbbbbbbb-0000-0000-0000-0000000000c1', 'bbbbbbbb-0000-0000-0000-0000000000a1', 1),
 ('bbbbbbbb-0000-0000-0000-0000000000c2', 'bbbbbbbb-0000-0000-0000-0000000000a1', 2),
 ('bbbbbbbb-0000-0000-0000-0000000000c3', 'bbbbbbbb-0000-0000-0000-0000000000a2', 1)
ON CONFLICT DO NOTHING;

INSERT INTO id_tags (tenant_id, id_tag_hash, status, priority) VALUES
 ('bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb', encode(sha256('TAG-B-1'::bytea), 'hex'), 'Accepted', 1)
ON CONFLICT DO NOTHING;

-- A finished session (not active, so the monitor and smart-charging workers ignore it)
INSERT INTO charging_sessions (id, tenant_id, station_id, connector_id, id_tag_hash,
                               started_at, stopped_at, start_wh, stop_wh, energy_wh, stop_reason, status)
VALUES ('bbbbbbbb-0000-0000-0000-0000000000d1', 'bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb',
        'bbbbbbbb-0000-0000-0000-0000000000a1', 'bbbbbbbb-0000-0000-0000-0000000000c1',
        encode(sha256('TAG-B-1'::bytea), 'hex'),
        now() - interval '2 hours', now() - interval '1 hour', 0, 5000, 5000, 'Local', 'Stopped')
ON CONFLICT DO NOTHING;

-- An OPEN alert (used to test cross-tenant acknowledge)
INSERT INTO fault_alerts (id, tenant_id, station_id, connector_id, kind, code, severity, message,
                          scope_key, opened_at, last_occurred_at)
VALUES ('bbbbbbbb-0000-0000-0000-0000000000e1', 'bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb',
        'bbbbbbbb-0000-0000-0000-0000000000a1', 'bbbbbbbb-0000-0000-0000-0000000000c1',
        'fault', 'GroundFailure', 'critical', 'tenant B secret fault',
        'bbbbbbbb-0000-0000-0000-0000000000a1:bbbbbbbb-0000-0000-0000-0000000000c1:GroundFailure',
        now(), now())
ON CONFLICT DO NOTHING;

INSERT INTO commands (id, tenant_id, station_id, command_type, request_payload, status,
                      requested_by, error, finished_at, timeout_at)
VALUES ('bbbbbbbb-0000-0000-0000-0000000000f1', 'bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb',
        'bbbbbbbb-0000-0000-0000-0000000000a1', 'RemoteStopTransaction',
        '{"transactionId": 1}', 'timed_out', 'seed', 'seed', now(), now())
ON CONFLICT DO NOTHING;

-- A far-future active reservation
INSERT INTO reservations (id, tenant_id, connector_id, id_tag_hash, requested_by, start_at, end_at)
VALUES ('bbbbbbbb-0000-0000-0000-000000000051', 'bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb',
        'bbbbbbbb-0000-0000-0000-0000000000c2', encode(sha256('TAG-B-1'::bytea), 'hex'),
        'seed', '2099-01-01T10:00:00Z', '2099-01-01T11:00:00Z')
ON CONFLICT DO NOTHING;