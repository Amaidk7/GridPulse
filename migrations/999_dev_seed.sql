INSERT INTO tenants (id, name)
VALUES ('11111111-1111-1111-1111-111111111111', 'Demo Tenant');

INSERT INTO sites (id, tenant_id, name, address, max_power_kw, timezone)
VALUES ('22222222-2222-2222-2222-222222222222',
        '11111111-1111-1111-1111-111111111111',
        'Delhi Demo Site', 'Connaught Place, New Delhi', 150, 'Asia/Kolkata');

-- 10 stations: CP-DEL-001 ... CP-DEL-010, all with dev password "secret123"
INSERT INTO stations (tenant_id, site_id, station_code, auth_token_hash)
SELECT '11111111-1111-1111-1111-111111111111'::uuid,
       '22222222-2222-2222-2222-222222222222'::uuid,
       'CP-DEL-' || lpad(n::text, 3, '0'),
       encode(sha256('secret123'::bytea), 'hex')
FROM generate_series(1, 10) AS n;

-- 2 connectors per station
INSERT INTO connectors (station_id, connector_no)
SELECT s.id, c FROM stations s CROSS JOIN generate_series(1, 2) AS c
WHERE s.tenant_id = '11111111-1111-1111-1111-111111111111'
ON CONFLICT DO NOTHING;



-- Test RFID tags: TAG-DRIVER-1 chalega, TAG-BLOCKED refuse hoga
INSERT INTO id_tags (tenant_id, id_tag_hash, status) VALUES
 ('11111111-1111-1111-1111-111111111111', encode(sha256('TAG-DRIVER-1'::bytea), 'hex'), 'Accepted'),
 ('11111111-1111-1111-1111-111111111111', encode(sha256('TAG-BLOCKED'::bytea), 'hex'), 'Blocked');



 
-- Fleet/VIP tag with higher priority (used by the priority policy)
INSERT INTO id_tags (tenant_id, id_tag_hash, status, priority) VALUES
 ('11111111-1111-1111-1111-111111111111', encode(sha256('TAG-VIP'::bytea), 'hex'), 'Accepted', 5);