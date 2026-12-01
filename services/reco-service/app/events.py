"""Kafka side of the service: transactional outbox relay + idempotent (inbox) consumer."""

import asyncio
import json
import logging
import os
import uuid

from aiokafka import AIOKafkaConsumer, AIOKafkaProducer
from opentelemetry import propagate, trace
from opentelemetry.trace import SpanKind
from psycopg import AsyncConnection
from psycopg.types.json import Jsonb

from . import db
from .telemetry import EVENTS_CONSUMED, OUTBOX_PENDING, OUTBOX_PUBLISHED
from .uuid7 import uuid7

log = logging.getLogger("reco.events")
tracer = trace.get_tracer("reco.events")

BROKERS = os.getenv("KAFKA_BROKERS", "localhost:19092")
SOURCE = "/services/reco-service"
OUT_TOPIC = "reco.events"


async def add_to_outbox(conn: AsyncConnection, *, tenant_id: str, aggregate_type: str,
                        aggregate_id: str, event_type: str, data: dict) -> uuid.UUID:
    """Call inside the caller's transaction so the event commits together with the business data."""
    carrier: dict[str, str] = {}
    propagate.inject(carrier)
    event_id = uuid7()
    await conn.execute(
        """INSERT INTO outbox_events (id, tenant_id, aggregate_type, aggregate_id, event_type, payload, trace_parent)
           VALUES (%s, %s, %s, %s, %s, %s, %s)""",
        (event_id, tenant_id, aggregate_type, aggregate_id, event_type, Jsonb(data), carrier.get("traceparent")),
    )
    return event_id


async def outbox_relay(stop: asyncio.Event) -> None:
    producer = AIOKafkaProducer(bootstrap_servers=BROKERS, enable_idempotence=True, acks="all")
    await producer.start()
    try:
        while not stop.is_set():
            try:
                await _relay_once(producer)
            except Exception:
                log.exception("outbox relay failed; will retry")
            try:
                await asyncio.wait_for(stop.wait(), timeout=1.0)
            except asyncio.TimeoutError:
                pass
    finally:
        await producer.stop()


async def _relay_once(producer: AIOKafkaProducer) -> None:
    async with db.pool.connection() as conn:
        async with conn.transaction():
            cur = await conn.execute(
                """SELECT id, tenant_id, aggregate_id, event_type, payload, trace_parent, created_at
                   FROM outbox_events WHERE published_at IS NULL
                   ORDER BY created_at LIMIT 100 FOR UPDATE SKIP LOCKED"""
            )
            rows = await cur.fetchall()
            futures = []
            for (eid, tenant, agg_id, etype, payload, tp, created) in rows:
                envelope = {  # CloudEvents 1.0, structured mode
                    "specversion": "1.0", "id": str(eid), "source": SOURCE, "type": etype,
                    "time": created.isoformat(), "datacontenttype": "application/json",
                    "tenantid": str(tenant), "data": payload,
                }
                headers = [("content-type", b"application/cloudevents+json")]
                if tp:
                    headers.append(("traceparent", tp.encode()))
                futures.append(await producer.send(OUT_TOPIC, key=agg_id.encode(),
                                                   value=json.dumps(envelope).encode(), headers=headers))
            if futures:
                await asyncio.gather(*futures)  # raise -> transaction rolls back -> rows retried
                await conn.execute("UPDATE outbox_events SET published_at = now() WHERE id = ANY(%s)",
                                   ([r[0] for r in rows],))
                OUTBOX_PUBLISHED.inc(len(rows))
        cur = await conn.execute("SELECT count(*) FROM outbox_events WHERE published_at IS NULL")
        OUTBOX_PENDING.set((await cur.fetchone())[0])


async def consume(stop: asyncio.Event) -> None:
    topics = [t.strip() for t in os.getenv("CONSUME_TOPICS", "content.events,catalog.events").split(",") if t.strip()]
    consumer = AIOKafkaConsumer(
        *topics,
        bootstrap_servers=BROKERS,
        group_id="reco-service",
        enable_auto_commit=False,          # commit only after the event is safely processed
        auto_offset_reset="earliest",
    )
    # Topics are auto-created on first publish; retry until the broker is reachable.
    while not stop.is_set():
        try:
            await consumer.start()
            break
        except Exception:
            log.warning("kafka not ready, retrying in 3s")
            await asyncio.sleep(3)
    log.info("consumer started", extra={"fields": {"topics": topics}})
    try:
        while not stop.is_set():
            batches = await consumer.getmany(timeout_ms=1000, max_records=100)
            for tp, messages in batches.items():
                for msg in messages:
                    await _handle(msg)
            if batches:
                await consumer.commit()
    finally:
        await consumer.stop()


async def _handle(msg) -> None:
    headers = {k: v.decode() for k, v in (msg.headers or [])}
    parent = propagate.extract(headers)  # continue the producer's trace
    with tracer.start_as_current_span(f"{msg.topic} process", context=parent, kind=SpanKind.CONSUMER) as span:
        span.set_attribute("messaging.system", "kafka")
        span.set_attribute("messaging.destination.name", msg.topic)
        try:
            event = json.loads(msg.value)
            span.set_attribute("messaging.message.id", event["id"])
            async with db.pool.connection() as conn:
                async with conn.transaction():
                    cur = await conn.execute(
                        """INSERT INTO processed_events (event_id, topic, event_type, tenant_id)
                           VALUES (%s, %s, %s, %s) ON CONFLICT (event_id) DO NOTHING""",
                        (event["id"], msg.topic, event["type"], event.get("tenantid")),
                    )
                    if cur.rowcount == 0:
                        EVENTS_CONSUMED.labels(msg.topic, "duplicate").inc()
                        log.info("duplicate event skipped", extra={"fields": {"event_id": event["id"]}})
                        return
                    # Phase 2+: update recommendation features here, in this same transaction.
            EVENTS_CONSUMED.labels(msg.topic, "ok").inc()
            log.info("event processed", extra={"fields": {
                "event_id": event["id"], "event_type": event["type"], "topic": msg.topic,
                "tenant_id": event.get("tenantid")}})
        except Exception:
            # Poison message: count + log and move on. Phase 1 adds a dead-letter topic.
            EVENTS_CONSUMED.labels(msg.topic, "error").inc()
            span.set_status(trace.Status(trace.StatusCode.ERROR))
            log.exception("failed to process event", extra={"fields": {"topic": msg.topic, "offset": msg.offset}})
