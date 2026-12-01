package main

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
)

// rateLimiter is a fixed-window limiter stored in Redis, so every gateway replica shares the same counters.
type rateLimiter struct {
	rdb    *redis.Client
	limit  int
	window time.Duration
}

func newRateLimiter(rdb *redis.Client, limit int, window time.Duration) *rateLimiter {
	return &rateLimiter{rdb: rdb, limit: limit, window: window}
}

// Atomically increment the window counter and set its expiry on first use.
var incrScript = redis.NewScript(`
local n = redis.call('INCR', KEYS[1])
if n == 1 then redis.call('PEXPIRE', KEYS[1], ARGV[1]) end
return n`)

func (l *rateLimiter) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if l.limit <= 0 {
			next.ServeHTTP(w, r)
			return
		}
		// Authenticated callers are limited per user, anonymous callers per IP.
		who := identityFrom(r.Context()).Subject
		if who == "" {
			who = "ip:" + clientIP(r)
		}
		windowStart := time.Now().Truncate(l.window).Unix()
		key := fmt.Sprintf("rl:%s:%d", who, windowStart)

		ctx, cancel := context.WithTimeout(r.Context(), 50*time.Millisecond)
		n, err := incrScript.Run(ctx, l.rdb, []string{key}, l.window.Milliseconds()).Int()
		cancel()
		if err != nil {
			// Fail open: a Redis outage must not take the whole platform down.
			slog.WarnContext(r.Context(), "rate limiter unavailable, allowing request", "error", err)
			next.ServeHTTP(w, r)
			return
		}

		remaining := l.limit - n
		if remaining < 0 {
			remaining = 0
		}
		w.Header().Set("X-RateLimit-Limit", strconv.Itoa(l.limit))
		w.Header().Set("X-RateLimit-Remaining", strconv.Itoa(remaining))
		if n > l.limit {
			retry := time.Unix(windowStart, 0).Add(l.window).Sub(time.Now())
			w.Header().Set("Retry-After", strconv.Itoa(int(retry.Seconds())+1))
			writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "rate limit exceeded"})
			return
		}
		next.ServeHTTP(w, r)
	})
}

// clientIP uses the TCP peer address. X-Forwarded-For is deliberately ignored until a trusted
// load balancer sits in front of the gateway (otherwise clients could spoof it to dodge limits).
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
