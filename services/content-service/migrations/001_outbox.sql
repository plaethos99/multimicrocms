-- Transactional outbox: business rows and the events describing them are written in ONE
-- database transaction; a relay publishes unpublished rows to Kafka afterwards (at-least-once).
CREATE TABLE outbox_events (
    id             UUID PRIMARY KEY,                 -- UUIDv7, also the CloudEvents id
    tenant_id      UUID        NOT NULL,
    aggregate_type TEXT        NOT NULL,             -- e.g. content_entry
    aggregate_id   TEXT        NOT NULL,             -- Kafka message key -> per-aggregate ordering
    event_type     TEXT        NOT NULL,             -- e.g. com.multimicrocms.content.entry.published.v1
    payload        JSONB       NOT NULL,
    trace_parent   TEXT,                             -- W3C traceparent so consumers continue the trace
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    published_at   TIMESTAMPTZ
);

CREATE INDEX outbox_events_unpublished ON outbox_events (created_at) WHERE published_at IS NULL;
