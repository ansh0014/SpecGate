package middleware

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	commonv1 "github.com/specgate/specgate/shared/go/gen/common/v1"
	identityv1 "github.com/specgate/specgate/shared/go/gen/identity/v1"
)

const (
	authCallTimeout = 3 * time.Second
	jwksCacheTTL    = 5 * time.Minute
)

type tenantContextKey struct{}

// WithTenant attaches a verified TenantContext to the request context.
func WithTenant(ctx context.Context, tenant *commonv1.TenantContext) context.Context {
	return context.WithValue(ctx, tenantContextKey{}, tenant)
}

// TenantFromContext retrieves the verified TenantContext attached by Authenticate.
func TenantFromContext(ctx context.Context) *commonv1.TenantContext {
	tenant, _ := ctx.Value(tenantContextKey{}).(*commonv1.TenantContext)
	return tenant
}

type jwksCache struct {
	mu        sync.RWMutex
	keys      map[string]ed25519.PublicKey
	fetchedAt time.Time
}

func (c *jwksCache) getKey(ctx context.Context, client identityv1.IdentityServiceClient, kid string) (ed25519.PublicKey, bool) {
	c.mu.RLock()
	if time.Since(c.fetchedAt) < jwksCacheTTL {
		if key, ok := c.keys[kid]; ok {
			c.mu.RUnlock()
			return key, true
		}
	}
	c.mu.RUnlock()

	callCtx, cancel := context.WithTimeout(ctx, authCallTimeout)
	defer cancel()

	resp, err := client.GetJWKS(callCtx, &identityv1.GetJWKSRequest{})
	if err != nil {
		return nil, false
	}

	parsed := parseEd25519JWKS(resp.GetJwksJson())
	if len(parsed) == 0 {
		return nil, false
	}

	c.mu.Lock()
	c.keys = parsed
	c.fetchedAt = time.Now()
	c.mu.Unlock()

	key, ok := parsed[kid]
	return key, ok
}

// Authenticate verifies either an Ed25519 Bearer JWT (via cached JWKS) or an X-API-Key
// (via IdentityService.ValidateKey) and injects the verified TenantContext into r.Context().
func Authenticate(identityClient identityv1.IdentityServiceClient, next http.Handler) http.Handler {
	cache := &jwksCache{}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if (r.Method == http.MethodGet && r.URL.Path == "/health") ||
			(r.Method == http.MethodPost && r.URL.Path == "/api/v1/auth/token") {
			next.ServeHTTP(w, r)
			return
		}

		if authHeader := strings.TrimSpace(r.Header.Get("Authorization")); strings.HasPrefix(authHeader, "Bearer ") {
			token := strings.TrimSpace(strings.TrimPrefix(authHeader, "Bearer "))
			tenant, err := verifyBearerJWT(r.Context(), identityClient, cache, token)
			if err != nil {
				writeJSONError(w, http.StatusUnauthorized, "UNAUTHENTICATED", err.Error())
				return
			}
			next.ServeHTTP(w, r.WithContext(WithTenant(r.Context(), tenant)))
			return
		}

		if apiKey := strings.TrimSpace(r.Header.Get("X-API-Key")); apiKey != "" {
			callCtx, cancel := context.WithTimeout(r.Context(), authCallTimeout)
			resp, err := identityClient.ValidateKey(callCtx, &identityv1.ValidateKeyRequest{ApiKey: apiKey})
			cancel()
			if err != nil {
				writeJSONError(w, http.StatusServiceUnavailable, "UPSTREAM_UNAVAILABLE", "identity service unavailable")
				return
			}
			if !resp.GetValid() || resp.GetTenant() == nil {
				writeJSONError(w, http.StatusUnauthorized, "UNAUTHENTICATED", "invalid api key")
				return
			}
			next.ServeHTTP(w, r.WithContext(WithTenant(r.Context(), resp.GetTenant())))
			return
		}

		writeJSONError(w, http.StatusUnauthorized, "UNAUTHENTICATED", "missing Bearer token or X-API-Key")
	})
}

func verifyBearerJWT(
	ctx context.Context,
	client identityv1.IdentityServiceClient,
	cache *jwksCache,
	token string,
) (*commonv1.TenantContext, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, errors.New("invalid jwt format")
	}

	hdrBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, errors.New("invalid jwt header")
	}
	var hdr struct {
		Alg string `json:"alg"`
		Kid string `json:"kid"`
	}
	if err := json.Unmarshal(hdrBytes, &hdr); err != nil || hdr.Alg != "EdDSA" || hdr.Kid == "" {
		return nil, errors.New("unsupported jwt algorithm or missing kid")
	}

	pubKey, ok := cache.getKey(ctx, client, hdr.Kid)
	if !ok {
		return nil, errors.New("unknown jwt signing key")
	}

	sigBytes, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return nil, errors.New("invalid jwt signature encoding")
	}
	if !ed25519.Verify(pubKey, []byte(parts[0]+"."+parts[1]), sigBytes) {
		return nil, errors.New("invalid jwt signature")
	}

	payloadBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, errors.New("invalid jwt payload")
	}
	var claims struct {
		Subject  string   `json:"sub"`
		TenantID string   `json:"tid"`
		OrgID    string   `json:"oid"`
		Scopes   []string `json:"scp"`
		Expires  int64    `json:"exp"`
	}
	if err := json.Unmarshal(payloadBytes, &claims); err != nil {
		return nil, errors.New("invalid jwt claims")
	}
	if claims.TenantID == "" || time.Now().UTC().Unix() >= claims.Expires {
		return nil, errors.New("jwt expired or missing tenant")
	}

	return &commonv1.TenantContext{
		TenantId: claims.TenantID,
		OrgId:    claims.OrgID,
		Actor:    claims.Subject,
		Scopes:   claims.Scopes,
	}, nil
}

func parseEd25519JWKS(raw []byte) map[string]ed25519.PublicKey {
	var set struct {
		Keys []struct {
			Kty string `json:"kty"`
			Crv string `json:"crv"`
			Kid string `json:"kid"`
			X   string `json:"x"`
		} `json:"keys"`
	}
	if err := json.Unmarshal(raw, &set); err != nil {
		return nil
	}
	out := make(map[string]ed25519.PublicKey, len(set.Keys))
	for _, k := range set.Keys {
		if k.Kty != "OKP" || k.Crv != "Ed25519" || k.Kid == "" || k.X == "" {
			continue
		}
		pubBytes, err := base64.RawURLEncoding.DecodeString(k.X)
		if err != nil || len(pubBytes) != ed25519.PublicKeySize {
			continue
		}
		out[k.Kid] = ed25519.PublicKey(pubBytes)
	}
	return out
}
