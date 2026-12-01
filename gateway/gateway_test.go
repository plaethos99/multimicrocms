package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestParseRoutes(t *testing.T) {
	rs, err := parseRoutes("/api/content=http://content:3000, /api/catalog/=http://catalog:8080")
	if err != nil {
		t.Fatal(err)
	}
	if len(rs) != 2 || rs[1].Prefix != "/api/catalog" || rs[0].Target.Host != "content:3000" {
		t.Fatalf("unexpected routes: %+v", rs)
	}
	for _, bad := range []string{"", "/content=http://x", "/api/x=notaurl"} {
		if _, err := parseRoutes(bad); err == nil {
			t.Errorf("expected error for %q", bad)
		}
	}
}

func TestRouteLabel(t *testing.T) {
	cases := map[string]string{
		"/api/content/chain":     "/api/content/**",
		"/api/catalog/a/b/c/123": "/api/catalog/**",
		"/healthz":               "/healthz",
	}
	for in, want := range cases {
		if got := routeLabel(in); got != want {
			t.Errorf("routeLabel(%q)=%q want %q", in, got, want)
		}
	}
}

func TestAuthRequiredRejectsAnonymous(t *testing.T) {
	a := newAuthenticator(authConfig{Mode: "required", DefaultTenant: "0192f0c0-0000-7000-8000-000000000001"})
	h := a.Middleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(200) }))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/content/hello", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status=%d want 401", rec.Code)
	}
}

func TestAuthOptionalUsesTenantHeader(t *testing.T) {
	a := newAuthenticator(authConfig{Mode: "optional", DefaultTenant: "0192f0c0-0000-7000-8000-000000000001"})
	var got Identity
	h := a.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { got = identityFrom(r.Context()) }))
	req := httptest.NewRequest("GET", "/api/content/hello", nil)
	req.Header.Set("X-Tenant-ID", "0192F0C0-0000-7000-8000-0000000000AA")
	h.ServeHTTP(httptest.NewRecorder(), req)
	if got.TenantID != "0192f0c0-0000-7000-8000-0000000000aa" || !got.Anon {
		t.Fatalf("unexpected identity %+v", got)
	}
}

func TestAuthRejectsGarbageToken(t *testing.T) {
	a := newAuthenticator(authConfig{Mode: "optional", JWKSURL: "http://127.0.0.1:1/certs"})
	h := a.Middleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(200) }))
	req := httptest.NewRequest("GET", "/api/content/hello", nil)
	req.Header.Set("Authorization", "Bearer not-a-jwt")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status=%d want 401", rec.Code)
	}
}
