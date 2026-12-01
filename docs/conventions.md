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

## External systems (Odoo and other ERPs)
- Never reuse or recycle an entity id. ERP links live in the erp-connector's `external_refs`,
  never as columns in other services.
- Events carry a snapshot of the entity plus a `version`, so connectors don't call back.
- Each entity has one system of record per ERP connection. Only that side writes a field.
- Secrets are stored as references (env/Vault names), never as values in a database.

## Actors (users and AI agents)
- An actor is a user, a service or an agent. Agents are Keycloak clients with the `agent` role.
  The gateway forwards `X-Actor-Type` and `X-Agent-ID`.
- Every capability declares a risk level: `read`, `write` (reversible) or `commit`. A `commit`
  called by an agent creates a proposal that a human approves. Services enforce this
  themselves and never rely on the agent's own approval settings.
- Every mutating endpoint accepts `dry_run` and an `Idempotency-Key`.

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
