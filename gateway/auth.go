package main

import (
	"context"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

type authConfig struct {
	Mode          string // off | optional | required
	JWKSURL       string
	Issuer        string
	DefaultTenant string
}

// Identity is what the gateway knows about the caller; it is forwarded as X-* headers.
type Identity struct {
	Subject  string   `json:"sub,omitempty"`
	Username string   `json:"username,omitempty"`
	TenantID string   `json:"tenant_id"`
	Roles    []string `json:"roles,omitempty"`
	Anon     bool     `json:"anonymous"`
}

type ctxKey int

const identityKey ctxKey = 1

func identityFrom(ctx context.Context) Identity {
	if id, ok := ctx.Value(identityKey).(Identity); ok {
		return id
	}
	return Identity{Anon: true}
}

type authenticator struct {
	cfg  authConfig
	jwks *jwksCache
}

func newAuthenticator(cfg authConfig) *authenticator {
	return &authenticator{cfg: cfg, jwks: &jwksCache{url: cfg.JWKSURL, keys: map[string]*rsa.PublicKey{}}}
}

var uuidRe = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

type keycloakClaims struct {
	jwt.RegisteredClaims
	TenantID          string `json:"tenant_id"`
	PreferredUsername string `json:"preferred_username"`
	RealmAccess       struct {
		Roles []string `json:"roles"`
	} `json:"realm_access"`
}

func (a *authenticator) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := Identity{Anon: true, TenantID: a.cfg.DefaultTenant}

		// Anonymous callers (storefront visitors) may choose a tenant explicitly.
		if t := r.Header.Get("X-Tenant-ID"); uuidRe.MatchString(t) {
			id.TenantID = strings.ToLower(t)
		}

		raw, hasToken := bearerToken(r)
		switch {
		case a.cfg.Mode == "off":
			// no auth at all (never use outside local experiments)
		case hasToken:
			claims, err := a.verify(r.Context(), raw)
			if err != nil {
				slog.WarnContext(r.Context(), "token rejected", "error", err)
				writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid token"})
				return
			}
			id = Identity{
				Subject:  claims.Subject,
				Username: claims.PreferredUsername,
				TenantID: a.cfg.DefaultTenant,
				Roles:    claims.RealmAccess.Roles,
			}
			// The token's tenant always wins over any header.
			if uuidRe.MatchString(claims.TenantID) {
				id.TenantID = strings.ToLower(claims.TenantID)
			}
		case a.cfg.Mode == "required":
			w.Header().Set("WWW-Authenticate", `Bearer realm="multimicrocms"`)
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "authentication required"})
			return
		}

		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), identityKey, id)))
	})
}

func bearerToken(r *http.Request) (string, bool) {
	h := r.Header.Get("Authorization")
	if len(h) > 7 && strings.EqualFold(h[:7], "bearer ") {
		return strings.TrimSpace(h[7:]), true
	}
	return "", false
}

func (a *authenticator) verify(ctx context.Context, raw string) (*keycloakClaims, error) {
	claims := &keycloakClaims{}
	opts := []jwt.ParserOption{
		jwt.WithValidMethods([]string{"RS256"}),
		jwt.WithExpirationRequired(),
		jwt.WithLeeway(30 * time.Second),
	}
	if a.cfg.Issuer != "" {
		opts = append(opts, jwt.WithIssuer(a.cfg.Issuer))
	}
	_, err := jwt.ParseWithClaims(raw, claims, func(t *jwt.Token) (any, error) {
		kid, _ := t.Header["kid"].(string)
		return a.jwks.key(ctx, kid)
	}, opts...)
	if err != nil {
		return nil, err
	}
	return claims, nil
}

// jwksCache fetches Keycloak's signing keys lazily, so the gateway starts even if Keycloak is not up yet.
type jwksCache struct {
	url       string
	mu        sync.RWMutex
	keys      map[string]*rsa.PublicKey
	fetchedAt time.Time
}

func (c *jwksCache) key(ctx context.Context, kid string) (*rsa.PublicKey, error) {
	c.mu.RLock()
	k, ok := c.keys[kid]
	stale := time.Since(c.fetchedAt) > 10*time.Minute
	recentlyFetched := time.Since(c.fetchedAt) < 30*time.Second
	c.mu.RUnlock()
	if ok && !stale {
		return k, nil
	}
	// Unknown kid (key rotation) or stale cache: refetch, but not more than every 30s.
	if !recentlyFetched || stale {
		if err := c.refresh(ctx); err != nil {
			if ok {
				return k, nil // serve the stale key rather than failing every request
			}
			return nil, fmt.Errorf("fetch jwks: %w", err)
		}
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	if k, ok := c.keys[kid]; ok {
		return k, nil
	}
	return nil, errors.New("unknown signing key")
}

func (c *jwksCache) refresh(ctx context.Context) error {
	if c.url == "" {
		return errors.New("JWKS_URL not configured")
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, c.url, nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("jwks status %d", resp.StatusCode)
	}
	var doc struct {
		Keys []struct {
			Kid string `json:"kid"`
			Kty string `json:"kty"`
			Use string `json:"use"`
			N   string `json:"n"`
			E   string `json:"e"`
		} `json:"keys"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&doc); err != nil {
		return err
	}
	keys := map[string]*rsa.PublicKey{}
	for _, k := range doc.Keys {
		if k.Kty != "RSA" || (k.Use != "" && k.Use != "sig") {
			continue
		}
		n, err1 := base64.RawURLEncoding.DecodeString(k.N)
		e, err2 := base64.RawURLEncoding.DecodeString(k.E)
		if err1 != nil || err2 != nil {
			continue
		}
		keys[k.Kid] = &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: int(new(big.Int).SetBytes(e).Int64())}
	}
	c.mu.Lock()
	c.keys = keys
	c.fetchedAt = time.Now()
	c.mu.Unlock()
	slog.Info("jwks refreshed", "keys", len(keys))
	return nil
}
