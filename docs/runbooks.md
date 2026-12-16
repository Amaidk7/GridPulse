# Runbooks

First five minutes for any alert: open the Grafana dashboard "GridPulse Operations", open Prometheus `/alerts`, then read
the logs of the service named in the alert. Commands below use Docker Compose; for Kubernetes replace
`docker compose -f docker-compose.stack.yml logs <svc>` with `kubectl -n gridpulse logs deploy/<svc>` and
`docker compose ... exec postgres psql ...` with `kubectl -n gridpulse exec deploy/postgres -- psql ...`.

Handy SQL prefix: `docker compose -f docker-compose.stack.yml exec postgres psql -U gridpulse -d gridpulse -c "<sql>"`

## ServiceDown
**Means:** Prometheus cannot scrape a service for 30 s.
**Check:** `docker compose -f docker-compose.stack.yml ps -a`; logs of that service (last 50 lines).
**Common causes:** database or Kafka unreachable at startup, bad config, out of memory.
**Fix:** restart the service. If it is `ocpp-gateway`, chargers reconnect on their own (with backoff) and a
`StaleHeartbeats` alert may follow for a few minutes; this is expected.
**Verify:** target is `up` in Prometheus; `ocpp_connections_active` recovers.

## OutboxBacklog
**Means:** events are committed in the database but not yet in Kafka. Charger traffic still works; downstream
consumers and the live dashboard fall behind.
**Check:** `SELECT count(*), min(created_at), max(attempts) FROM outbox_events WHERE published_at IS NULL;`
Is `outbox-publisher` up? Does its log say "kafka produce failed"? Is Kafka healthy?
**Fix:** restore Kafka or the publisher. The backlog drains by itself, in order. Never delete outbox rows by hand.
**Verify:** `outbox_pending` returns to 0.

## ConsumerLagHigh
**Means:** `session-worker` (or another consumer) is behind the end of its topic.
**Check:** is it up; `event_processing_duration_seconds` p95; `db_pool_empty_acquires` for its service; DLQ topic
`gridpulse.dlq.v1` for permanently failing events.
**Fix:** fix the slow dependency (usually the database). Add worker replicas up to the partition count (3).
Replays are safe because the inbox deduplicates.
**Verify:** `kafka_consumer_lag` falls to 0.

## DBPoolSaturated
**Means:** a service uses over 80% of its database connections for a minute.
**Check:** which `service` label; `db_pool_empty_acquires` (callers that had to wait); `db_query_duration_seconds` p99;
long transactions: `SELECT pid, now()-xact_start AS age, state, left(query,80) FROM pg_stat_activity WHERE xact_start IS NOT NULL ORDER BY age DESC LIMIT 10;`
**Fix:** find the slow query or stuck transaction first. If load is simply higher, raise `DB_MAX_CONNS` for that service,
keeping the sum of all services below PostgreSQL `max_connections` (default 100).
**Verify:** acquired connections drop below 80% of max.

## OCPPDisconnectSpike
**Means:** many chargers closed their connection in 5 minutes.
**Check:** gateway restart? `ocpp_policy_closes_total` and `ocpp_auth_failures_total` (credentials rotated, or hostile
traffic); ingress or load balancer idle timeouts for WebSockets.
**Fix:** depends on the cause; if the gateway restarted, wait for reconnects.
**Verify:** `ocpp_connections_active` returns to its normal level.

## StaleHeartbeats
**Means:** stations shown online have not sent a heartbeat for over 90 s.
**Check:** `SELECT station_code, last_seen_at FROM stations WHERE connection_status='online' AND last_seen_at < now() - interval '90 seconds';`
If every station is stale at once, suspect the gateway or the monitor, not the chargers.
**Fix:** a single station: check its network or power on site. The monitor raises its own `heartbeat_missed` alert and resolves it automatically.

## CommandTimeouts
**Means:** remote commands got no reply within 30 s.
**Check:** `SELECT id, status, created_at, error FROM commands ORDER BY created_at DESC LIMIT 20;` Is the station online?
**Note:** commands are sent at most once and a timed-out command is not resent.
**Fix:** confirm the station state, then re-issue the command on purpose.

## LoginFailureSpike
**Means:** more than 20 failed logins in 5 minutes (password guessing, or a client with a wrong password).
**Check:** api logs, search "login failed" and look at `ip`. If every user is blocked at once (429), `TRUSTED_PROXIES`
is probably wrong, so all clients share the proxy's IP.
**Fix:** block the source at the edge; disable a targeted account with `POST /api/v1/users/{id}/disable`.

## HTTPServerErrors
**Means:** the API is returning 5xx.
**Check:** api logs; `/readyz` (database and Redis); did a deployment just happen?
**Fix:** roll back the last change; restore the failing dependency.

## OCPPLatencyHigh
**Means:** p95 handling time for OCPP messages is above 500 ms for 2 minutes.
**Check:** `db_query_duration_seconds` p95/p99 and pool waits (database is the usual cause); CPU throttling
(container limits); log volume. Compare with the baselines in `docs/load-tests/`.
**Fix:** address the slow dependency; if it is load, see DBPoolSaturated.

## FaultRateSpike
**Means:** many connector faults in 5 minutes.
**Check:** `SELECT error_code, count(*) FROM fault_alerts WHERE first_seen_at > now() - interval '15 minutes' GROUP BY 1 ORDER BY 2 DESC;`
Faults grouped under one open alert increase `occurrences` rather than creating new alerts.
**Fix:** usually a site problem (power or hardware), not a software fault; contact the site.