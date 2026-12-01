"""reco-service: recommendations (Python). Phase 0 = hello + chain hop + event consumer."""

import asyncio
import logging
import time
import uuid
from contextlib import asynccontextmanager

from fastapi import FastAPI, Header, HTTPException, Request, Response
from opentelemetry.instrumentation.fastapi import FastAPIInstrumentor
from opentelemetry.instrumentation.psycopg import PsycopgInstrumentor
from prometheus_client import CONTENT_TYPE_LATEST, generate_latest
from pydantic import BaseModel

from .telemetry import HTTP_DURATION, setup_logging, setup_tracing

setup_logging()
setup_tracing()
PsycopgInstrumentor().instrument()

from . import db, events  # noqa: E402  (import after instrumentation)
from .uuid7 import uuid7  # noqa: E402

log = logging.getLogger("reco")


@asynccontextmanager
async def lifespan(_: FastAPI):
    await db.pool.open(wait=True)
    await db.migrate()
    stop = asyncio.Event()
    tasks = [asyncio.create_task(events.consume(stop)), asyncio.create_task(events.outbox_relay(stop))]
    log.info("reco-service started")
    yield
    stop.set()
    await asyncio.gather(*tasks, return_exceptions=True)
    await db.pool.close()


app = FastAPI(title="reco-service", lifespan=lifespan)
FastAPIInstrumentor.instrument_app(app, excluded_urls="metrics,healthz")


@app.middleware("http")
async def observe(request: Request, call_next):
    if request.url.path == "/metrics":
        return await call_next(request)
    start = time.perf_counter()
    status = 500
    try:
        response = await call_next(request)
        status = response.status_code
        return response
    finally:
        elapsed = time.perf_counter() - start
        route = request.scope.get("route")
        uri = getattr(route, "path", "UNMATCHED")  # route template -> bounded cardinality
        HTTP_DURATION.labels(request.method, uri, str(status)).observe(elapsed)
        if request.url.path != "/healthz":
            log.info("request", extra={"fields": {
                "method": request.method, "path": request.url.path, "status": status,
                "duration_ms": round(elapsed * 1000, 1), "request_id": request.headers.get("x-request-id")}})


@app.get("/healthz")
async def healthz():
    return {"status": "ok"}


@app.get("/readyz")
async def readyz():
    async with db.pool.connection() as conn:
        await conn.execute("SELECT 1")
    return {"status": "ready"}


@app.get("/metrics")
async def metrics():
    return Response(generate_latest(), media_type=CONTENT_TYPE_LATEST)


@app.get("/reco/hello")
async def hello(x_tenant_id: str | None = Header(default=None)):
    return {"service": "reco-service", "language": "Python (FastAPI)", "tenant_id": x_tenant_id}


@app.get("/reco/recommendations")
async def recommendations(product_id: str, x_tenant_id: str | None = Header(default=None)):
    """Last hop of the demo chain. Phase 2 replaces the static list with a real model."""
    async with db.pool.connection() as conn:
        cur = await conn.execute("SELECT count(*) FROM processed_events WHERE tenant_id = %s",
                                 (x_tenant_id if _is_uuid(x_tenant_id) else None,))
        seen = (await cur.fetchone())[0]
    return {
        "hop": "reco-service",
        "language": "Python",
        "product_id": product_id,
        "recommendations": ["demo-book-2", "demo-book-3", "demo-book-7"],
        "events_seen_for_tenant": seen,
    }


class DemoEvent(BaseModel):
    product_id: str = "demo-book-1"


@app.post("/reco/demo-events", status_code=202)
async def demo_event(body: DemoEvent | None = None, x_tenant_id: str | None = Header(default=None)):
    if not _is_uuid(x_tenant_id):
        raise HTTPException(400, "X-Tenant-ID header (UUID) is required")
    body = body or DemoEvent()
    model_id = str(uuid7())
    async with db.pool.connection() as conn:
        async with conn.transaction():
            event_id = await events.add_to_outbox(
                conn, tenant_id=x_tenant_id, aggregate_type="recommendation_model", aggregate_id=model_id,
                event_type="com.multimicrocms.reco.model.trained.v1",
                data={"model_id": model_id, "seed_product": body.product_id})
    return {"event_id": str(event_id), "topic": events.OUT_TOPIC, "status": "queued"}


def _is_uuid(v: str | None) -> bool:
    try:
        uuid.UUID(v or "")
        return True
    except ValueError:
        return False
