package middleware

import (
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

type bucket struct {
	count int
	reset time.Time
}

func clientKey(r *http.Request) string {
	if tenant := strings.TrimSpace(r.Header.Get("X-Tenant-Id")); tenant != "" {
		return "tenant:" + tenant
	}
	if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
		first := strings.TrimSpace(strings.Split(xff, ",")[0])
		if first != "" {
			return "ip:" + first
		}
	}
	if realIP := strings.TrimSpace(r.Header.Get("X-Real-IP")); realIP != "" {
		return "ip:" + realIP
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return "ip:" + r.RemoteAddr
	}
	return "ip:" + host
}

// RateLimit limits each tenant or client IP to 120 requests per minute.
func RateLimit(next http.Handler) http.Handler {
	var mu sync.Mutex
	buckets := map[string]bucket{}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/health" {
			next.ServeHTTP(w, r)
			return
		}
		key := clientKey(r)
		now := time.Now()
		mu.Lock()
		if len(buckets) > 10_000 {
			for address, existing := range buckets {
				if now.After(existing.reset) {
					delete(buckets, address)
				}
			}
		}
		b := buckets[key]
		if now.After(b.reset) {
			b = bucket{reset: now.Add(time.Minute)}
		}
		b.count++
		buckets[key] = b
		allowed := b.count <= 120
		mu.Unlock()
		if !allowed {
			writeJSONError(w, http.StatusTooManyRequests, "RATE_LIMITED", "rate limit exceeded")
			return
		}
		next.ServeHTTP(w, r)
	})
}
