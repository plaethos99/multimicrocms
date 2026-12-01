import { BadRequestException, Body, Controller, Get, Headers, HttpCode, Post, Res } from '@nestjs/common';
import type { Response } from 'express';
import { Db } from './platform/db';
import { logger } from './platform/logger';
import { register } from './platform/metrics';
import { Outbox } from './platform/outbox';
import { uuidv7 } from './platform/uuid7';

const UUID_RE = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

@Controller()
export class AppController {
  constructor(
    private readonly db: Db,
    private readonly outbox: Outbox,
  ) {}

  @Get('healthz')
  health() {
    return { status: 'ok' };
  }

  @Get('readyz')
  async ready() {
    await this.db.pool.query('SELECT 1');
    return { status: 'ready' };
  }

  @Get('metrics')
  async metrics(@Res() res: Response) {
    res.setHeader('Content-Type', register.contentType);
    res.send(await register.metrics());
  }

  @Get('content/hello')
  hello(@Headers('x-tenant-id') tenantId?: string) {
    return { service: 'content-service', language: 'Node.js (NestJS)', tenant_id: tenantId ?? null };
  }

  /**
   * Demo of one request crossing all four languages:
   * gateway (Go) -> content (Node) -> catalog (Java) -> reco (Python).
   * Open the resulting trace in Grafana > Explore > Tempo.
   */
  @Get('content/chain')
  async chain(@Headers('x-tenant-id') tenantId: string, @Headers('x-request-id') requestId?: string) {
    const res = await fetch(`${process.env.CATALOG_URL ?? 'http://localhost:8081'}/catalog/chain`, {
      headers: { 'x-tenant-id': tenantId ?? '', 'x-request-id': requestId ?? '' },
    });
    const downstream = await res.json();
    logger.info({ tenant_id: tenantId }, 'chain call completed');
    return { hop: 'content-service', language: 'Node.js', next: downstream };
  }

  /**
   * Writes a demo event through the transactional outbox. In Phase 1 this becomes
   * "create content entry" - the entry row and its event commit together.
   */
  @Post('content/demo-events')
  @HttpCode(202)
  async demoEvent(@Headers('x-tenant-id') tenantId: string, @Body() body: { title?: string }) {
    if (!tenantId || !UUID_RE.test(tenantId)) throw new BadRequestException('X-Tenant-ID header (UUID) is required');
    const entryId = uuidv7();
    const eventId = await this.db.tx((c) =>
      this.outbox.add(c, {
        tenantId,
        aggregateType: 'content_entry',
        aggregateId: entryId,
        type: 'com.multimicrocms.content.entry.published.v1',
        data: { entry_id: entryId, title: body?.title ?? 'Hello from content-service' },
      }),
    );
    return { event_id: eventId, topic: 'content.events', status: 'queued' };
  }
}
