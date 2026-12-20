# Failure injection results

Only what was actually run is claimed here.

| # | Failure | Result | Evidence |
|---|---|---|---|
| 1 | Hostile OCPP input against the gateway (`go run ./cmd/chaos`) | 17 of 17 scenarios passed. 10 malformed-message cases got a CALLERROR and the connection stayed usable; wrong password and unknown station got HTTP 401; a binary frame closed with 1003; a 70 KB frame closed with 1009; 12 invalid frames closed with 1008; a flood of 300 heartbeats closed with 1008; a normal heartbeat worked afterwards | chaos output, 2026-12-19 |
| 2 | Gateway restarted with 5 simulated stations connected | All 5 stations reconnected within 15 ms of each other (`drops=5`, `connected=5/5`). Not measured under the 50-station load, and the outage duration was not timed | load generator and gateway logs |
| 3 | Kafka outage with a 334-event outbox backlog | Backlog drained to 0 pending after Kafka returned | milestone M4 run |
| 4 | Consumer offsets reset and 625 events replayed | Totals and session counts unchanged (idempotent inbox) | milestone M4 run |
| 5 | Cross-tenant access (15 probes) and RBAC | All probes denied. Runs in CI against real PostgreSQL and Redis | CI run |
| 6 | Session-worker killed under load | **Not run** | n/a |
| 7 | Redis down | Login limiter has an in-memory fallback covered by unit tests; **not re-run in the container stack** | `internal/auth` tests |
| 8 | Two clients accidentally using the same station codes (compose load generator and host simulator) | The gateway superseded the older connection each time (connection generations), the stations reconnected in turn, and the monitor raised five reconnect-storm warnings ("connected 6 times within 5m0s"). After stopping both clients no connection events occurred in a 30 s window | dashboard screenshot, gateway logs, 2026-12-20 |