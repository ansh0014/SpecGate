package middleware

import (
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	maxRequestsPerMinute = 120
	maxTrackedBuckets    = 10_000
	rateLimitWindow      = time.Minute
)

type rateBucket struct {
	requestCount int
	resetAt      time.Time
}

func clientKey(r *http.Request) string {
	if tenant := TenantFromContext(r.Context()); tenant != nil && tenant.GetTenantId() != "" {
		return "tenant:" + tenant.GetTenantId()
	}
	if forwardedFor := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); forwardedFor != "" {
		firstIP := strings.TrimSpace(strings.Split(forwardedFor, ",")[0])
		if firstIP != "" {
			return "ip:" + firstIP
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

// RateLimit enforces a per-client request cap over a 1-minute window.
func RateLimit(next http.Handler) http.Handler {
	var mu sync.Mutex
	buckets := make(map[string]rateBucket)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/health" {
			next.ServeHTTP(w, r)
			return
		}

		key := clientKey(r)
		now := time.Now()

		mu.Lock()
		if len(buckets) > maxTrackedBuckets {
			for address, existing := range buckets {
				if now.After(existing.resetAt) {
					delete(buckets, address)
				}
			}
		}

		clientBucket := buckets[key]
		if now.After(clientBucket.resetAt) {
			clientBucket = rateBucket{resetAt: now.Add(rateLimitWindow)}
		}
		clientBucket.requestCount++
		buckets[key] = clientBucket
		isAllowed := clientBucket.requestCount <= maxRequestsPerMinute
		mu.Unlock()

		if !isAllowed {
			writeJSONError(w, http.StatusTooManyRequests, "RATE_LIMITED", "rate limit exceeded")
			return
		}
		next.ServeHTTP(w, r)
	})
}
