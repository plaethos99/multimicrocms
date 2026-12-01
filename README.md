# MultiMicroCMS

A polyglot microservice platform that combines a WordPress-style CMS with Magento-style commerce.
Businesses install **Vertical Packs** (bookshop, marketplace, fashion, bank, chit fund, video,
social…) that switch on services, content types, themes and workflows.

This repository is at **Phase 0: Foundation**. It contains the platform plumbing and one
"hello" service per language. Business features start in Phase 1.

## What's here

```
gateway/                     Go        public entry point: routing, Keycloak JWT, Redis rate limit
services/content-service/    Node.js   NestJS - becomes the CMS (pages, posts, menus)
services/catalog-service/    Java      Spring Boot - becomes catalog / commerce
services/reco-service/       Python    FastAPI - becomes recommendations; consumes events
proto/                       shared contracts (CloudEvents envelope, scopes, identity)
infra/                       docker-compose + Postgres, Redis, Redpanda, Keycloak,
                             OTel collector, Prometheus, Grafana, Loki, Tempo, Alloy
docs/conventions.md          IDs, tenancy, money, events, metrics - read this first
```

| URL | What |
|-----|------|
| http://localhost:8080 | Gateway (`/api/content/*`, `/api/catalog/*`, `/api/reco/*`) |
| http://localhost:3000 | Grafana (dashboard **MultiMicroCMS > Platform Overview**) |
| http://localhost:9090 | Prometheus (targets, alert rules) |
| http://localhost:8180 | Keycloak (realm `multimicrocms`), with `--profile auth` |
| http://localhost:8085 | Redpanda Console (topics, messages), with `--profile tools` |

Local-dev credentials are the defaults in `infra/.env.example` and the seeded users in
`infra/keycloak/realm-multimicrocms.json`. They are for local development only.

## Run it

The default stack has 13 containers and uses about 800 MB, so it fits Docker Desktop's
default 2 GB VM. Every container has a memory cap.

```powershell
docker compose -f infra/docker-compose.yml up -d --build
```

Two parts are opt-in because they need more memory:

| Profile | Adds | Extra RAM |
|---------|------|-----------|
| `auth`  | Keycloak (real logins; without it the gateway serves anonymous traffic with tenant headers) | ~700 MB |
| `tools` | Redpanda Console at http://localhost:8085 | ~150 MB |

```powershell
docker compose -f infra/docker-compose.yml --profile auth --profile tools up -d
```

Before enabling `auth`, raise Docker Desktop's memory to 4 GB or more (Settings → Resources).
On a 2 GB VM the full stack runs out of memory and the Docker engine stops responding.
Without `auth`, Prometheus shows the `keycloak` target as down; that's expected.

The first build downloads base images and Maven/npm/pip dependencies, so it takes a few minutes.

## Try it

**1. One request through four languages.** Go → Node → Java → Python:

```powershell
curl.exe -s http://localhost:8080/api/content/chain
```

Then open Grafana → Explore → **Tempo** → Search, and pick the newest `gateway` trace. It
shows spans from all four services, plus the Postgres query in reco-service. **Platform logs**
on the dashboard links each log line to its trace.

**2. Events via the transactional outbox.**

```powershell
curl.exe -s -X POST http://localhost:8080/api/catalog/demo-events -H "Content-Type: application/json" -d "{}"
```

```powershell
curl.exe -s -X POST http://localhost:8080/api/content/demo-events -H "Content-Type: application/json" -d "{}"
```

The event is written to `outbox_events` in the same transaction as the business change, then
relayed to Redpanda (`catalog.events` / `content.events`). reco-service consumes it
idempotently. The consumer span joins the producer's trace. You can see:
- the message in Redpanda Console;
- the "events published vs consumed" panel in Grafana;
- `events_seen_for_tenant` going up in `/api/reco/recommendations?product_id=x`.

**3. Authentication** (needs `--profile auth`). `AUTH_MODE=optional` (the default) accepts
anonymous calls but rejects bad tokens. To get a token for the seeded `demo-admin` user through the dev-only `dev-cli`
client, use the password stored in the realm file:

```powershell
$tok = (Invoke-RestMethod -Method Post -Uri http://localhost:8180/realms/multimicrocms/protocol/openid-connect/token -Body @{ grant_type='password'; client_id='dev-cli'; username='demo-admin'; password=(Get-Content infra/keycloak/realm-multimicrocms.json | ConvertFrom-Json).users[0].credentials[0].value }).access_token
```

```powershell
Invoke-RestMethod http://localhost:8080/api/whoami -Headers @{ Authorization = "Bearer $tok" }
```

Set `AUTH_MODE=required` in `infra/.env` to reject anonymous requests.

## Tests

```powershell
cd gateway; go test ./...
```

```powershell
cd services/content-service; npm ci; npm test
```

```powershell
cd services/reco-service; python -m unittest discover -s tests -t .
```

The catalog service's tests run inside its Docker build (`mvn package`) and in CI.

## Roadmap

The full design is in [docs/PLAN.md](docs/PLAN.md): packs, building blocks, tables, Odoo ERP
integration and AI-agent (MCP) integration.

| Phase | Scope |
|-------|-------|
| **0** ✅ | Foundation: gateway, 4-language services, outbox/inbox, Keycloak, full observability |
| 1 | Pack engine + CMS (tenants, content types, attribute definitions, Next.js admin/storefront), Postgres RLS, gRPC; capability registry and read-only MCP tools |
| 2 | Commerce: catalog, inventory, cart, order, payment, search → `bookshop` pack; Odoo connector v1; agent write tools with approvals |
| 3 | Marketplace + ledger → `fashion`, `electronics`; ledger ↔ Odoo accounting; move to Kubernetes/Helm |
| 4+ | Social, booking, subscriptions, media, geo/dispatch, gaming, then regulated finance |
