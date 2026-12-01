package main

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
)

type route struct {
	Prefix string // e.g. /api/content
	Target *url.URL
}

// parseRoutes reads "ROUTES" in the form "/api/content=http://content-service:3000,/api/catalog=http://...".
func parseRoutes(spec string) ([]route, error) {
	var routes []route
	for _, part := range strings.Split(spec, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		prefix, target, ok := strings.Cut(part, "=")
		if !ok || !strings.HasPrefix(prefix, "/api/") {
			return nil, fmt.Errorf("bad route %q (want /api/<name>=<url>)", part)
		}
		u, err := url.Parse(target)
		if err != nil || u.Scheme == "" || u.Host == "" {
			return nil, fmt.Errorf("bad target in route %q", part)
		}
		routes = append(routes, route{Prefix: strings.TrimSuffix(prefix, "/"), Target: u})
	}
	if len(routes) == 0 {
		return nil, fmt.Errorf("no routes configured")
	}
	return routes, nil
}

// Headers the gateway owns. Anything a client sends with these names is discarded.
var trustedHeaders = []string{"X-Tenant-ID", "X-User-ID", "X-User-Roles", "X-Request-ID"}

func newServiceProxy(rt route) http.Handler {
	return &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(rt.Target)
			// /api/content/chain -> /content/chain on the service
			pr.Out.URL.Path = strings.TrimPrefix(pr.In.URL.Path, "/api")
			pr.Out.URL.RawPath = ""
			pr.SetXForwarded()

			for _, h := range trustedHeaders {
				pr.Out.Header.Del(h)
			}
			id := identityFrom(pr.In.Context())
			pr.Out.Header.Set("X-Tenant-ID", id.TenantID)
			if id.Subject != "" {
				pr.Out.Header.Set("X-User-ID", id.Subject)
				pr.Out.Header.Set("X-User-Roles", strings.Join(id.Roles, ","))
			}
			pr.Out.Header.Set("X-Request-ID", requestIDFrom(pr.In.Context()))
			// Downstream services re-validate nothing: the token never leaves the edge.
			pr.Out.Header.Del("Authorization")
		},
		// otelhttp transport injects the W3C traceparent header so the trace continues downstream.
		Transport: otelhttp.NewTransport(http.DefaultTransport),
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			slog.ErrorContext(r.Context(), "upstream error", "target", rt.Target.String(), "error", err)
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": "upstream unavailable"})
		},
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
