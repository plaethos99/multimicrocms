import { Injectable, OnModuleDestroy, OnModuleInit } from '@nestjs/common';
import { context, propagation } from '@opentelemetry/api';
import { Kafka, Producer } from 'kafkajs';
import { PoolClient } from 'pg';
import { Counter, Gauge } from 'prom-client';
import { Db } from './db';
import { logger } from './logger';
import { uuidv7 } from './uuid7';

const SOURCE = '/services/content-service';
const TOPIC = 'content.events';

const published = new Counter({ name: 'outbox_published_total', help: 'Outbox events published to Kafka' });
const pending = new Gauge({ name: 'outbox_pending_events', help: 'Outbox events not yet published' });

export interface NewEvent {
  tenantId: string;
  aggregateType: string;
  aggregateId: string;
  type: string;
  data: unknown;
}

/** Writes events inside the caller's transaction, and relays them to Kafka in the background. */
@Injectable()
export class Outbox implements OnModuleInit, OnModuleDestroy {
  private producer: Producer;
  private timer?: NodeJS.Timeout;
  private running = false;

  constructor(private readonly db: Db) {
    const kafka = new Kafka({ clientId: 'content-service', brokers: (process.env.KAFKA_BROKERS ?? 'localhost:19092').split(',') });
    this.producer = kafka.producer({ idempotent: true, maxInFlightRequests: 1 });
  }

  /** Must be called with the same client/transaction that writes the business data. */
  async add(c: PoolClient, e: NewEvent): Promise<string> {
    const carrier: Record<string, string> = {};
    propagation.inject(context.active(), carrier);
    const id = uuidv7();
    await c.query(
      `INSERT INTO outbox_events (id, tenant_id, aggregate_type, aggregate_id, event_type, payload, trace_parent)
       VALUES ($1, $2, $3, $4, $5, $6, $7)`,
      [id, e.tenantId, e.aggregateType, e.aggregateId, e.type, JSON.stringify(e.data), carrier.traceparent ?? null],
    );
    return id;
  }

  async onModuleInit() {
    await this.producer.connect();
    this.timer = setInterval(() => void this.relay(), 1000);
  }

  async onModuleDestroy() {
    clearInterval(this.timer);
    await this.producer.disconnect();
  }

  private async relay() {
    if (this.running) return;
    this.running = true;
    try {
      await this.db.tx(async (c) => {
        // SKIP LOCKED lets several replicas relay concurrently without double-sending the same row.
        const { rows } = await c.query(
          `SELECT * FROM outbox_events WHERE published_at IS NULL
           ORDER BY created_at LIMIT 100 FOR UPDATE SKIP LOCKED`,
        );
        if (rows.length === 0) return;
        await this.producer.send({
          topic: TOPIC,
          messages: rows.map((r) => ({
            key: r.aggregate_id,
            // CloudEvents 1.0, structured JSON mode
            value: JSON.stringify({
              specversion: '1.0',
              id: r.id,
              source: SOURCE,
              type: r.event_type,
              time: new Date(r.created_at).toISOString(),
              datacontenttype: 'application/json',
              tenantid: r.tenant_id,
              data: r.payload,
            }),
            headers: {
              'content-type': 'application/cloudevents+json',
              ...(r.trace_parent ? { traceparent: r.trace_parent } : {}),
            },
          })),
        });
        await c.query('UPDATE outbox_events SET published_at = now() WHERE id = ANY($1::uuid[])', [rows.map((r) => r.id)]);
        published.inc(rows.length);
      });
      const { rows } = await this.db.pool.query('SELECT count(*)::int AS n FROM outbox_events WHERE published_at IS NULL');
      pending.set(rows[0].n);
    } catch (err) {
      logger.error({ err }, 'outbox relay failed; will retry');
    } finally {
      this.running = false;
    }
  }
}
