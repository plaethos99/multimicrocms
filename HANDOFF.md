# Handoff

Where the project stands, how to get it running on a new machine, and what comes next.
Read this, then [docs/PLAN.md](docs/PLAN.md) (the full design and roadmap, including the Odoo
and AI-agent integrations), [README.md](README.md) and [docs/conventions.md](docs/conventions.md).

## The idea

MultiMicroCMS combines a WordPress-style CMS with Magento-style commerce. A business installs
a **Vertical Pack** (bookshop, marketplace, fashion, real estate, building materials, baby goods,
bank, chit fund, stocks, crypto, reading, video streaming, gaming, social, …). The pack switches
on services, content types, attributes, themes and workflows, the way a WordPress theme or
plugin configures a site.

Design decisions made so far:

| Topic | Decision |
|-------|----------|
| Packs | A declarative `pack.yaml`. A **base pack** (e.g. `commerce`) plus **overlay packs** (e.g. `fashion` adds size/colour variants and returns). Packs compose platform building blocks; they never fork services. |
| Languages | Go for the edge (gateway, later realtime/dispatch). Java/Spring for transactional domains (catalog, orders, ledger). Node/NestJS for content and the BFF. Python for recommendations, search ranking and ML. Next.js frontend in Phase 1. |
| Database | **PostgreSQL**, one database per service. JSONB replaces Magento's EAV tables. Typed `attribute_definitions` (like `eav_attribute`) validate the JSONB. WordPress's `posts`/`postmeta`/`terms` become typed content entries with JSONB fields. Redis for cache and rate limits. OpenSearch is planned for search, ClickHouse for analytics. |
| Money | Integer minor units. Finance packs go through a double-entry ledger service that only allows appends. |
| Scopes | Magento-style: tenant → website → store → store view (locale/currency). |
| Events | Transactional outbox → Kafka (Redpanda locally) with CloudEvents envelopes; consumers use an inbox table for idempotency. |
| Observability | OpenTelemetry → Tempo (traces), Prometheus (metrics), Alloy → Loki (logs), Grafana. |

## Status: Phase 0 done

Phase 0 was verified end to end on the original machine:

- `GET /api/content/chain` goes gateway (Go) → content (Node) → catalog (Java) → reco (Python)
  and returns 200. Tempo shows a single trace with spans from all four services.
- Each service writes events through the outbox to Kafka. reco-service consumes them
  idempotently. The consumer span joins the producer's trace across Kafka.
- An invalid JWT gets 401. The Redis rate-limit headers are present.
- All Prometheus targets are up (except `keycloak` without `--profile auth`). Loki receives
  logs from every container. The Grafana dashboard **Platform Overview** shows data.
- Unit tests pass: gateway (5), content (3), reco (3), and catalog (run in `mvn package`).

**Not verified:** a real Keycloak login (`--profile auth`). The original machine's Docker VM
had 2 GB, which isn't enough for Keycloak. The realm, clients, seeded users and the gateway's
JWKS validation are in place, but nobody has fetched a token and called `/api/whoami` yet.
Do that first on the new machine: see README, "Try it", step 3.

## Setting up the new machine

Prerequisites:
- Git, and Docker Desktop with **4 GB or more** of memory (Settings → Resources).
- Only needed to run the tests outside Docker: Go 1.23+, Node 20, Python 3.12, Java 21 + Maven.

```powershell
git clone https://github.com/plaethos99/multimicrocms.git
```

```powershell
cd multimicrocms
```

```powershell
docker compose -f infra/docker-compose.yml --profile auth --profile tools up -d --build
```

The first build takes several minutes. Then work through the "Try it" section of the README.

Gotchas from the first machine:
- **Docker memory.** Redpanda takes nearly all of the VM's RAM unless capped. It's capped at
  512M now, and every container has a `mem_limit`. With a 2 GB VM, leave out `--profile auth`.
  The symptom of running out: requests hang, and `docker stats` and `docker info` stop responding.
- **Hyper-V backend.** Docker Desktop must be allowed to share the project folder
  (Settings → Resources → File sharing). Otherwise bind mounts hang.
- **Line endings.** `.gitattributes` forces LF. Shell scripts with CRLF break the Postgres init.
- **Local overrides.** Copy `infra/.env.example` to `infra/.env` (git-ignored) only if you need
  to change the defaults.
- The passwords in `infra/.env.example` and `infra/keycloak/realm-multimicrocms.json` are
  dev-only fixtures. This repository is public, so never put real secrets in it.

## Next: Phase 1, pack engine + CMS

The agreed order is:
- **Phase 1** – pack engine + CMS.
- **Phase 2** – commerce, delivered as the `bookshop` pack.
- **Phase 3** – marketplace + ledger → `fashion` and `electronics` packs, then Kubernetes/Helm.
- **Phase 4+** – social, booking, subscriptions, media, geo/dispatch, gaming, and regulated
  finance last.

Two requirements apply to every phase (details in [docs/PLAN.md](docs/PLAN.md), sections 7 and 8):
- **Odoo ERP integration.** An `erp-connector` service with an Odoo adapter (JSON-2 for Odoo 19+,
  XML-RPC for 18 and older), `external_refs` mapping, a configurable system of record for each
  entity, and HMAC-signed webhooks from Odoo.
- **AI agents.** An `agent-gateway` MCP server so Hypersuperfluid (DSH), Hermes Agent and other
  MCP agents can operate the platform. Changes that commit go through human-approved proposals.
  An `ai-service` lets packs call LLMs and agents.

Phase 1 scope:
1. **pack/tenant service** (Node): tenants, websites, stores, store views, domains, packs.
2. **Postgres RLS**: every service sets `app.tenant_id` per transaction, and policies use
   `tenant_id = current_setting('app.tenant_id')::uuid`.
3. **Pack engine**:
   - The `pack.yaml` schema (services, content types, attribute sets, menus, theme, settings, seed data).
   - Install, upgrade and uninstall as an idempotent saga driven by events, with a `pack_installations` table.
   - A first `blog` pack plus a `bookshop-content` overlay as test cases.
4. **content-service → CMS**:
   - Content types, content entries (JSONB fields validated against the attribute definitions), revisions.
   - Taxonomies and terms, menus, media metadata.
5. **gRPC** between services, using the contracts in `proto/`.
6. **Next.js** admin and storefront, rendering pages from content plus the theme the pack chose.
7. **Integration groundwork:**
   - an `external_refs`-friendly design;
   - events that carry entity snapshots plus `version`;
   - OpenAPI from each service;
   - the capability registry;
   - agent clients in Keycloak;
   - read-only MCP tools for content and packs.

## Repository map

| Path | What |
|------|------|
| `gateway/` | Go: routing, JWT (Keycloak JWKS), Redis rate limit, trusted identity headers |
| `services/content-service/` | NestJS: becomes the CMS |
| `services/catalog-service/` | Spring Boot: becomes catalog/commerce |
| `services/reco-service/` | FastAPI: recommendations; Kafka consumer with inbox |
| `proto/` | Shared contracts (CloudEvents event, scope, caller identity), linted by buf |
| `infra/` | docker-compose and config for Postgres, Redis, Redpanda, Keycloak, OTel, Prometheus, Grafana, Loki, Tempo, Alloy |
| `.github/workflows/ci.yml` | CI: tests for each service, buf lint, compose config check |
