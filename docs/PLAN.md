# MultiMicroCMS plan

This is the full design and roadmap. [conventions.md](conventions.md) holds the rules every
service follows, and [HANDOFF.md](../HANDOFF.md) says where the work stands right now.

## 1. What we're building

MultiMicroCMS is WordPress (content) and Magento (commerce) in one platform, built as polyglot
microservices. A business installs a **Vertical Pack**, the way a WordPress site installs a
theme and plugins, and gets a working bookshop, marketplace, bank, video service and so on.

Two requirements apply to everything we build:
- **Every pack can be connected to Odoo ERP** (section 7).
- **AI agents can operate the platform and be called by it.** That means Hypersuperfluid (our
  agent, built on DeepSeek Harness / DSH), Hermes Agent, and any other MCP-capable agent (section 8).

## 2. Vertical Packs

A pack is a versioned `pack.yaml`, checked against a JSON schema. Installing a pack:
- turns on the services it needs;
- registers its content types and attributes;
- installs its theme and seeds its data;
- sets up its ERP mapping and its agent tools.

**Installing a pack adds rows, not tables.** A "book" is one `content_types` row plus some
`attribute_definitions` rows. New tables appear only for genuinely new workflows, such as
auctions, requests for quote or loans.

```yaml
# packs/bookshop/pack.yaml
name: bookshop
version: 1.0.0
extends: marketplace
services: [content, catalog, cart, order, payment-card, search]
content_types:
  - code: book
    extends: product
    attributes:
      - { code: isbn,   type: string, required: true, searchable: true, unique: true }
      - { code: author, type: reference, ref: author }
      - { code: format, type: enum, options: [hardcover, paperback, ebook] }
taxonomies: [genre, language]
theme: "@themes/bookshop"
workflows: [order-standard]
seed: seed/*.json
integrations:                      # section 7
  odoo:
    entities: [customer, product, order, invoice, stock]
    mapping: erp/odoo-mapping.yaml # e.g. isbn -> product.template.barcode
agents:                            # section 8
  tools: [catalog.search_books, catalog.update_book_metadata]
  ai_features: [product-description, seo-meta]
```

**Base packs and overlays:**

```
marketplace (base)  -> bookshop, fashion, electronics, real-estate, building-materials, baby-goods
finance-core (base) -> bank, chit-fund, stocks, crypto
gaming (base)       -> game-store, esports, game-backend, (opt-in) real-money-gaming
media               -> reading, video (VOD, creator uploads, live)
social core         -> social-network, microblog, photo-video, professional, community-forum, messenger
content             -> company-site / blog / news
```

| Vertical | What's special | New tables |
|---|---|---|
| Fashion | Size/colour variants, size charts, size recommender, exchanges | size_charts, size_chart_rows |
| Real estate | Listing → lead → site visit → token booking; RERA, BHK, map search (PostGIS) | projects, property_locations, agents, leads, site_visits |
| Building materials | B2B tier pricing, RFQ/quotes, units of measure, truck slots, credit terms, GST | tier_prices, uom_conversions, rfqs, rfq_items, quotes, b2b_credit_limits, delivery_slots |
| Baby goods | Browse by age, subscribe & save, gift registry, batch/expiry recalls | subscriptions, subscription_items, gift_registries, registry_items, product_batches, recalls |
| Bank | Deposits, FDs/RDs, loans with EMI schedules, standing instructions, daily interest | 9 tables (deposit_products … standing_instructions) |
| Chit fund | Monthly auction, foreman commission (≤5%), dividends, sureties; Chit Funds Act 1982 | 9 tables (chit_schemes … chit_sureties) |
| Stocks | Market data (TimescaleDB), portfolios, P&L, orders sent through the user's own broker API | 9 tables (instruments … corporate_actions) |
| Reading | EPUB/audio assets, reading progress, annotations, shelves, LCP DRM, royalties | 7 tables |
| Video | Transcode (FFmpeg), HLS/DASH, multi-DRM, profiles, watch history, live | 8 tables |

**Regulated packs ship last**, each after legal review and a security audit: bank (core banking
for licensed entities), chit fund, stocks (no execution without SEBI broker registration, no
tips), insurance, health and real-money gaming.

## 3. Building blocks

Any industry is a combination of these blocks. A pack that needs something new ships its own
container through the plugin runtime.

