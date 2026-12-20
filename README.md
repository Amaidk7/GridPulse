# GridPulse

EV-charging network management platform (a CSMS) in Go: an OCPP 1.6-J gateway, an event pipeline
(transactional outbox to Kafka), smart charging, reservations, a live React dashboard and multi-tenant RBAC.

<!-- Add this badge only once the workflow is green:
[![ci](https://github.com/Amaidk7/GridPulse/actions/workflows/ci.yml/badge.svg)](https://github.com/Amaidk7/GridPulse/actions/workflows/ci.yml)
-->

> **Scope.** Built and tested against **simulated chargers** (a simulator and a load generator in this repo), not real
> hardware. It implements an OCPP 1.6-J **subset**: BootNotification, Heartbeat, StatusNotification, Authorize,
> StartTransaction, MeterValues, StopTransaction, plus RemoteStart/RemoteStop and SetChargingProfile (TxProfile) from the server.

## Architecture

```mermaid
flowchart LR
  C[Chargers / simulator] -- "OCPP 1.6-J over WebSocket" --> G[ocpp-gateway]
  G -- "business change + outbox row, one transaction" --> PG[(PostgreSQL)]
  PG -- outbox rows --> P[outbox-publisher]
  P --> K[[Kafka]]
  K --> W[session-worker]
  W --> PG
  K --> L[live-gateway]
  L -- SSE --> UI[React dashboard]
  UI -- REST --> A[api]
  A --> PG
  A -. "commands table (polled)" .-> G
  A --> R[(Redis: login rate limit)]
  M[monitor] --> PG
  S[smart-charging] --> PG
```

Key decisions (each one is covered by tests or a measured experiment, see below):

- **Transactional outbox + idempotent consumers.** An event is written in the same database transaction as the change
  that caused it, and published to Kafka afterwards. Consumers deduplicate through an inbox table. Delivery is
  **at-least-once with idempotency, not exactly-once**.
- **Connection generations.** A reconnecting station supersedes its old socket; the old connection cannot mark the
  station offline.
- **Commands are persisted** (pending, sent, accepted/rejected/failed/timed_out) and sent at-most-once. An accepted
  CALLRESULT is not proof that the charger acted; `confirmed_at` is set only when the effect is observed.
- **Smart charging** uses an integer-watt allocator with an invariant (the sum never exceeds the site limit),
  checked by property tests and a fuzz test.
- **Reservations** are race-free through a PostgreSQL exclusion constraint on a time range, not application locks.
- **Multi-tenant isolation** is enforced in the application layer on every query and guarded by cross-tenant integration tests.

## Quick start (Docker Compose, everything in containers)

Requires Docker with Compose. About 3 GB of RAM.

```bash
git clone https://github.com/Amaidk7/GridPulse.git && cd GridPulse
docker compose -f docker-compose.stack.yml up -d --build

# create the first user (demo tenant)
GP_PASSWORD='choose-a-password' docker compose -f docker-compose.stack.yml \
  --profile tools run --rm -e GP_PASSWORD admin create-user -email admin@demo.test -role tenant_admin

# demo traffic: 5 simulated stations that start and stop charging sessions
docker compose -f docker-compose.stack.yml --profile demo up -d loadtest
```

| URL | What |
|---|---|
| http://localhost:8088 | Dashboard (log in with the user above) |
| http://localhost:3000 | Grafana (dashboard "GridPulse Operations") |
| http://localhost:9090 | Prometheus (metrics, alert rules) |
| http://localhost:16686 | Jaeger (traces: OCPP message, outbox, Kafka, consumer, live fan-out) |
| ws://localhost:9000/ocpp/{station} | OCPP endpoint for chargers (HTTP Basic: station code + password) |

Stop with `docker compose -f docker-compose.stack.yml --profile "*" down` (add `-v` to delete data).
The compose stack uses development credentials and seed data; it is not a production deployment.

## API examples

Mutating requests need the header `X-Requested-With: gridpulse` (CSRF protection) and the session cookie.

```bash
BASE=http://localhost:8088/api/v1
H='X-Requested-With: gridpulse'

# log in (cookie jar)
curl -s -c jar -H "$H" -H 'Content-Type: application/json' \
  -d '{"email":"admin@demo.test","password":"choose-a-password"}' $BASE/auth/login

# fleet overview: station counts, active sessions, open alerts, site power
curl -s -b jar $BASE/overview


 (take transaction_id from GET /sessions?status=Metering)
curl -s -b jar -H "$H" -H 'Content-Type: application/json' \
  -d '{"type":"RemoteStopTransaction","transaction_id":123,"reason":"operator_requested"}' \
  $BASE/stations/CP-DEL-001/commands

# reserve a connector (a second, overlapping reservation returns 409)
curl -s -b jar -H "$H" -H 'Content-Type: application/json' \
  -d '{"station_code":"CP-DEL-001","connector_no":1,"id_tag":"TAG-DRIVER-1","start_at":"2027-01-01T10:00:00Z","end_at":"2027-01-01T11:00:00Z"}' \
  $BASE/reservations
```

Other endpoints: `/stations`, `/stations/{code}`, `/stations/{code}/events` (timeline), `/sessions`, `/alerts` and
`POST /alerts/{id}/acknowledge`, `/sites/{id}/power`, `PUT /sites/{id}/power-policy`, `/commands/{id}`,
`/connectors/availability`, `/users`, `/audit-logs`, and the SSE stream `GET /stream`.

## Tests

```bash
# Postgres 16 + Redis, migrations with dev seed
DATABASE_URL=postgres://gridpulse:gridpulse_dev@localhost:5432/gridpulse?sslmode=disable go run ./cmd/migrate -seed
DATABASE_URL=... REDIS_ADDR=localhost:6379 go test -race ./...

# fuzz the power allocator
go test ./internal/smartcharging -fuzz FuzzAllocate -fuzztime 30s

# hostile OCPP input: malformed, oversized, binary, flood (against a running gateway)
go run ./cmd/chaos
```

CI (`.github/workflows/ci.yml`) runs gofmt, vet, `-race` tests against real Postgres and Redis, staticcheck,
govulncheck, the frontend typecheck/build/audit, image builds with a Trivy scan, and strict Kubernetes manifest validation.

## Measured results

Numbers come from `docs/load-tests/` (one report per run, with the machine, settings and exact command).
Single laptop, loopback network, simulated stations.

| Stations | Throughput | Latency p95 / p99 (station round trip) | Notes |
|---|---|---|---|
| _fill in from your reports_ | | | |

Failure-injection results (gateway killed under load, Kafka stopped, consumer killed, hostile frames) are in
[`docs/failure-injection.md`](docs/failure-injection.md).

## Operations

- Alert rules: `deploy/prometheus/alerts.yml`. What to do for each alert: [`docs/runbooks.md`](docs/runbooks.md).
- Metrics, tracing and the dashboard: Prometheus, Grafana and OpenTelemetry through Jaeger.
- Kubernetes manifests: `deploy/k8s/` (`kubectl apply -k deploy/k8s`; see the header comments in each file).
  The OCPP gateway, publisher, monitor and smart-charging run as a **single replica** by design (see limitations).
- 5-minute demo: [`docs/demo-script.md`](docs/demo-script.md).

## Security model

Passwords hashed with bcrypt (cost 12); session tokens stored only as SHA-256 hashes; roles `tenant_admin`,
`site_manager`, `support_engineer`, `operator` with a permission matrix; CSRF header on mutations; login rate limit
(Redis, with an in-memory fallback); charger credentials stored as hashes and rotatable/revocable; RFID tags never
stored or logged in clear text; `X-Forwarded-For` honoured only from explicitly trusted proxies (`TRUSTED_PROXIES`);
containers run as non-root with a read-only filesystem and no Linux capabilities; the OCPP endpoint applies message-rate,
invalid-frame and frame-size limits.

## Known limitations

- Simulated chargers only; OCPP 1.6-J subset; no ReserveNow, firmware management, or OCPP 2.0.1.
- Delivery is at-least-once plus idempotency, not exactly-once. Kafka is a single broker; there is no DLQ replay tool.
- The gateway keeps its station registry in memory, so it runs as one instance. Scaling it needs a shared registry
  (for example Redis) and command routing by gateway. The outbox publisher also assumes a single instance for ordering.
- Smart charging is a policy for the CSMS, not electrical protection. Vehicle limits and non-EV load are assumptions,
  and there is a short overshoot (about 5 to 10 s) before the first charging profile is applied.
- Reservations are enforced at the CSMS only; a session that started before a reservation window can run into it.
- Tenant isolation is checked in application code and tested; PostgreSQL row-level security is not used.
- No password reset or MFA. Users are created by CLI or by an admin in the UI. The audit log is not tamper-proof.
- The Kubernetes manifests were validated with kubeconform; infrastructure there (Postgres, Redis, Kafka) is
  development-grade with no persistence, secrets are created by hand, and there is no TLS issuance or CD pipeline.
- Load-test numbers are from one machine and do not predict production capacity.

## Repository layout

`cmd/` services and tools (api, ocpp-gateway, live-gateway, outbox-publisher, session-worker, monitor, smart-charging,
migrate, admin, simulator, loadtest, chaos) · `internal/` packages · `migrations/` SQL (embedded into `cmd/migrate`) ·
`frontend/` React + TypeScript · `deploy/` Prometheus, Grafana, Kubernetes · `docs/` runbooks, load tests, demo script.

- Frontend dev tooling (vite/esbuild, used only by `npm run dev`) has an advisory whose fix is a major upgrade (vite 8).
  It is not part of the production image, and CI audits production dependencies only.
  - The "Simulator" page of the dashboard only works in the development setup (host simulator started with
  `-control 127.0.0.1:9100`, frontend served by `npm run dev`). In the container stack it returns a clear 501.