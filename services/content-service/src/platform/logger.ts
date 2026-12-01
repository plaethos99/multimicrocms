import pino from 'pino';

// JSON logs to stdout -> Alloy -> Loki. trace_id/span_id are added by the OTel pino instrumentation.
export const logger = pino({
  base: { service: process.env.OTEL_SERVICE_NAME ?? 'content-service' },
  timestamp: pino.stdTimeFunctions.isoTime,
  formatters: { level: (label) => ({ level: label }) },
});