| # | Block | Language |
|---|---|---|
| 1 | Catalog / Content (anything you can list) | Node / Spring |
| 2 | Commerce (cart, order, returns, promotions) | Spring |
| 3 | Ledger + Wallet (all money, coins, points; double-entry) | Spring |
| 4 | Subscriptions | Spring |
| 5 | Entitlements (who can access what) | Spring |
| 6 | Realtime (WebSockets) + Chat | Go |
| 7 | Search / Reco / Fraud / Notifications | Go / Python / Node |
| 8 | Auctions (chit funds, ads, bidding) | Spring + Go |
| 9 | Media pipeline (video, audio, image) | Go + FFmpeg |
| 10 | Booking & Scheduling (slots, seats, rooms, doctors) | Spring |
| 11 | Geo & Dispatch (riders, drivers, live location) | Go + Redis GEO + PostGIS |
| 12 | Social graph, posts and feed (hybrid push/pull fan-out) | Go + Python ranking |
| 13 | Workflow & Forms (claims, applications, approvals) | Temporal |
| 14 | Identity / KYC | Keycloak + Spring |
| 15 | Moderation, Ads, ID generation | Python / Spring + Go / Go |
| 16 | **Plugin runtime**: a pack ships its own service in any language. It registers its routes with the gateway, subscribes to events, calls blocks over gRPC and adds admin screens. | any |
| 17 | **ERP connector**: Odoo first (section 7) | Python |
| 18 | **Agent gateway**: MCP server, capability registry, proposals (section 8) | Node |
| 19 | **AI service**: AI features inside packs, through providers (section 8) | Python |

Combinations, for example:
- food delivery = catalog + commerce + dispatch + realtime;
- hotels = booking + commerce + reviews;
- LMS = video + reading + entitlements + workflow;
- insurance = workflow + finance + subscriptions;
- classifieds = catalog + chat + geo.

## 4. Data

**PostgreSQL, one database per service.**
- JSONB with GIN indexes replaces Magento's EAV value tables.
- `NUMERIC` money, serializable transactions and row-level security cover finance and multi-tenancy.

Alongside Postgres:
- Redis for carts, sessions, counters, timelines and leaderboards.
- OpenSearch for search and geo search.
- MinIO/S3 for media.
- TimescaleDB for market ticks and location pings.
- ClickHouse later, for analytics, impressions and telemetry.
- ScyllaDB if social or chat volume ever needs it.

What we borrow from WordPress and Magento:

| From | Ours |
|---|---|
| `wp_posts.post_type` + `wp_postmeta` | `content_entries.type` + `data JSONB`, validated against the type's schema |
| `wp_terms` / `term_taxonomy` / `term_relationships` | the same three-table design |
| `wp_options` | `settings`, scoped per tenant/website/store/store view |
| `eav_attribute` / `eav_attribute_set` | `attribute_definitions` / `content_types`, filled in by packs |
| `store_website` / `store_group` / `store` | `tenants → websites → stores → store_views` |
| `url_rewrite` | `url_rewrites` |
| `quote → sales_order` | `carts → orders / order_items` (prices copied into the order) |
| MSI stock tables | `inventory_sources`, `stock_items`, `reservations` |

Table budget: about 65 core + 22 gaming + 19 marketplace + 20 commerce verticals + 27 finance
+ 15 media + 16 new blocks + ~20 vertical extras + 22 social + **6 ERP + 6 agents ≈ 240**.
That's still well below Magento's 300+.

## 5. Platform (built in Phase 0)

- **Gateway (Go):** routing, Keycloak JWT, Redis rate limits, trusted identity headers.
- **Events:** transactional outbox → Redpanda/Kafka with CloudEvents envelopes; inbox table for
  idempotent consumers; `traceparent` carried across Kafka.
- **Observability:** OpenTelemetry → Tempo; Prometheus; Alloy → Loki; Grafana dashboards and
  alerts. Every new service gets these for free.
- **Running it:** Docker Compose locally; Kubernetes + Helm + ArgoCD from Phase 3.

## 6. Roadmap

| Phase | Scope | Done when |
|---|---|---|
| **0** ✅ | Foundation (see HANDOFF.md) | One trace crosses Go → Node → Java → Python; events flow through the outbox |
| **1** | Pack engine + CMS. **Pack/Tenant service** (Node): tenants, scopes, packs, content types, attribute definitions. **Content service**: entries, revisions, taxonomies, menus, media, URL rewrites. Postgres RLS, gRPC, Next.js admin + storefront with themes as packages, first pack `company-site`/blog. **Integration groundwork**: `external_refs`, capability registry, OpenAPI, agent identity, read-only MCP tools (sections 7 and 8). | Create a tenant, click "Install pack", get a working site with editable content types. An agent such as Hypersuperfluid can list and read content over MCP. |
| **2** | Commerce: catalog, inventory, cart, order (Spring), payment (Go, Razorpay/Stripe test mode), search indexer (Go + OpenSearch), notifications (Node), simple recommendations → **`bookshop` pack**. **ERP connector v1 for Odoo**: customers, products, orders → sale orders/invoices, stock from Odoo. **Agent write tools with proposals.** | Books with ISBN/author can be browsed, searched, bought and paid for, and each paid order appears in Odoo as a confirmed sale order. An agent can draft a product, and a human approves it. |
| **3** | Marketplace + ledger: multi-seller with buy box, reviews/Q&A, returns, pincode delivery promise, deals, wishlist, seller payouts on the ledger → `fashion`, `electronics`. Ledger ↔ Odoo accounting sync. Agent event subscriptions. Move to Kubernetes/Helm. | A marketplace order splits across sellers and the payouts reconcile with Odoo journals |
| 4+ | One block at a time: social lite → booking → subscriptions/entitlements → media → geo/dispatch → gaming → regulated finance | Each block unlocks several verticals |

