-- Transactional outbox (same contract in every service).
CREATE TABLE outbox_events (
    id             UUID PRIMARY KEY,
    tenant_id      UUID        NOT NULL,
    aggregate_type TEXT        NOT NULL,
    aggregate_id   TEXT        NOT NULL,
    event_type     TEXT        NOT NULL,
    payload        JSONB       NOT NULL,
    trace_parent   TEXT,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    published_at   TIMESTAMPTZ
);
CREATE INDEX outbox_events_unpublished ON outbox_events (created_at) WHERE published_at IS NULL;

-- Inbox / idempotent consumer: Kafka delivers at-least-once, so every consumed event id is
-- recorded in the same transaction as its side effects. A redelivered event becomes a no-op.
CREATE TABLE processed_events (
    event_id     UUID PRIMARY KEY,
    topic        TEXT        NOT NULL,
    event_type   TEXT        NOT NULL,
    tenant_id    UUID,
    processed_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
