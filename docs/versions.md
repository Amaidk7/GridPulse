# Versions

Recorded on 2026-12-20. The source of truth is `go.mod`, `frontend/package-lock.json` and the Dockerfiles.

## Runtime
- Go: go1.27.5 (local, CI and image builds)
- PostgreSQL: postgres:16-alpine
- Redis: redis:7-alpine
- Kafka: apache/kafka:3.9.0 (KRaft, single broker)
- Node: 22 (node:22-alpine in the image build; v22.18.0 with npm 11.7.0 on the development machine)

## Go libraries
- franz-go: v1.22.4
- golang.org/x/net: v0.64.0
- golang.org/x/crypto: v0.60.0
- github.com/jackc/pgx/v5: v5.13.0
- github.com/gorilla/websocket: v1.5.3
- github.com/redis/go-redis/v9: v9.24.1
- github.com/prometheus/client_golang: v1.25.0
- go.opentelemetry.io/otel: v1.48.0

## Frontend
- React 18.3.1
- Vite 5.4.21
- TypeScript ~5.6.3
- react-router-dom 7.18.8
- @tanstack/react-query 5.108.6
- recharts 2.15.4

## Container base images
- Go services: build stage golang:1.27.5-alpine, runtime gcr.io/distroless/static-debian12:nonroot
- Frontend: build stage node:22-alpine, runtime nginxinc/nginx-unprivileged:stable-alpine-slim, with `apk add --upgrade nginx`
  (nginx 1.30.9 on Alpine 3.24 at build time)

## Observability
- Prometheus: prom/prometheus:v2.55.1
- Grafana: grafana/grafana:11.3.0
- Jaeger: jaegertracing/all-in-one:1.62.0

## CI tooling
- staticcheck (honnef.co/go/tools): v0.8.2 locally, CI installs the latest
- govulncheck (golang.org/x/vuln): v1.11.0 locally, CI installs the latest
- kubeconform: v0.6.7
- Trivy: 0.70.0 through aquasecurity/trivy-action v0.36.0