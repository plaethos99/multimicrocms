import { Injectable, OnModuleDestroy, OnModuleInit } from '@nestjs/common';
import { readdirSync, readFileSync } from 'node:fs';
import { join } from 'node:path';
import { Pool, PoolClient } from 'pg';
import { logger } from './logger';

/** Owns the connection pool to this service's own database (content_db) and runs migrations on boot. */
@Injectable()
export class Db implements OnModuleInit, OnModuleDestroy {
  readonly pool = new Pool({ connectionString: process.env.DATABASE_URL, max: 10 });

  async onModuleInit() {
    await this.migrate();
  }

  async onModuleDestroy() {
    await this.pool.end();
  }

  async tx<T>(fn: (c: PoolClient) => Promise<T>): Promise<T> {
    const c = await this.pool.connect();
    try {
      await c.query('BEGIN');
      const out = await fn(c);
      await c.query('COMMIT');
      return out;
    } catch (e) {
      await c.query('ROLLBACK');
      throw e;
    } finally {
      c.release();
    }
  }

  /** Minimal forward-only migration runner: applies migrations/NNN_*.sql once, in order. */
  private async migrate() {
    const dir = join(__dirname, '..', '..', 'migrations');
    await this.pool.query(
      'CREATE TABLE IF NOT EXISTS schema_migrations (version TEXT PRIMARY KEY, applied_at TIMESTAMPTZ NOT NULL DEFAULT now())',
    );
    const files = readdirSync(dir).filter((f) => f.endsWith('.sql')).sort();
    for (const file of files) {
      await this.tx(async (c) => {
        // advisory lock: safe when several replicas boot at the same time
        await c.query('SELECT pg_advisory_xact_lock(727274)');
        const done = await c.query('SELECT 1 FROM schema_migrations WHERE version = $1', [file]);
        if (done.rowCount) return;
        await c.query(readFileSync(join(dir, file), 'utf8'));
        await c.query('INSERT INTO schema_migrations(version) VALUES ($1)', [file]);
        logger.info({ migration: file }, 'migration applied');
      });
    }
  }
}
