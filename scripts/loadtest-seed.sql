-- Load-test database mein 1000 stations (CP-LT-0001...) banata hai, CP-DEL-001 ko template maan kar.
-- Same password (secret123) aur same tenant/site. Sirf gridpulse_loadtest database mein chalao.
CREATE TEMP TABLE st_tmpl AS
  SELECT s.*, n AS lt_n
  FROM stations s CROSS JOIN generate_series(1, 1000) AS n
  WHERE s.station_code = 'CP-DEL-001';
UPDATE st_tmpl SET id = gen_random_uuid(), station_code = 'CP-LT-' || lpad(lt_n::text, 4, '0');
ALTER TABLE st_tmpl DROP COLUMN lt_n;
INSERT INTO stations SELECT * FROM st_tmpl;

-- Har nayi station ke liye CP-DEL-001 ke connectors ki copy
CREATE TEMP TABLE c_tmpl AS
  SELECT c.*, s.id AS new_station_id
  FROM connectors c
  JOIN stations t ON t.id = c.station_id AND t.station_code = 'CP-DEL-001'
  CROSS JOIN stations s
  WHERE s.station_code LIKE 'CP-LT-%';
UPDATE c_tmpl SET id = gen_random_uuid(), station_id = new_station_id;
ALTER TABLE c_tmpl DROP COLUMN new_station_id;
INSERT INTO connectors SELECT * FROM c_tmpl;

SELECT count(*) AS load_test_stations FROM stations WHERE station_code LIKE 'CP-LT-%';