package com.multimicrocms.catalog.platform;

import io.micrometer.core.instrument.Counter;
import io.micrometer.core.instrument.Gauge;
import io.micrometer.core.instrument.MeterRegistry;
import io.micrometer.tracing.Tracer;
import io.micrometer.tracing.propagation.Propagator;
import java.time.OffsetDateTime;
import java.util.ArrayList;
import java.util.HashMap;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.UUID;
import java.util.concurrent.CompletableFuture;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.atomic.AtomicLong;
import org.apache.kafka.clients.producer.ProducerRecord;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.beans.factory.annotation.Value;
import org.springframework.jdbc.core.JdbcTemplate;
import org.springframework.kafka.core.KafkaTemplate;
import org.springframework.scheduling.annotation.Scheduled;
import org.springframework.stereotype.Component;
import org.springframework.transaction.annotation.Propagation;
import org.springframework.transaction.annotation.Transactional;
import org.springframework.transaction.support.TransactionTemplate;
import com.fasterxml.jackson.core.JsonProcessingException;
import com.fasterxml.jackson.databind.ObjectMapper;

/**
 * Transactional outbox. {@link #add} must run inside the caller's transaction so the business
 * row and its event commit (or roll back) together. {@link #relay} publishes to Kafka afterwards.
 */
@Component
public class Outbox {
    private static final Logger log = LoggerFactory.getLogger(Outbox.class);
    private static final String SOURCE = "/services/catalog-service";

    private final JdbcTemplate jdbc;
    private final TransactionTemplate tx;
    private final KafkaTemplate<String, String> kafka;
    private final ObjectMapper json;
    private final Tracer tracer;
    private final Propagator propagator;
    private final String topic;
    private final Counter published;
    private final AtomicLong pending = new AtomicLong();

    public Outbox(JdbcTemplate jdbc, TransactionTemplate tx, KafkaTemplate<String, String> kafka, ObjectMapper json,
                  Tracer tracer, Propagator propagator, MeterRegistry meters,
                  @Value("${catalog.outbox.topic}") String topic) {
        this.jdbc = jdbc;
        this.tx = tx;
        this.kafka = kafka;
        this.json = json;
        this.tracer = tracer;
        this.propagator = propagator;
        this.topic = topic;
        this.published = Counter.builder("outbox.published").description("Outbox events published to Kafka").register(meters);
        Gauge.builder("outbox.pending.events", pending, AtomicLong::get).description("Outbox events not yet published").register(meters);
    }

    public record NewEvent(UUID tenantId, String aggregateType, String aggregateId, String type, Object data) {}

    @Transactional(propagation = Propagation.MANDATORY)
    public UUID add(NewEvent e) {
        UUID id = UuidV7.next();
        Map<String, String> carrier = new HashMap<>();
        if (tracer.currentTraceContext().context() != null) {
            propagator.inject(tracer.currentTraceContext().context(), carrier, Map::put);
        }
        jdbc.update("""
                INSERT INTO outbox_events (id, tenant_id, aggregate_type, aggregate_id, event_type, payload, trace_parent)
                VALUES (?, ?, ?, ?, ?, ?::jsonb, ?)""",
                id, e.tenantId(), e.aggregateType(), e.aggregateId(), e.type(), toJson(e.data()), carrier.get("traceparent"));
        return id;
    }

    @Scheduled(fixedDelayString = "${catalog.outbox.relay-interval-ms}")
    public void relay() {
        try {
            Integer sent = tx.execute(status -> publishBatch());
            if (sent != null && sent > 0) published.increment(sent);
            Long n = jdbc.queryForObject("SELECT count(*) FROM outbox_events WHERE published_at IS NULL", Long.class);
            pending.set(n == null ? 0 : n);
        } catch (Exception ex) {
            log.error("outbox relay failed; will retry", ex);
        }
    }

    private int publishBatch() {
        // SKIP LOCKED: several replicas can relay concurrently without sending the same row twice.
        List<Map<String, Object>> rows = jdbc.queryForList("""
                SELECT id, tenant_id, aggregate_id, event_type, payload::text AS payload, trace_parent, created_at
                FROM outbox_events WHERE published_at IS NULL
                ORDER BY created_at LIMIT 100 FOR UPDATE SKIP LOCKED""");
        if (rows.isEmpty()) return 0;

        List<CompletableFuture<?>> sends = new ArrayList<>();
        List<UUID> ids = new ArrayList<>();
        for (Map<String, Object> r : rows) {
            Map<String, Object> envelope = new LinkedHashMap<>(); // CloudEvents 1.0, structured mode
            envelope.put("specversion", "1.0");
            envelope.put("id", r.get("id").toString());
            envelope.put("source", SOURCE);
            envelope.put("type", r.get("event_type"));
            envelope.put("time", ((OffsetDateTime) toOffset(r.get("created_at"))).toString());
            envelope.put("datacontenttype", "application/json");
            envelope.put("tenantid", r.get("tenant_id").toString());
            envelope.put("data", readJson((String) r.get("payload")));

            ProducerRecord<String, String> rec = new ProducerRecord<>(topic, (String) r.get("aggregate_id"), toJson(envelope));
            rec.headers().add("content-type", "application/cloudevents+json".getBytes());
            if (r.get("trace_parent") != null) rec.headers().add("traceparent", ((String) r.get("trace_parent")).getBytes());
            sends.add(kafka.send(rec));
            ids.add((UUID) r.get("id"));
        }
        try {
            CompletableFuture.allOf(sends.toArray(CompletableFuture[]::new)).get(10, TimeUnit.SECONDS);
        } catch (Exception ex) {
            throw new IllegalStateException("kafka publish failed", ex); // rolls back -> rows retried
        }
        jdbc.update(con -> {
            var ps = con.prepareStatement("UPDATE outbox_events SET published_at = now() WHERE id = ANY(?)");
            ps.setArray(1, con.createArrayOf("uuid", ids.toArray()));
            return ps;
        });
        return ids.size();
    }

    private static Object toOffset(Object ts) {
        if (ts instanceof OffsetDateTime o) return o;
        if (ts instanceof java.sql.Timestamp t) return t.toInstant().atOffset(java.time.ZoneOffset.UTC);
        return OffsetDateTime.now();
    }

    private String toJson(Object o) {
        try {
            return json.writeValueAsString(o);
        } catch (JsonProcessingException ex) {
            throw new IllegalArgumentException(ex);
        }
    }

    private Object readJson(String s) {
        try {
            return json.readValue(s, Object.class);
        } catch (JsonProcessingException ex) {
            throw new IllegalArgumentException(ex);
        }
    }
}