Timelines: about 3 weeks for Phase 0, 6 for Phase 1, 10 for Phase 2 and 10 for Phase 3,
assuming 3–5 developers. Working alone, roughly double them.

## 7. Odoo ERP integration

**Goal:** any tenant can connect its own Odoo instance, whatever pack it runs. The storefront,
content and marketplace stay in MultiMicroCMS. Accounting, invoicing, purchasing and inventory
can live in Odoo. The design leaves room for other ERPs later (ERPNext, SAP, Dynamics,
NetSuite, Tally) behind the same port.

### erp-connector service (Python / FastAPI)

Python, because Odoo is Python and Hypersuperfluid's Odoo tooling is Python too.

- **One port, many adapters.** `ErpAdapter` has `upsert(entity, payload)`, `fetch_changes(cursor)`
  and `get(entity, external_id)`. The first adapter is **Odoo**:
  - JSON-2 API for Odoo 19+, XML-RPC for 18 and older, chosen by `protocol: auto`, the same
    rule Hypersuperfluid's `erp-agent.yaml` uses;
  - a dedicated integration user with an API key.
- **Outbound (platform → Odoo):** the connector consumes our CloudEvents (`order.paid`,
  `customer.created`, `product.updated`, …), maps them and writes to Odoo:
  - `res.partner`;
  - `product.template` / `product.product`;
  - `sale.order` (confirmed);
  - `account.move` (invoices, refunds);
  - `stock.picking`.
- **Inbound (Odoo → platform):**
  - Odoo automation rules send webhook notifications to `/api/erp/webhooks/odoo`, signed with
    an HMAC secret. If webhooks aren't available, the connector polls on `write_date`.
  - Inbound changes such as stock levels, prices, invoice state and delivery state become our
    own events, which the owning service applies.
- **System of record, per entity and per connection.** For example: products are mastered in
  the platform or in Odoo; stock in Odoo; invoices and accounting in Odoo; orders in the
  platform, pushed to Odoo. A field is written only from its system of record.
- **No echo loops.** Every write carries its origin. A payload hash in `external_refs` means
  an unchanged echo is skipped.
- **Reliability:**
  - at-least-once delivery with idempotency on `(connection, entity, local_id)`;
  - retries with backoff, then a dead-letter table and an admin "retry" button;
  - Grafana panels for sync lag, error rate and backlog.

### Tables (`erp_db`)

| Table | Holds |
|---|---|
| `erp_connections` | tenant, kind (`odoo`), url, database, user, secret **reference** (never the secret), protocol, Odoo company ↔ our website/store mapping, system-of-record settings |
| `erp_mappings` | Field mapping per entity (JSONB); defaults come from the pack, and the tenant can override them |
| `external_refs` | tenant, entity, local_id (UUIDv7), connection, external_id, external_version, payload_hash, synced_at |
| `sync_cursors` | Inbound polling position per connection and model |
| `sync_jobs` | Outbound/inbound job state and attempts |
| `sync_errors` | Dead letters with the payload and the error |

### Provisions every service makes from Phase 1 (cheap now, expensive later)

1. Stable UUIDv7 ids and no reuse of ids, so `external_refs` stays valid.
2. Events carry an **entity snapshot plus `version`**, enough to sync without calling back.
3. Money is in minor units plus a currency code. The adapter converts to Odoo's floats using
   `res.currency` rounding.
4. Tax, unit of measure and address fields follow shapes that map cleanly onto Odoo (tax
   lines per order line, UoM codes, structured addresses with country/state codes).
5. Scopes map onto Odoo multi-company: tenant/website ↔ `res.company`, and store view
   currency ↔ pricelist.
6. Secrets live in the secret store (env/Vault). The database holds only references.

**Local development:** a compose profile `erp` runs Odoo 18 (and optionally 19) with its own
Postgres, using the images published as `plaethos99/odoo:18.0` / `19.0` and
`plaethos99/postgres:16`. It can be loaded with the `odoo-backups` data.

