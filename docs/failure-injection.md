# Failure injection results

| # | Failure | How injected | Expected | Observed (my numbers) | Evidence |
|---|---|---|---|---|---|
| 1 | Malformed / oversized / flood frames | `go run ./cmd/chaos` | rejected, connection policy applied, server healthy | | chaos output |
| 2 | Gateway killed under load (100 stations) | Stop-Process, restart after 10 s | stations reconnect, no stuck sessions | outage p50/p95/max: | docs/load-tests/... |
| 3 | Kafka stopped for 30 s under load | docker compose stop kafka | outbox grows, stations unaffected, backlog drains | peak pending: , drain time: | docs/load-tests/... |
| 4 | Session-worker killed 3 times | Stop-Process | no double counting | from_events = from_projection = | SQL output |
| 5 | Redis down | (M9a-1) | login limiter falls back | | M9a-1 test |
| 6 | Cross-tenant probes | (M9a-2) | 404 on all 15 | | go test output |