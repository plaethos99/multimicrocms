import { Injectable, NestMiddleware } from '@nestjs/common';
import type { NextFunction, Request, Response } from 'express';
import { collectDefaultMetrics, Histogram, register } from 'prom-client';
import { logger } from './logger';

collectDefaultMetrics();

// Same name + labels as every other service in the platform.
const httpDuration = new Histogram({
  name: 'http_server_requests_seconds',
  help: 'HTTP server request latency',
  labelNames: ['method', 'uri', 'status'],
  buckets: [0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10],
});

export { register };

@Injectable()
export class MetricsMiddleware implements NestMiddleware {
  use(req: Request, res: Response, next: NextFunction) {
    if (req.path === '/metrics') return next();
    const end = httpDuration.startTimer();
    const start = Date.now();
    res.on('finish', () => {
      // route pattern (e.g. /content/entries/:id), never the raw path -> bounded cardinality
      const uri = (req.route?.path as string | undefined) ?? 'UNMATCHED';
      end({ method: req.method, uri, status: String(res.statusCode) });
      if (req.path !== '/healthz') {
        logger.info(
          { method: req.method, path: req.path, status: res.statusCode, duration_ms: Date.now() - start, request_id: req.header('x-request-id') },
          'request',
        );
      }
    });
    next();
  }
}