## 8. AI agent integration (Hypersuperfluid, Hermes Agent, DSH-based and other MCP agents)

There are two directions. **Agents operate the platform**: an agent writes content, builds
catalogs, installs packs, investigates incidents or reconciles with Odoo. **The platform calls
agents**: for AI features inside packs, such as product descriptions, SEO, translations,
support replies or moderation help.

### 8.1 Agents → platform: agent-gateway (Node / NestJS)

Node, because the official MCP TypeScript SDK is mature there.

**MCP server**
- Streamable HTTP at `/api/mcp` behind the Go gateway, plus a small stdio bridge for local agents.
- Hypersuperfluid and Hermes Agent already consume MCP servers, so they connect without custom
  code.

**Capability registry**
- Each service declares its capabilities: name, JSON-schema input and output, required role,
  and **risk level**:
  - `read`;
  - `write` (reversible, e.g. a draft);
  - `commit` (publish, change a price, refund, install a pack, anything touching money or Odoo).
- The registry generates the MCP tools.
- Packs add their own tools (`catalog.search_books`), and only for tenants that installed them.
- MCP resources expose pack manifests, content types and docs. MCP prompts cover common jobs.

**OpenAPI 3.1**
- Every service publishes `/openapi.json`, and the gateway aggregates them.
- Agents without MCP can use plain REST, and the docs and SDKs come from the same source.

**Identity**
- Each agent is a Keycloak client with the `agent` role, a tenant claim and scopes:
  - client credentials when it acts as itself;
  - token exchange (on-behalf-of) when it acts for a signed-in user, with that user's permissions.
- MCP's OAuth 2.1 authorization maps onto Keycloak.
- The gateway forwards `X-Actor-Type: agent` and `X-Agent-ID`.

**Safety, enforced on the server whatever the agent's own settings**
- `read` runs freely.
- `write` runs, and is audited.
- `commit` with `dry_run` (the default) returns a **proposal**: a changeset with a diff.
  - A human approves it in the admin UI or through the API with a human token.
  - Hypersuperfluid's "Check with me" gate and its Odoo change sets work the same way, so the
    two line up.
- Per-agent rate limits and daily budgets are enforced in the gateway.
- Every call is logged with its trace id. A Grafana panel shows agent actions by tool and result.

**Events for agents**
- Agents can subscribe to CloudEvents by webhook or SSE (e.g. `order.paid`, `stock.low`,
  `erp.sync_failed`), so they can react without polling.

### 8.2 Platform → agents: ai-service (Python / FastAPI)

An `AgentProvider` port, configured per tenant, with three adapters:
1. **LLM API (OpenAI-compatible: DeepSeek, OpenRouter, OpenAI, Anthropic, Gemini, local):**
   for short AI features.
2. **ACP (Agent Client Protocol):** for long tasks handed to a full agent. Hypersuperfluid uses
   ACP to drive Hermes Agent, Grok Build, Gemini CLI and OpenCode.
3. **Hypersuperfluid task handoff:** send a folder and a task, and get the result back. This
   uses its agent-link model, with approval on the Hypersuperfluid side.

AI features are declared per pack (`agents.ai_features`). Their results land as drafts or
proposals, never published directly.

### 8.3 Tables (`agent_db`)

| Table | Holds |
|---|---|
| `agent_clients` | Agent metadata, linked Keycloak client, budgets, allowed tools |
| `capabilities` | Registry: service, name, schemas, risk level, pack, version |
| `agent_proposals` | Pending changesets: tool, input, diff, status, approver, applied_at |
| `agent_actions` | Audit log, partitioned by month: agent, tool, risk, result, trace_id |
| `agent_subscriptions` | Event subscriptions: agent, event types, webhook URL / SSE, secret ref |
| `ai_providers` | Per-tenant provider config (kind, model, endpoint, secret ref) |

### 8.4 On the Hypersuperfluid side

This is a follow-up in the `hypersuperfluid` repository. Add a **`multimicrocms` connection**
modeled on `erp-agent.yaml`: URL, tenant, Keycloak client id, `secret_env`. Add `mmc-*` skills,
and optionally a "Platform operator" mode. With its existing live Odoo connection, one agent
then sees the storefront and the ERP together. It can, for example, find orders that failed to
sync and propose a fix on both sides.

### Phases

- **Phase 1:**
  - capability registry;
  - OpenAPI per service;
  - agent clients in Keycloak;
  - read-only MCP tools for content and packs.
- **Phase 2:**
  - write/commit tools with proposals and an approvals screen in the admin;
  - `ai-service` with the LLM adapter (product descriptions, SEO).
- **Phase 3:**
  - event subscriptions;
  - the ACP and Hypersuperfluid adapters;
  - agent dashboards.
