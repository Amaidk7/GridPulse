# 5-minute demo

Setup before you start (not part of the 5 minutes): stack running, admin user created. For the demo use the real
simulator, not the compose `loadtest` container: the simulator obeys RemoteStop and charging profiles, the load generator
only answers "Accepted". Stop the load generator (`docker compose -f docker-compose.stack.yml --profile demo stop loadtest`)
and run `go run ./cmd/simulator -count 5 -heartbeat 5s -session-every 5s -charge-time 60s` on the host. Open four tabs: dashboard (8088), Grafana (3000), Jaeger (16686), Prometheus alerts (9090/alerts).

**1. Live dashboard (45 s).** Overview page: five stations online, sessions starting and stopping, energy counters moving.
Say: "Chargers talk OCPP 1.6-J over WebSocket. Every state change is written to PostgreSQL together with an outbox event,
published to Kafka, and pushed to this page over SSE. The header shows when the stream stalls."

**2. One station (45 s).** Open a station, show its connectors, the session list and the event timeline.
Say: "Status changes are recorded with an expected/unexpected flag, so odd transitions are kept and flagged, not rejected."

**3. Remote command (30 s).** On a running session, press Stop. Show the command going pending, sent, accepted and then confirmed.
Say: "An accepted reply only means the charger said yes. `confirmed_at` is set when the stop is actually observed."

**4. Smart charging (45 s).** Power page: lower the site limit and show the allocation per session change.
Say: "An integer-watt allocator guarantees the sum never exceeds the site limit; it is checked by property tests and a fuzz test."

**5. Reservation race (30 s).** Create a reservation, then an overlapping one: it is refused.
Say: "A PostgreSQL exclusion constraint on a time range decides this, so even concurrent requests cannot double-book."

**6. Failure (60 s).** In a terminal: `docker compose -f docker-compose.stack.yml stop kafka`. In Grafana, outbox backlog grows while
chargers keep working. In Prometheus alerts, `OutboxBacklog` goes firing. Then `docker compose -f docker-compose.stack.yml start kafka`
and watch the backlog drain to 0.
Say: "Because events are in the same transaction as the business change, nothing is lost when Kafka is down."

**7. Trace (30 s).** In Jaeger open an `ocpp.StopTransaction` trace: gateway, publisher, consumer and live fan-out in one trace.

**8. Tenant isolation (optional, 30 s).** Create a user for the second dev tenant
(`admin create-user -tenant bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb -email admin@tenant-b.test -role tenant_admin`), log in, and show that
it sees only its own station.

Do not claim: exactly-once delivery, real hardware testing, or production capacity.