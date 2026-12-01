// Command gateway is the single public entry point of MultiMicroCMS.
//
// Responsibilities (Phase 0):
//   - route /api/<service>/... to the owning microservice
//   - validate Keycloak JWTs and forward identity + tenant as trusted headers
//   - distributed rate limiting backed by Redis
//   - start a trace for every request and propagate it (W3C traceparent)
//   - expose Prometheus metrics on /metrics
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/redis/go-redis/v9"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
)

func main() {
	logger := slog.New(newTraceHandler(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo})))
	slog.SetDefault(logger)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	shutdownTracing, err := setupTracing(ctx)
	if err != nil {
		slog.Error("tracing setup failed; continuing without traces", "error", err)
	}

	routes, err := parseRoutes(getenv("ROUTES", ""))
	if err != nil {
		slog.Error("invalid ROUTES", "error", err)
		os.Exit(1)
	}

	rdb := redis.NewClient(&redis.Options{Addr: getenv("REDIS_ADDR", "localhost:6379")})
	limit, _ := strconv.Atoi(getenv("RATE_LIMIT_PER_MINUTE", "600"))

	auth := newAuthenticator(authConfig{
		Mode:          getenv("AUTH_MODE", "optional"),
		JWKSURL:       getenv("JWKS_URL", ""),
		Issuer:        getenv("JWT_ISSUER", ""),
		DefaultTenant: getenv("DEFAULT_TENANT_ID", ""),
	})
	limiter := newRateLimiter(rdb, limit, time.Minute)

	api := http.NewServeMux()
	api.HandleFunc("GET /api/whoami", whoami)
	for _, rt := range routes {
		api.Handle(rt.Prefix+"/", newServiceProxy(rt))
		slog.Info("route registered", "prefix", rt.Prefix, "target", rt.Target.String())
	}

	// Middleware order (outermost first): tracing -> metrics/logging -> auth -> rate limit -> proxy
	var apiHandler http.Handler = api
	apiHandler = limiter.Middleware(apiHandler)
	apiHandler = auth.Middleware(apiHandler)

	root := http.NewServeMux()
	root.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, 200, map[string]string{"status": "ok"}) })
	root.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		if err := rdb.Ping(r.Context()).Err(); err != nil {
			writeJSON(w, 503, map[string]string{"status": "redis unavailable"})
			return
		}
		writeJSON(w, 200, map[string]string{"status": "ready"})
	})
	root.Handle("GET /metrics", promhttp.Handler())
	root.Handle("/api/", apiHandler)

	handler := otelhttp.NewHandler(observe(root), "gateway",
		otelhttp.WithSpanNameFormatter(func(_ string, r *http.Request) string { return r.Method + " " + routeLabel(r.URL.Path) }),
		otelhttp.WithFilter(func(r *http.Request) bool { return r.URL.Path != "/metrics" && r.URL.Path != "/healthz" }),
	)

	srv := &http.Server{
		Addr:              ":" + getenv("PORT", "8080"),
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	go func() {
		slog.Info("gateway listening", "addr", srv.Addr, "auth_mode", auth.cfg.Mode)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("server failed", "error", err)
			stop()
		}
	}()

	<-ctx.Done()
	slog.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdownCtx)
	if shutdownTracing != nil {
		_ = shutdownTracing(shutdownCtx)
	}
	_ = rdb.Close()
}

func whoami(w http.ResponseWriter, r *http.Request) {
	id := identityFrom(r.Context())
	writeJSON(w, 200, id)
}

func getenv(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
