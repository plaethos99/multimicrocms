"""Connection pool for this service's own database (reco_db) and a tiny forward-only migration runner."""

import logging
import os
from pathlib import Path

from psycopg_pool import AsyncConnectionPool

log = logging.getLogger("reco.db")
MIGRATIONS = Path(__file__).resolve().parent.parent / "migrations"

pool = AsyncConnectionPool(os.getenv("DATABASE_URL", "postgresql://reco_svc:reco_dev@localhost:5432/reco_db"),
                           min_size=1, max_size=10, open=False)


async def migrate() -> None:
    async with pool.connection() as conn:
        await conn.execute(
            "CREATE TABLE IF NOT EXISTS schema_migrations (version TEXT PRIMARY KEY, applied_at TIMESTAMPTZ NOT NULL DEFAULT now())"
        )
        for f in sorted(MIGRATIONS.glob("*.sql")):
            async with conn.transaction():
                await conn.execute("SELECT pg_advisory_xact_lock(727274)")
                cur = await conn.execute("SELECT 1 FROM schema_migrations WHERE version = %s", (f.name,))
                if await cur.fetchone():
                    continue
                await conn.execute(f.read_text(encoding="utf-8"))
                await conn.execute("INSERT INTO schema_migrations(version) VALUES (%s)", (f.name,))
                log.info("migration applied", extra={"fields": {"migration": f.name}})
