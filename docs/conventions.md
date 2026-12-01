# Platform conventions

These are the Phase 0 decisions every service follows, whatever its language. They are
expensive to change later, so change them deliberately.

## Identifiers
- Primary keys are **UUIDv7** (RFC 9562), generated in the application. They sort by creation
  time, so B-tree indexes stay compact. Each service has a tiny dependency-free `uuid7` helper.

## Multi-tenancy
- Every business row carries `tenant_id UUID NOT NULL`.
- The gateway resolves the tenant (JWT `tenant_id` claim > `X-Tenant-ID` header for anonymous
  storefront traffic > `DEFAULT_TENANT_ID`) and forwards it as `X-Tenant-ID`. Client-sent
  `X-Tenant-ID`, `X-User-ID`, `X-User-Roles` and `X-Request-ID` are always overwritten.
- Phase 1 adds Postgres row-level security keyed on `current_setting('app.tenant_id')`.

## Money
- Amounts are integers in minor units (`BIGINT` / `NUMERIC(38,0)`) plus an ISO-4217 or asset
  code (`INR`, `USD`, `BTC` in satoshis). Never floating point.

## Databases
- One database and one login role per service (`<name>_db` / `<name>_svc`). A service never
  connects to another service's database.
- Migrations are forward-only SQL files: Flyway (`V1__*.sql`) in Spring, `migrations/NNN_*.sql`
  with a small advisory-locked runner in Node and Python.

## Events
- Written with the **transactional outbox** (`outbox_events` table, identical schema everywhere)
  in the same transaction as the business change, then relayed to Kafka (Redpanda) with
  `FOR UPDATE SKIP LOCKED`. Delivery is at-least-once.
- Envelope: **CloudEvents 1.0**, structured JSON (`proto/multimicrocms/platform/v1/event.proto`).
  `type` = `com.multimicrocms.<service>.<entity>.<verb>.v<N>`.
- Kafka key = aggregate id (per-entity ordering). Topic = `<service>.events`.
- The W3C `traceparent` is stored with the outbox row and sent as a Kafka header, so consumer
  spans join the producer's trace.
- Consumers are idempotent: they record `event_id` in `processed_events` in the same
  transaction as their side effects (inbox pattern) and commit offsets afterwards.

## APIs
- Public traffic enters only through the Go gateway at `/api/<service>/...`; the gateway strips
  `/api`, so services serve `/<service>/...`.
- Service-to-service: HTTP/JSON in Phase 0, gRPC (contracts in `proto/`) from Phase 1.
- Every service exposes `GET /healthz` (liveness) and `GET /readyz` (dependencies).
  Spring uses `/actuator/health/{liveness,readiness}`.

## Observability
| Signal  | How | Where |
|---------|-----|-------|
| Metrics | Prometheus scrape of `/metrics` (`/actuator/prometheus` in Spring) | Prometheus -> Grafana |
| Traces  | OpenTelemetry SDK -> OTLP -> otel-collector | Tempo |
| Logs    | JSON lines on stdout, with `trace_id` (`traceId` in Spring) | Alloy -> Loki |

Required metrics, identical names in every language:
- `http_server_requests_seconds{method,uri,status}` histogram, where `uri` is the route
  template and never the raw path.
- `outbox_pending_events` gauge and `outbox_published_total` counter.
