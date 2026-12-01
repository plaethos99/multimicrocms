package com.multimicrocms.catalog.api;

import com.multimicrocms.catalog.platform.Outbox;
import com.multimicrocms.catalog.platform.UuidV7;
import java.util.LinkedHashMap;
import java.util.Map;
import java.util.UUID;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.beans.factory.annotation.Value;
import org.springframework.http.HttpStatus;
import org.springframework.web.bind.annotation.GetMapping;
import org.springframework.web.bind.annotation.PostMapping;
import org.springframework.web.bind.annotation.RequestBody;
import org.springframework.web.bind.annotation.RequestHeader;
import org.springframework.web.bind.annotation.RequestMapping;
import org.springframework.web.bind.annotation.ResponseStatus;
import org.springframework.web.bind.annotation.RestController;
import org.springframework.transaction.annotation.Transactional;
import org.springframework.web.client.RestClient;
import org.springframework.web.server.ResponseStatusException;

@RestController
@RequestMapping("/catalog")
public class CatalogController {
    private static final Logger log = LoggerFactory.getLogger(CatalogController.class);

    private final RestClient reco;
    private final Outbox outbox;

    // RestClient built from the auto-configured builder is observed -> traceparent is propagated.
    public CatalogController(RestClient.Builder builder, Outbox outbox, @Value("${catalog.reco-url}") String recoUrl) {
        this.reco = builder.baseUrl(recoUrl).build();
        this.outbox = outbox;
    }

    @GetMapping("/hello")
    public Map<String, Object> hello(@RequestHeader(value = "X-Tenant-ID", required = false) String tenantId) {
        Map<String, Object> out = new LinkedHashMap<>();
        out.put("service", "catalog-service");
        out.put("language", "Java (Spring Boot)");
        out.put("tenant_id", tenantId);
        return out;
    }

    /** Hop 3 of the cross-language demo chain: content (Node) -> catalog (Java) -> reco (Python). */
    @GetMapping("/chain")
    public Map<String, Object> chain(@RequestHeader(value = "X-Tenant-ID", required = false) String tenantId) {
        @SuppressWarnings("unchecked")
        Map<String, Object> downstream = reco.get()
                .uri("/reco/recommendations?product_id=demo-book-1")
                .header("X-Tenant-ID", tenantId == null ? "" : tenantId)
                .retrieve()
                .body(Map.class);
        log.info("chain call completed for tenant {}", tenantId);
        Map<String, Object> out = new LinkedHashMap<>();
        out.put("hop", "catalog-service");
        out.put("language", "Java");
        out.put("next", downstream);
        return out;
    }

    public record DemoEventRequest(String sku, String name) {}

    /** In Phase 2 this becomes "create product": product row + product.created event in one transaction. */
    @PostMapping("/demo-events")
    @ResponseStatus(HttpStatus.ACCEPTED)
    @Transactional
    public Map<String, Object> demoEvent(@RequestHeader(value = "X-Tenant-ID", required = false) String tenantId,
                                         @RequestBody(required = false) DemoEventRequest body) {
        UUID tenant = parseTenant(tenantId);
        String productId = UuidV7.next().toString();
        Map<String, Object> data = new LinkedHashMap<>();
        data.put("product_id", productId);
        data.put("sku", body != null && body.sku() != null ? body.sku() : "BOOK-0001");
        data.put("name", body != null && body.name() != null ? body.name() : "Demo Book");
        UUID eventId = outbox.add(new Outbox.NewEvent(tenant, "product", productId,
                "com.multimicrocms.catalog.product.created.v1", data));
        return Map.of("event_id", eventId.toString(), "topic", "catalog.events", "status", "queued");
    }

    private static UUID parseTenant(String tenantId) {
        try {
            return UUID.fromString(tenantId);
        } catch (Exception e) {
            throw new ResponseStatusException(HttpStatus.BAD_REQUEST, "X-Tenant-ID header (UUID) is required");
        }
    }
}
