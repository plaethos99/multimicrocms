import 'reflect-metadata';
import { MiddlewareConsumer, Module, NestModule } from '@nestjs/common';
import { NestFactory } from '@nestjs/core';
import { AppController } from './app.controller';
import { Db } from './platform/db';
import { logger } from './platform/logger';
import { MetricsMiddleware } from './platform/metrics';
import { Outbox } from './platform/outbox';

@Module({
  controllers: [AppController],
  providers: [Db, Outbox],
})
class AppModule implements NestModule {
  configure(consumer: MiddlewareConsumer) {
    consumer.apply(MetricsMiddleware).forRoutes('*');
  }
}

async function bootstrap() {
  const app = await NestFactory.create(AppModule, { logger: ['error', 'warn'] });
  app.enableShutdownHooks();
  const port = Number(process.env.PORT ?? 3000);
  await app.listen(port, '0.0.0.0');
  logger.info({ port }, 'content-service listening');
}

bootstrap().catch((err) => {
  logger.fatal({ err }, 'failed to start');
  process.exit(1);
});
